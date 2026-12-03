package otelconf

import (
	"log/slog"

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

	// Every value above, exporter endpoints included, comes from the config
	// file. A tool that needs a different endpoint (a conformance checker, an
	// e2e test) is pointed at its own file with -config, so production never
	// inherits a second, silent configuration channel.
	return cfg
}

// LogBaggageMembers names the baggage keys copied onto every log record: the
// request headers this service's gateway sets, and the ones worth having on a
// log line. It is a literal rather than a config key on purpose — the set is
// fixed for the service, and a per-environment list would let staging and
// production log different identifiers with nothing to catch the drift.
//
// These become log-record attributes, never resource attributes: they vary per
// request, and a resource that is unique per export batch breaks backends that
// index it.
var LogBaggageMembers = []string{"x-request-id"}

// InitLogging applies the baggage wrapper to the slog bridge. Call it after
// bsotel.NewOtelProviders: that function calls slog.SetDefault, so wrapping the
// handler before it runs replaces the wrapper with the bare bridge.
//
// It is a no-op when LogBaggageMembers is empty — the wrapper is only useful
// when the service named the request headers it wants on every record.
func (c *Config) InitLogging() {
	if len(LogBaggageMembers) == 0 || !c.Observability.Log.Enable {
		return
	}
	slog.SetDefault(slog.New(
		slogbaggage.NewBaggageHandler(
			slog.Default().Handler(),
			slogbaggage.WithBaggageMembers(LogBaggageMembers...),
		),
	))
}

// BaggageMembers returns the members, for the transports that need to promote
// headers into baggage themselves. It is the same fixed slice, not configured.
func (c *Config) BaggageMembers() []string { return LogBaggageMembers }
