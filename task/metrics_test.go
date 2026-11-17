package task

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// collectMetrics reads every metric the pool recorded so far.
func collectMetrics(t *testing.T, reader *sdkmetric.ManualReader) metricdata.ResourceMetrics {
	t.Helper()

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() = %v, want nil", err)
	}

	return rm
}

// counterTotal sums every data point of a named Int64 sum. A counter that was
// never incremented reports no data point at all, so its total is 0.
func counterTotal(t *testing.T, rm metricdata.ResourceMetrics, name string) int64 {
	t.Helper()

	total, found := findCounter(t, rm, name)
	if !found {
		return 0
	}

	return total
}

// findCounter sums the data points of a named Int64 sum.
func findCounter(t *testing.T, rm metricdata.ResourceMetrics, name string) (int64, bool) {
	t.Helper()

	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s is %T, want metricdata.Sum[int64]", name, m.Data)
			}

			var total int64
			for _, point := range sum.DataPoints {
				total += point.Value
			}

			return total, true
		}
	}

	return 0, false
}

// gaugeValue returns the only data point of a named gauge, or ok == false when
// the gauge is no longer reported.
func gaugeValue(t *testing.T, rm metricdata.ResourceMetrics, name string) (int64, bool) {
	t.Helper()

	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("%s is %T, want metricdata.Gauge[int64]", name, m.Data)
			}

			if len(gauge.DataPoints) != 1 {
				t.Fatalf("%s has %d data points, want 1", name, len(gauge.DataPoints))
			}

			return gauge.DataPoints[0].Value, true
		}
	}

	return 0, false
}

// metricAttributes returns the attribute set recorded with a named metric.
func metricAttributes(t *testing.T, rm metricdata.ResourceMetrics, name string) attribute.Set {
	t.Helper()

	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s is %T, want metricdata.Sum[int64]", name, m.Data)
			}

			if len(sum.DataPoints) != 1 {
				t.Fatalf("%s has %d data points, want 1", name, len(sum.DataPoints))
			}

			return sum.DataPoints[0].Attributes
		}
	}

	t.Fatalf("metric %s was not recorded", name)

	return attribute.NewSet()
}

func TestMetricsReportOutcomes(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	pool := NewPool(4, WithMeterProvider(provider))

	for i := range 10 {
		pool.SubmitErr(func() error {
			if i%2 == 0 {
				return nil
			}

			return errors.New("odd")
		})
	}

	pool.StopAndWait()

	rm := collectMetrics(t, reader)

	if got := counterTotal(t, rm, "task.submitted"); got != 10 {
		t.Fatalf("task.submitted = %d, want 10", got)
	}

	if got := counterTotal(t, rm, "task.successful"); got != 5 {
		t.Fatalf("task.successful = %d, want 5", got)
	}

	if got := counterTotal(t, rm, "task.failed"); got != 5 {
		t.Fatalf("task.failed = %d, want 5", got)
	}

	if got := counterTotal(t, rm, "task.dropped"); got != 0 {
		t.Fatalf("task.dropped = %d, want 0", got)
	}

	if got := counterTotal(t, rm, "task.canceled"); got != 0 {
		t.Fatalf("task.canceled = %d, want 0", got)
	}
}

func TestMetricsReportDroppedAndCanceled(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	pool := NewPool(1, WithQueueSize(1), WithNonBlocking(true), WithMeterProvider(provider))

	release := make(chan struct{})
	pool.Submit(func() { <-release })
	pool.Submit(func() {})

	if _, ok := pool.TrySubmit(func() {}); ok {
		t.Fatal("TrySubmit on a full queue reported success")
	}

	close(release)
	pool.StopAndWait()

	if got := counterTotal(t, collectMetrics(t, reader), "task.dropped"); got != 1 {
		t.Fatalf("task.dropped = %d, want 1", got)
	}

	// A second pool reports the skipped queued task.
	canceledReader := sdkmetric.NewManualReader()
	canceledProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(canceledReader))

	ctx, cancel := context.WithCancel(context.Background())
	canceled := NewPool(1, WithContext(ctx), WithMeterProvider(canceledProvider))

	started := make(chan struct{})
	unblock := make(chan struct{})

	canceled.Submit(func() {
		close(started)
		<-unblock
	})
	canceled.Submit(func() {})

	<-started
	cancel()
	close(unblock)
	canceled.StopAndWait()

	if got := counterTotal(t, collectMetrics(t, canceledReader), "task.canceled"); got != 1 {
		t.Fatalf("task.canceled = %d, want 1", got)
	}
}

func TestMetricsReportRunningWorkers(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	pool := NewPool(4, WithMeterProvider(provider))

	release := make(chan struct{})
	started := make(chan struct{})

	pool.Submit(func() {
		close(started)
		<-release
	})
	<-started

	// The gauge is read when collected, so collect while a worker is busy.
	running, ok := gaugeValue(t, collectMetrics(t, reader), "task.workers.running")
	if !ok {
		t.Fatal("task.workers.running was not recorded")
	}

	if running != 1 {
		t.Fatalf("task.workers.running = %d, want 1", running)
	}

	close(release)
	pool.StopAndWait()

	// Stop unregisters the callback, so the gauge disappears entirely.
	if _, ok := gaugeValue(t, collectMetrics(t, reader), "task.workers.running"); ok {
		t.Fatal("task.workers.running is still reported after Stop")
	}
}

func TestMetricsAttributeSet(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	pool := NewPool(2,
		WithMeterProvider(provider),
		WithMetricAttributes(attribute.String("pool", "reports")),
	)
	pool.Submit(func() {}).Wait()
	pool.StopAndWait()

	attrs := metricAttributes(t, collectMetrics(t, reader), "task.submitted")

	value, ok := attrs.Value("pool")
	if !ok {
		t.Fatal("task.submitted has no pool attribute")
	}

	if value.AsString() != "reports" {
		t.Fatalf("pool attribute = %q, want %q", value.AsString(), "reports")
	}
}

func TestMetricsDisabledByDefault(t *testing.T) {
	// The default provider is the no-op provider, so a pool without an explicit
	// provider must work and simply record nothing.
	pool := NewPool(2)
	pool.Submit(func() {}).Wait()
	pool.StopAndWait()
}

func TestMetricsRegistrationStopsOnStop(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	pool := NewPool(2, WithMeterProvider(provider))
	pool.Submit(func() {}).Wait()
	pool.StopAndWait()

	// Collecting after the pool stopped must not panic even though the callback
	// was unregistered.
	rm := collectMetrics(t, reader)

	var foundGauge bool
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name == "task.workers.running" {
				foundGauge = true
			}
		}
	}

	if foundGauge {
		t.Fatal("the worker gauge is still reported after Stop unregistered it")
	}
}

func TestMetricsMeterProviderOption(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	p := NewPool(1, WithMeterProvider(provider))
	defer p.StopAndWait()

	if got := p.(*pool).meterProvider; got != metric.MeterProvider(provider) {
		t.Fatal("WithMeterProvider did not set the pool's meter provider")
	}
}
