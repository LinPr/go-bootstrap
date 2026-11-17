package task

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Option configures a pool at creation time.
type Option func(*pool)

// WithContext binds the pool to ctx: when ctx is canceled, tasks that are still
// queued are skipped instead of executed, and the pool stops accepting work.
func WithContext(ctx context.Context) Option {
	return func(p *pool) {
		p.ctx = ctx
	}
}

// WithQueueSize caps how many tasks may wait for a worker. A size of 0 removes
// the queue, so a submission only succeeds if a worker is free right away.
// Submissions beyond the cap wait for room, unless WithNonBlocking is set.
func WithQueueSize(size int) Option {
	return func(p *pool) {
		p.queueSize = size
	}
}

// WithNonBlocking makes a full queue reject submissions with ErrQueueFull
// instead of making the caller wait. It only matters when the queue is bounded.
func WithNonBlocking(nonBlocking bool) Option {
	return func(p *pool) {
		p.nonBlocking = nonBlocking
	}
}

// WithoutPanicRecovery lets a panic in a task crash the process instead of being
// reported through the task handle as ErrPanic.
func WithoutPanicRecovery() Option {
	return func(p *pool) {
		p.panicRecovery = false
	}
}

// WithMeterProvider reports pool metrics through provider. The default is the
// global OpenTelemetry meter provider, so a pool is instrumented as soon as the
// application configures one.
func WithMeterProvider(provider metric.MeterProvider) Option {
	return func(p *pool) {
		p.meterProvider = provider
	}
}

// WithMetricAttributes attaches attributes to every measurement a pool
// records. Use it to tell subpools apart in dashboards.
func WithMetricAttributes(attributes ...attribute.KeyValue) Option {
	return func(p *pool) {
		p.attributes = append(p.attributes, attributes...)
	}
}
