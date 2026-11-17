package order

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// Metrics are the service's own instruments. They are created once, after the
// meter provider exists, and recorded from the handlers.
//
// They are named with the dotted OTel convention rather than the underscored
// Prometheus one. A service migrating existing dashboards would keep the old
// names instead — see the skill's Phase 5, "Replacing the service's own
// metrics". The Prometheus exporter converts dotted names to underscores on
// scrape for Prometheus 2.x clients.
type Metrics struct {
	requests metric.Int64Counter
	latency  metric.Float64Histogram
}

// NewMetrics creates the instruments on the global meter provider.
func NewMetrics() (*Metrics, error) {
	meter := otel.Meter("go-bootstrap-example/order")

	requests, err := meter.Int64Counter(
		"example.order.requests",
		metric.WithDescription("Orders looked up, by transport and outcome"),
	)
	if err != nil {
		return nil, err
	}
	latency, err := meter.Float64Histogram(
		"example.order.duration",
		metric.WithDescription("Order handler latency"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, err
	}
	return &Metrics{requests: requests, latency: latency}, nil
}

// RecordRequest is called from each handler with the request context, so the
// measurement carries the trace id as an exemplar.
func (m *Metrics) RecordRequest(ctx context.Context, transport, outcome string, start time.Time) {
	if m == nil {
		return
	}
	m.requests.Add(ctx, 1, metric.WithAttributes(
		attribute.String("transport", transport),
		attribute.String("outcome", outcome),
	))
	m.latency.Record(ctx, float64(time.Since(start).Milliseconds()),
		metric.WithAttributes(attribute.String("transport", transport)))
}

// Span helpers. The service creates its own spans for work the middleware does
// not cover; the middleware's span is already the parent in ctx.

// StartSpan starts a span under the caller's context. Use it around work that
// has no library instrumentation and that the team actually wants to see.
func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return otel.Tracer("go-bootstrap-example/order").Start(ctx, name,
		trace.WithAttributes(attrs...))
}

// LogWithSpan is the shape every request-path log line should take: a Context
// variant and a trace-linked context, so the record carries trace_id.
func LogWithSpan(ctx context.Context, msg string, args ...any) {
	slog.InfoContext(ctx, msg, args...)
}
