package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	bshttp "github.com/LinPr/go-bootstrap/http"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
)

// startHTTPServer serves one route wrapped by the net/http instrumentation.
// NewHttpServerOtelHandler is otelhttp's handler, configured with the global
// tracer provider and propagator; it creates the server span and extracts
// traceparent/baggage from the incoming request.
func startHTTPServer(lis net.Listener, health healthpb.HealthClient, m demoMetrics) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx := r.Context()

		// net/http has no header-to-baggage middleware in this repository.
		// Read the incoming header, then forward it as gRPC metadata; the
		// UnaryServerBaggageInterceptor on the other side promotes it to baggage.
		requestID := r.Header.Get("x-request-id")
		tenantID := r.Header.Get("x-tenant-id")

		m.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("route", "/hello")))

		grpcCtx := ctx
		if requestID != "" {
			grpcCtx = metadata.AppendToOutgoingContext(grpcCtx, "x-request-id", requestID)
		}
		if tenantID != "" {
			grpcCtx = metadata.AppendToOutgoingContext(grpcCtx, "x-tenant-id", tenantID)
		}

		resp, err := health.Check(grpcCtx, &healthpb.HealthCheckRequest{Service: "demo"})
		if err != nil {
			slog.ErrorContext(ctx, "grpc health check failed", "error", err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}

		m.latency.Record(ctx, float64(time.Since(start).Milliseconds()),
			metric.WithAttributes(attribute.String("route", "/hello")))

		slog.InfoContext(ctx, "http handler finished",
			"request_id", requestID,
			"grpc_status", resp.GetStatus().String(),
		)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"grpc_status": resp.GetStatus().String(),
			"request_id":  requestID,
		})
	})

	srv := &http.Server{
		Handler:           bshttp.NewHttpServerOtelHandler(mux, "demo-http"),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		if err := srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.ErrorContext(context.Background(), "http server stopped", "error", err)
		}
	}()

	return srv
}

// newHTTPClient returns a client whose transport creates a span per request and
// injects traceparent and baggage into the outgoing headers.
func newHTTPClient() *http.Client {
	return bshttp.NewHttpClient(bshttp.WithOtelHttpTransport(nil))
}
