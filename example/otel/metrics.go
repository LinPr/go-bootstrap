package main

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// demoMetrics holds application instruments. They are created once, after the
// meter provider is installed, and recorded from request handlers.
type demoMetrics struct {
	requests metric.Int64Counter
	latency  metric.Float64Histogram
}

func newDemoMetrics() (demoMetrics, error) {
	meter := otel.Meter("go-bootstrap-example/demo")

	requests, err := meter.Int64Counter(
		"demo.http.requests",
		metric.WithDescription("HTTP requests handled by the example server"),
	)
	if err != nil {
		return demoMetrics{}, err
	}

	latency, err := meter.Float64Histogram(
		"demo.http.duration",
		metric.WithDescription("HTTP handler latency"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return demoMetrics{}, err
	}

	return demoMetrics{requests: requests, latency: latency}, nil
}
