package slogcallerstack_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"runtime"
	"strings"
	"testing"

	"github.com/LinPr/go-bootstrap/otel/handler/slogcallerdepth"
	"github.com/LinPr/go-bootstrap/otel/handler/slogcallerstack"
)

// callerFrame resolves the record's PC to file, function and line.
//
// Record.Source() would be the direct way to read these, but it is a Go 1.25
// API and this branch still builds on Go 1.23. Record.PC itself is exported and
// holds a value captured by runtime.Callers, which is exactly what
// runtime.CallersFrames expects, so no return-address adjustment is needed.
func callerFrame(r slog.Record) (file, function string, line int) {
	if r.PC == 0 {
		return "", "", 0
	}
	f, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
	return f.File, f.Function, f.Line
}

// recordSink keeps the last record so the caller PC can be inspected.
type recordSink struct {
	inner slog.Handler
	last  slog.Record
}

func (s *recordSink) Enabled(ctx context.Context, l slog.Level) bool { return s.inner.Enabled(ctx, l) }

func (s *recordSink) Handle(ctx context.Context, r slog.Record) error {
	s.last = r.Clone()
	return s.inner.Handle(ctx, r)
}

func (s *recordSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recordSink{inner: s.inner.WithAttrs(attrs)}
}

func (s *recordSink) WithGroup(name string) slog.Handler {
	return &recordSink{inner: s.inner.WithGroup(name)}
}

// logFromComposeTest is the frame both handlers must agree on. noinline keeps it
// out of the caller so the expected frame cannot move.
//
//go:noinline
func logFromComposeTest(h slog.Handler) {
	slog.New(h).ErrorContext(context.Background(), "boom")
}

// TestStackAndDepthCompose covers the two wrappers working together. Both walk
// the stack themselves and locate the caller from the record's PC, so a
// regression in either handler shows up as the other handler's frame being
// reported as the caller.
func TestStackAndDepthCompose(t *testing.T) {
	cases := []struct {
		name  string
		build func(slog.Handler) slog.Handler
	}{
		{
			name: "stack outermost",
			build: func(sink slog.Handler) slog.Handler {
				return slogcallerstack.NewCallerStackHandler(
					slogcallerdepth.NewCallerDepthHandler(sink, 0), slog.LevelError)
			},
		},
		{
			name: "depth outermost",
			build: func(sink slog.Handler) slog.Handler {
				return slogcallerdepth.NewCallerDepthHandler(
					slogcallerstack.NewCallerStackHandler(sink, slog.LevelError), 0)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			sink := &recordSink{inner: slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})}

			logFromComposeTest(tc.build(sink))

			// The caller PC must land on this test file, not on a handler.
			file, _, line := callerFrame(sink.last)
			if file == "" {
				t.Fatalf("record has no source (PC == 0)")
			}
			if !strings.HasSuffix(file, "compose_test.go") {
				t.Fatalf("expected the caller to be compose_test.go, got %s:%d", file, line)
			}

			// The trace must start at the same function, with no handler frames.
			var rec map[string]any
			if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
				t.Fatalf("unmarshal %q: %v", buf.String(), err)
			}
			stack, _ := rec["stack"].(string)
			if stack == "" {
				t.Fatalf("expected a stack attribute")
			}
			if first := strings.SplitN(stack, "\n", 2)[0]; !strings.HasSuffix(first, "logFromComposeTest") {
				t.Fatalf("expected the trace to start at logFromComposeTest, got:\n%s", stack)
			}
			for _, unwanted := range []string{"callDepthHandler", "callerStackHandler", "log/slog."} {
				if strings.Contains(stack, unwanted) {
					t.Fatalf("expected %q to be absent from the trace, got:\n%s", unwanted, stack)
				}
			}
		})
	}
}

// unknownWrapper is a handler written outside this module. Nothing in the
// handlers knows its type name, so it stands in for any middleware a caller
// might install between the logger and the handler that writes output.
type unknownWrapper struct{ next slog.Handler }

func (w *unknownWrapper) Enabled(ctx context.Context, l slog.Level) bool {
	return w.next.Enabled(ctx, l)
}

func (w *unknownWrapper) Handle(ctx context.Context, r slog.Record) error {
	return w.next.Handle(ctx, r)
}

func (w *unknownWrapper) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &unknownWrapper{next: w.next.WithAttrs(attrs)}
}

func (w *unknownWrapper) WithGroup(name string) slog.Handler {
	return &unknownWrapper{next: w.next.WithGroup(name)}
}

// TestStackAndDepthCompose_UnknownWrapper is the regression test for a handler
// chain the module cannot recognise. Skipping frames by name only works for
// handlers this module ships, so both wrappers resolve the caller from the
// record's PC instead; an unfamiliar wrapper in the chain must change nothing.
func TestStackAndDepthCompose_UnknownWrapper(t *testing.T) {
	var buf bytes.Buffer
	sink := &recordSink{inner: slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})}

	// depth wraps the unknown wrapper, which wraps the stack handler, which
	// wraps the writer. The wrapper sits exactly where a name-based skip would
	// have stopped.
	h := slogcallerdepth.NewCallerDepthHandler(
		&unknownWrapper{
			next: slogcallerstack.NewCallerStackHandler(sink, slog.LevelError),
		},
		0,
	)
	logFromComposeTest(h)

	_, function, line := callerFrame(sink.last)
	if function == "" {
		t.Fatalf("record has no source (PC == 0)")
	}
	if !strings.HasSuffix(function, "logFromComposeTest") {
		t.Fatalf("expected the caller to be logFromComposeTest, got %s:%d", function, line)
	}

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal %q: %v", buf.String(), err)
	}
	stack, _ := rec["stack"].(string)
	if stack == "" {
		t.Fatalf("expected a stack attribute")
	}
	if first := strings.SplitN(stack, "\n", 2)[0]; !strings.HasSuffix(first, "logFromComposeTest") {
		t.Fatalf("expected the trace to start at logFromComposeTest, got:\n%s", stack)
	}
	if strings.Contains(stack, "unknownWrapper") {
		t.Fatalf("expected the unknown wrapper to be absent from the trace, got:\n%s", stack)
	}
}
