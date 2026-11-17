// Command otel is the expected end state of the /go-bootstrap:otel skill:
// read the configuration file, hand the parsed values to NewOtelProviders once
// in main, then instrument the net/http and gRPC boundaries of the service.
//
// Run it from the example module:
//
//	cd example && go run ./otel
//
// The example starts a gRPC health server and an HTTP server on ephemeral
// loopback ports, sends one request through both layers, and prints the
// resulting logs, spans and metrics with the exporters named in config.yaml.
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
	"path/filepath"
	"runtime"
	"time"

	bsotel "github.com/LinPr/go-bootstrap/otel"
	"github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"
	"go.opentelemetry.io/otel"
)

// configPath returns the config file location. A real service takes this from a
// flag or from its own settings layer; the example looks next to its own source
// so it runs the same from the module directory and from the repository root.
func configPath() string {
	if p := os.Getenv("BS_OTEL_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(exampleDir(), "config.yaml")
}

// exampleDir locates the directory holding config.yaml. `go run` builds the
// binary in a temp dir, so os.Executable is useless here; runtime.Caller gives
// the source location instead.
func exampleDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Dir(file)
}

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

	// Phase 3, without a wrapper: the service loads its own config file, maps
	// it onto the SDK struct, and calls NewOtelProviders once, before serving.
	cfg, err := loadConfig(configPath())
	if err != nil {
		return err
	}
	cfg.applyEndpointOverride()

	if _, err := bsotel.NewOtelProviders(cfg.toOtel()); err != nil {
		return fmt.Errorf("initialize otel: %w", err)
	}
	// Deferred first, so it runs last: servers stop before telemetry is flushed.
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := bsotel.ShutdownOtelProvider(shutdownCtx); err != nil {
			// The slog bridge is already stopped here; stderr is what is left.
			fmt.Fprintf(os.Stderr, "observability shutdown: %v\n", err)
		}
	}()

	// Wrap the bridge the SDK installed to put baggage members on every record.
	// This runs after NewOtelProviders, which calls slog.SetDefault itself.
	slog.SetDefault(slog.New(
		slogbaggage.NewBaggageHandler(
			slog.Default().Handler(),
			slogbaggage.WithBaggageMembers("x-request-id", "x-tenant-id"),
		),
	))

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
