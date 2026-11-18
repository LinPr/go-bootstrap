package otelconf

import (
	"log/slog"
	"os"

	bsotel "github.com/LinPr/go-bootstrap/otel"
	"github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"
)

// ToOtel maps this service's configuration onto the library's Config. It is the
// whole integration: main calls bsotel.NewOtelProviders with the result, and
// there is no wrapper of our own in between.
func (c *Config) ToOtel() *bsotel.Config {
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
	// A real service would let the file win; the example needs one switch that
	// does not require rewriting config.yaml between runs.
	if endpoint := os.Getenv("BS_OTEL_ENDPOINT"); endpoint != "" {
		cfg.Trace.Exporter, cfg.Trace.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Metric.Exporter, cfg.Metric.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
		cfg.Log.Exporter, cfg.Log.RemoteAddr = bsotel.ExporterTypeGRPC, endpoint
	}

	return cfg
}

// InitLogging applies the baggage wrapper to the slog bridge. Call it after
// bsotel.NewOtelProviders: that function calls slog.SetDefault, so wrapping the
// handler before it runs replaces the wrapper with the bare bridge.
//
// It is a no-op when no baggage members are configured — the wrapper is only
// useful when the service named the request headers it wants on every record.
func (c *Config) InitLogging() {
	o := &c.Observability
	if len(o.Log.BaggageMembers) == 0 || !o.Log.Enable {
		return
	}
	slog.SetDefault(slog.New(
		slogbaggage.NewBaggageHandler(
			slog.Default().Handler(),
			slogbaggage.WithBaggageMembers(o.Log.BaggageMembers...),
		),
	))
}

// BaggageMembers returns the configured members, for the transports that need
// to promote headers into baggage themselves.
func (c *Config) BaggageMembers() []string { return c.Observability.Log.BaggageMembers }
