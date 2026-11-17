// Command otel is the expected end state of the /go-bootstrap:otel skill:
// initialize the SDK once in main, then instrument the net/http and gRPC
// boundaries of the service.
//
// Run it from the example module:
//
//	cd example && go run ./otel
//
// The example starts a gRPC health server and an HTTP server on ephemeral
// loopback ports, sends one request through both layers, and prints the
// resulting logs, spans and metrics with the stdout exporters.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/LinPr/go-bootstrap/example/otel/internal/observability"
	"go.opentelemetry.io/otel"
)

func main() {
	if err := run(); err != nil {
		// run's deferred shutdown has already stopped the telemetry pipeline, so
		// the slog handler is dead here. stderr is the only sink still open.
		fmt.Fprintf(os.Stderr, "example failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Phase 3 of the skill: exactly one Init call, before the servers start.
	shutdown, err := observability.Init(ctx)
	if err != nil {
		return err
	}
	// Deferred first, so it runs last: servers stop before telemetry is flushed.
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdown(shutdownCtx); err != nil {
			slog.Error("observability shutdown", "error", err)
		}
	}()

	m, err := newDemoMetrics()
	if err != nil {
		return fmt.Errorf("create metrics: %w", err)
	}

	grpcLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen grpc: %w", err)
	}
	defer grpcLis.Close()

	grpcServer, err := startGRPCServer(grpcLis)
	if err != nil {
		return fmt.Errorf("start grpc server: %w", err)
	}
	defer grpcServer.GracefulStop()

	conn, health, err := newGRPCClient(grpcLis.Addr().String())
	if err != nil {
		return fmt.Errorf("create grpc client: %w", err)
	}
	defer conn.Close()

	httpLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen http: %w", err)
	}
	defer httpLis.Close()

	httpServer := startHTTPServer(httpLis, health, m)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	slog.InfoContext(ctx, "servers started",
		"http", "http://"+httpLis.Addr().String(),
		"grpc", grpcLis.Addr().String(),
	)

	// Phase 5: make one real request end to end. The root span and the OTel
	// HTTP transport put traceparent on the wire; the server spans join the
	// same trace, and the HTTP handler forwards the request-id headers as gRPC
	// metadata for the interceptor to promote.
	tracer := otel.Tracer("go-bootstrap-example/demo")
	ctx, span := tracer.Start(ctx, "demo-root")
	requestErr := sendDemoRequest(ctx, httpLis.Addr().String())
	span.End()
	if requestErr != nil {
		return requestErr
	}

	// Phase 5b: the data stores behind the service, each instrumented on the
	// client the service already owns.
	if err := runDataStoreDemos(ctx); err != nil {
		return err
	}

	// The trace batch timeout is 1s and the metric interval is 1s; wait for
	// both exporters to flush before the shutdown messages.
	time.Sleep(2 * time.Second)
	return nil
}

// runDataStoreDemos instruments the data stores a real service talks to. Each
// one is opt-in by its own dependency, and each keeps the service's own client:
// the instrumentation is installed on the client the service already holds.
//
// gorm, redis and kafka run against in-process fakes, so the example stays
// self-contained. mongo needs a server and is skipped unless MONGO_URI is set.
func runDataStoreDemos(ctx context.Context) error {
	demos := []struct {
		name string
		run  func(context.Context) error
	}{
		{"gorm", runGormDemo},
		{"redis", runRedisDemo},
		{"kafka", runKafkaDemo},
		{"mongo", runMongoDemo},
	}
	for _, d := range demos {
		if err := d.run(ctx); err != nil {
			if errors.Is(err, errSkipped) {
				slog.InfoContext(ctx, "data store demo skipped", "store", d.name)
				continue
			}
			return fmt.Errorf("%s demo: %w", d.name, err)
		}
	}
	return nil
}

// sendDemoRequest is the application call the trace is built around.
func sendDemoRequest(ctx context.Context, addr string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/hello?name=go-bootstrap", nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("x-request-id", "demo-request-1")
	req.Header.Set("x-tenant-id", "tenant-a")

	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, body)
	}

	var result map[string]string
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	slog.InfoContext(ctx, "demo request succeeded",
		"status", resp.StatusCode,
		"grpc_status", result["grpc_status"],
		"request_id", result["request_id"],
	)
	return nil
}
