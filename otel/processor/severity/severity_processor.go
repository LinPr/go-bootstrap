package severity

import (
	"context"

	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/sdk/log"
)

// severityProcessor wraps a downstream log.Processor and drops records whose
// severity is below minSeverity. By also implementing Enabled it lets the
// bridge skip building records below the floor. Modeled on the upstream
// minsev.LogProcessor; the floor comes from the injected log level config.
type severityProcessor struct {
	log.Processor
	minSeverity otellog.Severity
}

var _ log.Processor = (*severityProcessor)(nil)

// NewSeverityProcessor wraps downstream with a minimum severity floor.
func NewSeverityProcessor(downstream log.Processor, minSeverity otellog.Severity) *severityProcessor {
	return &severityProcessor{
		Processor:   downstream,
		minSeverity: minSeverity,
	}
}

// OnEmit forwards the record downstream only when it meets the severity floor.
func (p *severityProcessor) OnEmit(ctx context.Context, record *log.Record) error {
	if record.Severity() >= p.minSeverity {
		return p.Processor.OnEmit(ctx, record)
	}
	return nil
}

// Enabled reports enabled only when the severity meets the floor.
//
// It cannot also defer to the wrapped processor: log.Processor gained its own
// Enabled method after sdk/log v0.14.0, which the Go 1.23 branch still pins, so
// there is nothing to delegate to here. The floor check alone still lets the
// bridge skip building records below the configured severity.
func (p *severityProcessor) Enabled(ctx context.Context, param log.EnabledParameters) bool {
	return param.Severity >= p.minSeverity
}
