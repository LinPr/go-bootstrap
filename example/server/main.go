// Command server is the server half of the paired example. It serves HTTP and
// gRPC from one process, both instrumented, and calls its own gRPC API from the
// HTTP handler so a single request produces one trace across both transports.
//
// Run it:
//
//	cd example && go run ./server
//
// The listen addresses are printed on stdout; the client in ../client takes them
// as flags. Both read their observability settings from the file named by
// -config (config.yaml by default).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LinPr/go-bootstrap/example/otelconf"
	"github.com/LinPr/go-bootstrap/example/server/api"
	"github.com/LinPr/go-bootstrap/example/server/internal/data"
	"github.com/LinPr/go-bootstrap/example/server/internal/grpcapi"
	"github.com/LinPr/go-bootstrap/example/server/internal/httpapi"
	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	bsgrpc "github.com/LinPr/go-bootstrap/grpc"
	bshttp "github.com/LinPr/go-bootstrap/http"
	bsotel "github.com/LinPr/go-bootstrap/otel"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func main() {
	if err := run(); err != nil {
		// Telemetry is already shut down by the time this runs, so slog writes
		// nowhere; stderr is the only channel left.
		fmt.Fprintf(os.Stderr, "server: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		httpAddr = flag.String("http", "127.0.0.1:8080", "HTTP listen address; port 0 picks a free one")
		grpcAddr = flag.String("grpc", "127.0.0.1:9090", "gRPC listen address; port 0 picks a free one")
		confPath = flag.String("config", "config.yaml", "path to config.yaml")
	)
	flag.Parse()

	cfg, err := otelconf.Load(*confPath)
	if err != nil {
		return err
	}
	providers, err := bsotel.NewOtelProviders(cfg.ToOtel())
	if err != nil {
		return fmt.Errorf("initialize otel: %w", err)
	}
	// After NewOtelProviders, which calls slog.SetDefault: wrapping first is
	// replaced by the bare bridge.
	cfg.InitLogging()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := providers.Shutdown(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "server: otel shutdown: %v\n", err)
		}
	}()

	// One context for the process, cancelled by SIGINT/SIGTERM. Everything the
	// servers do descends from it; request contexts descend from their requests.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	metrics, err := order.NewMetrics()
	if err != nil {
		return fmt.Errorf("create metrics: %w", err)
	}

	// Open the data stores the configuration enables. The server starts with the
	// in-memory repository either way: a store that is not configured is a
	// choice, not a failure, which is why Open reports per-store errors and the
	// server only logs them.
	stores, err := data.Open(ctx, selector(cfg).Config())
	if err != nil {
		slog.WarnContext(ctx, "some data stores failed to open; the server continues without them",
			"error", err)
		stores = &data.Stores{}
	}
	defer stores.Close(context.WithoutCancel(ctx))

	store := data.Repository(stores)
	services := data.Names(stores)
	slog.InfoContext(ctx, "repository selected",
		"backing", data.Backend(stores), "data_stores", services)

	grpcLis, err := net.Listen("tcp", *grpcAddr)
	if err != nil {
		return fmt.Errorf("listen grpc: %w", err)
	}
	defer grpcLis.Close()

	grpcServer, err := startGRPC(grpcLis, store, metrics, stores, cfg.BaggageMembers())
	if err != nil {
		return fmt.Errorf("start grpc server: %w", err)
	}
	defer grpcServer.GracefulStop()

	// The HTTP handler calls the gRPC API over a real connection, so the trace
	// crosses a process boundary the way it will in production. It is the same
	// client code path the standalone client uses.
	conn, orders, err := newGRPCClient(grpcLis.Addr().String())
	if err != nil {
		return fmt.Errorf("create grpc client: %w", err)
	}
	defer conn.Close()

	httpLis, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		return fmt.Errorf("listen http: %w", err)
	}
	defer httpLis.Close()

	httpServer := startHTTP(httpLis, httpapi.New(metrics, orders, services), cfg.BaggageMembers())
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	// The client reads these two lines to find the addresses, so they are
	// printed unconditionally and in a fixed shape.
	fmt.Printf("http_addr=%s\n", httpLis.Addr().String())
	fmt.Printf("grpc_addr=%s\n", grpcLis.Addr().String())
	slog.InfoContext(ctx, "server listening",
		"http", httpLis.Addr().String(), "grpc", grpcLis.Addr().String())

	<-ctx.Done()
	slog.InfoContext(context.Background(), "server shutting down")
	return nil
}

// startGRPC wires the two layers this repository provides. otelgrpc creates the
// spans and extracts traceparent/baggage; bsgrpc adds baggage promotion from
// metadata, request logging, and payload-size metrics.
//
// The baggage interceptor goes first so the logging interceptor sees the promoted
// members, and it extracts baggage only — the SERVER span already exists by then,
// because otelgrpc's stats handler creates it in TagRPC, before any interceptor
// runs. See the comment on bsgrpc.UnaryServerBaggageInterceptor.
func startGRPC(lis net.Listener, store order.Repository, metrics *order.Metrics, stores *data.Stores, baggageKeys []string) (*grpc.Server, error) {
	srv := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.StatsHandler(bsgrpc.NewServerMessageSizeStatsHandler()),
		grpc.ChainUnaryInterceptor(
			bsgrpc.UnaryServerBaggageInterceptor(baggageKeys...),
			bsgrpc.UnaryServerLoggingInterceptor(),
		),
		grpc.ChainStreamInterceptor(
			bsgrpc.StreamServerBaggageInterceptor(baggageKeys...),
			bsgrpc.StreamServerLoggingInterceptor(),
		),
	)

	api.RegisterOrderServiceServer(srv, grpcapi.New(store, metrics, stores))

	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthServer)
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)

	go func() {
		if err := srv.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			slog.ErrorContext(context.Background(), "grpc server stopped", "error", err)
		}
	}()
	return srv, nil
}

// startHTTP wires the two layers this repository provides for HTTP. WithBaggage
// promotes the named headers into baggage members and OtelMiddleware creates the
// server span and extracts traceparent; WithBaggage parses baggage only, so the
// order does not affect the trace and the members are on the context either way.
func startHTTP(lis net.Listener, h *httpapi.Handler, baggageKeys []string) *http.Server {
	mux := http.NewServeMux()
	h.Register(mux)

	srv := &http.Server{
		Handler: bshttp.Chain(mux,
			bshttp.WithBaggage(baggageKeys...),
			bshttp.OtelMiddleware("example-http"),
		),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.ErrorContext(context.Background(), "http server stopped", "error", err)
		}
	}()
	return srv
}

// newGRPCClient returns a connection whose calls join the caller's trace. The
// otelgrpc client handler injects traceparent and baggage, so no separate
// propagation interceptor is needed.
func newGRPCClient(target string) (*grpc.ClientConn, api.OrderServiceClient, error) {
	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithStatsHandler(bsgrpc.NewClientMessageSizeStatsHandler()),
		grpc.WithChainUnaryInterceptor(bsgrpc.UnaryClientLoggingInterceptor()),
		grpc.WithChainStreamInterceptor(bsgrpc.StreamClientLoggingInterceptor()),
	)
	if err != nil {
		return nil, nil, err
	}
	return conn, api.NewOrderServiceClient(conn), nil
}
