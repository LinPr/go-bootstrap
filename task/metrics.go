package task

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// instrumentationScope identifies this package's instruments.
const instrumentationScope = "github.com/LinPr/go-bootstrap/task"

// metrics holds the instruments a pool reports through.
//
// Every method tolerates a nil receiver and every instrument is created from the
// meter provider the pool was given, which is the no-op provider unless the
// application configured one. An uninstrumented pool therefore pays nothing
// beyond a nil check.
type metrics struct {
	attributes []attribute.KeyValue
	set        attribute.Set

	submitted  metric.Int64Counter
	successful metric.Int64Counter
	failed     metric.Int64Counter
	dropped    metric.Int64Counter
	canceled   metric.Int64Counter

	registration metric.Registration
}

// newMetrics builds the counters and the observable gauges for one pool.
// Instrument creation only fails for an invalid name or unit, which are
// constants here, so the errors are not worth surfacing.
func newMetrics(provider metric.MeterProvider, attributes []attribute.KeyValue) *metrics {
	meter := provider.Meter(instrumentationScope)

	m := &metrics{
		attributes: attributes,
		set:        attribute.NewSet(attributes...),
	}

	m.submitted, _ = meter.Int64Counter(
		"task.submitted",
		metric.WithDescription("Submissions received by a pool, including the ones dropped later."),
	)
	m.successful, _ = meter.Int64Counter(
		"task.successful",
		metric.WithDescription("Tasks that finished without an error."),
	)
	m.failed, _ = meter.Int64Counter(
		"task.failed",
		metric.WithDescription("Tasks that finished with an error, including recovered panics."),
	)
	m.dropped, _ = meter.Int64Counter(
		"task.dropped",
		metric.WithDescription("Submissions rejected because the queue was full or the pool was stopped."),
	)
	m.canceled, _ = meter.Int64Counter(
		"task.canceled",
		metric.WithDescription("Queued tasks skipped because the pool context was canceled."),
	)

	return m
}

// observeRunningWorkers registers the gauges that cannot be expressed as
// counters. They are read on collection instead of on every change, which keeps
// the hot path free of measurements.
func (m *metrics) observeRunningWorkers(p *pool) {
	if m == nil {
		return
	}

	meter := p.meterProvider.Meter(instrumentationScope)

	running, _ := meter.Int64ObservableGauge(
		"task.workers.running",
		metric.WithDescription("Workers currently executing a task."),
	)
	waiting, _ := meter.Int64ObservableGauge(
		"task.queued",
		metric.WithDescription("Tasks waiting for a worker."),
	)

	m.registration, _ = meter.RegisterCallback(
		func(_ context.Context, o metric.Observer) error {
			o.ObserveInt64(running, p.workerCount.Load(), metric.WithAttributeSet(m.set))
			o.ObserveInt64(waiting, int64(p.WaitingTasks()), metric.WithAttributeSet(m.set))

			return nil
		},
		running,
		waiting,
	)
}

// add increments counter by one.
func (m *metrics) add(ctx context.Context, counter metric.Int64Counter) {
	if m == nil {
		return
	}

	counter.Add(ctx, 1, metric.WithAttributeSet(m.set))
}

// close stops reporting metrics for the pool.
func (m *metrics) close() {
	if m == nil || m.registration == nil {
		return
	}

	// The error can only be returned by a provider that rejects the
	// registration, and there is nothing useful to do about it while stopping.
	_ = m.registration.Unregister()
	m.registration = nil
}
