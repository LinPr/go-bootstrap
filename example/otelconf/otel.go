package otelconf

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	bsotel "github.com/LinPr/go-bootstrap/otel"
	"github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"
)

// Init initializes OpenTelemetry from the parsed configuration. It is called
// exactly once, from main, before the server or client starts.
//
// This is the whole integration: a mechanical mapping onto bsotel.Config, one
// call to NewOtelProviders, and — when the service asked for it — the baggage
// wrapper that puts request headers on log records.
func Init(c *Config) (*bsotel.OtelProviders, error) {
	o := &c.Observability

	// Start from DefaultConfig: bool fields are assigned directly, so a Config{}
	// literal that forgets one silently disables that signal.
	cfg := bsotel.DefaultConfig()
	cfg.ServiceName = o.ServiceName
	cfg.ServiceVersion = o.ServiceVersion

	cfg.Trace.Enable = o.Trace.Enable
	cfg.Trace.Exporter = bsotel.ExporterType(o.Trace.Exporter)
	cfg.Trace.RemoteAddr = o.Trace.RemoteAddr
	cfg.Trace.Headers = o.Trace.Headers
	cfg.Trace.Pretty = o.Trace.Pretty
	cfg.Trace.SamplingRatio = o.Trace.SamplingRatio

	cfg.Metric.Enable = o.Metric.Enable
	cfg.Metric.Exporter = bsotel.ExporterType(o.Metric.Exporter)
	cfg.Metric.RemoteAddr = o.Metric.RemoteAddr
	cfg.Metric.Headers = o.Metric.Headers
	cfg.Metric.Pretty = o.Metric.Pretty
	cfg.Metric.IntervalSeconds = o.Metric.IntervalSeconds
	cfg.Metric.EnableRuntimeMetrics = o.Metric.EnableRuntimeMetrics
	cfg.Metric.CardinalityLimit = o.Metric.CardinalityLimit

	cfg.Log.Enable = o.Log.Enable
	cfg.Log.Logger = bsotel.LoggerType(o.Log.Logger)
	cfg.Log.Exporter = bsotel.ExporterType(o.Log.Exporter)
	cfg.Log.Level = o.Log.Level
	cfg.Log.RemoteAddr = o.Log.RemoteAddr
	cfg.Log.Headers = o.Log.Headers
	cfg.Log.Pretty = o.Log.Pretty
	cfg.Log.AttributeCountLimit = o.Log.AttributeCountLimit
	cfg.Log.Rotate = bsotel.Rotate{
		Filename:   o.Log.Rotate.Filename,
		MaxMB:      o.Log.Rotate.MaxMB,
		MaxDay:     o.Log.Rotate.MaxDay,
		MaxBackups: o.Log.Rotate.MaxBackups,
		LocalTime:  o.Log.Rotate.LocalTime,
		Compress:   o.Log.Rotate.Compress,
	}

	// The conformance harness points all three signals at its OTLP listener.
	// This is the only environment variable either binary reads for exporters.
	if endpoint := os.Getenv("BS_OTEL_ENDPOINT"); endpoint != "" {
		cfg.Trace.Exporter, cfg.Trace.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Metric.Exporter, cfg.Metric.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Log.Exporter, cfg.Log.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
	}

	providers, err := bsotel.NewOtelProviders(cfg)
	if err != nil {
		return nil, fmt.Errorf("initialize otel: %w", err)
	}

	// NewOtelProviders installs the slog bridge and calls slog.SetDefault, so
	// this wrapper has to be applied after it; wrapping first is replaced.
	// The members are the request headers the service chose to log.
	if members := o.Log.BaggageMembers; len(members) > 0 {
		slog.SetDefault(slog.New(
			slogbaggage.NewBaggageHandler(
				slog.Default().Handler(),
				slogbaggage.WithBaggageMembers(members...),
			),
		))
	}

	slog.InfoContext(context.Background(), "observability initialized",
		"service", cfg.ServiceName, "version", cfg.ServiceVersion)
	return providers, nil
}

// BaggageMembers returns the configured members, for the transports that need
// to promote headers into baggage themselves.
func (c *Config) BaggageMembers() []string { return c.Observability.Log.BaggageMembers }
