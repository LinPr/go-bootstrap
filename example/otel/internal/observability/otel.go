// Package observability is the result the /go-bootstrap:otel skill produces for
// a service: one Init called from main, returning a shutdown function.
package observability

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	bsotel "github.com/LinPr/go-bootstrap/otel"
	"github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"
)

// Init configures the OpenTelemetry SDK and returns its shutdown function.
//
// It always starts from bsotel.DefaultConfig(). A zero-value bsotel.Config
// disables every signal and exports nothing, without an error.
func Init(ctx context.Context) (func(context.Context) error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cfg := bsotel.DefaultConfig()
	cfg.ServiceName = "go-bootstrap-example"
	cfg.ServiceVersion = "0.1.0"

	// stdout keeps the example self-contained: every record, span and metric is
	// printed. To send to a collector instead, switch each exporter to HTTP
	// and give the full signal URL:
	//
	//   cfg.Log.Exporter = bsotel.ExporterTypeHTTP
	//   cfg.Log.RemoteAddr = "http://localhost:4318/v1/logs"
	//   cfg.Trace.Exporter = bsotel.ExporterTypeHTTP
	//   cfg.Trace.RemoteAddr = "http://localhost:4318/v1/traces"
	//   cfg.Metric.Exporter = bsotel.ExporterTypeHTTP
	//   cfg.Metric.RemoteAddr = "http://localhost:4318/v1/metrics"
	//
	// ExporterTypeGRPC takes host:port (localhost:4317) instead. Both OTLP
	// exporters are hard-coded insecure: an https:// URL still sends plaintext.
	//
	// BS_OTEL_ENDPOINT overrides all three at once, which is how the weaver
	// conformance run points the example at its OTLP listener without a code
	// change. Canonical OTLP variables work the same way in the real wrapper.
	if endpoint := os.Getenv("BS_OTEL_ENDPOINT"); endpoint != "" {
		cfg.Log.Exporter, cfg.Log.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Trace.Exporter, cfg.Trace.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Metric.Exporter, cfg.Metric.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
	}
	cfg.Log.Level = "debug" // debug, info, warn or error; anything else fails init

	// Pretty logs are readable; compact spans and metrics keep the output of
	// this small demo manageable. All three affect only the stdout exporters.
	cfg.Log.Pretty = true
	cfg.Trace.Pretty = false
	cfg.Metric.Pretty = false

	// The default interval is 30s; shorten it so this short-lived demo flushes.
	cfg.Metric.IntervalSeconds = 1
	// Runtime metrics are useful, but they would dominate this example's output.
	cfg.Metric.EnableRuntimeMetrics = false

	providers, err := bsotel.NewOtelProviders(cfg)
	if err != nil {
		return nil, fmt.Errorf("initialize otel: %w", err)
	}

	// NewOtelProviders installs the slog bridge and calls slog.SetDefault.
	// Wrap that handler (not the other way around) so every record carries the
	// baggage members promoted at the gRPC boundary.
	slog.SetDefault(slog.New(
		slogbaggage.NewBaggageHandler(
			slog.Default().Handler(),
			slogbaggage.WithBaggageMembers("x-request-id", "x-tenant-id"),
		),
	))

	slog.InfoContext(ctx, "observability initialized",
		"service", cfg.ServiceName,
		"version", cfg.ServiceVersion,
	)

	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		slog.InfoContext(ctx, "shutting down observability")
		return providers.Shutdown(ctx)
	}, nil
}
