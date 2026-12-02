package slogcallerstack

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// buildJSON returns a JSON handler that writes into buf, wrapped in the stack
// handler under test.
func buildJSON(buf *bytes.Buffer, level slog.Leveler) slog.Handler {
	base := slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	return NewCallerStackHandler(base, level)
}

func logAndDecode(t *testing.T, h slog.Handler, buf *bytes.Buffer, level slog.Level) map[string]any {
	t.Helper()

	slog.New(h).Log(context.Background(), level, "test message")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal %q: %v", buf.String(), err)
	}
	return rec
}

func TestCallerStackHandler_NilLevelNeverAttaches(t *testing.T) {
	var buf bytes.Buffer
	h := buildJSON(&buf, nil)

	rec := logAndDecode(t, h, &buf, slog.LevelError)
	if _, ok := rec["stack"]; ok {
		t.Fatalf("expected no stack attribute, got:\n%v", rec["stack"])
	}
}

func TestCallerStackHandler_LevelGatesTheTrace(t *testing.T) {
	var buf bytes.Buffer
	h := buildJSON(&buf, slog.LevelError)

	rec := logAndDecode(t, h, &buf, slog.LevelInfo)
	if _, ok := rec["stack"]; ok {
		t.Fatalf("expected no stack attribute at info level, got:\n%v", rec["stack"])
	}

	buf.Reset()
	rec = logAndDecode(t, h, &buf, slog.LevelError)
	if _, ok := rec["stack"]; !ok {
		t.Fatalf("expected a stack attribute at error level")
	}
}

// logFromDeepCallSite is the frame the trace should start at. noinline keeps the
// test from being inlined into the caller, which would move the expected frame.
//
//go:noinline
func logFromDeepCallSite(h slog.Handler) {
	slog.New(h).Error("from a helper")
}

func TestCallerStackHandler_TraceStartsAtTheCallSite(t *testing.T) {
	var buf bytes.Buffer
	h := buildJSON(&buf, slog.LevelError)

	logFromDeepCallSite(h)

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal %q: %v", buf.String(), err)
	}
	stack, _ := rec["stack"].(string)
	if stack == "" {
		t.Fatalf("expected a stack attribute")
	}

	lines := strings.Split(stack, "\n")

	// zap-shaped output: "func" then "\tfile:line", so it has to start with the
	// function that logged and not with a debug.Stack() frame.
	if !strings.HasSuffix(lines[0], "logFromDeepCallSite") {
		t.Fatalf("expected the first frame to be logFromDeepCallSite, got:\n%s", stack)
	}
	if !strings.HasPrefix(lines[1], "\t") || !strings.Contains(lines[1], "_test.go:") {
		t.Fatalf("expected the second line to be a tab-indented file:line, got:\n%s", stack)
	}

	// No debug.Stack() banner and no middleware noise.
	for _, unwanted := range []string{"goroutine ", "runtime/debug", "log/slog.", "callerStackHandler"} {
		if strings.Contains(stack, unwanted) {
			t.Fatalf("expected %q to be absent from the trace, got:\n%s", unwanted, stack)
		}
	}

	// The test function must still be in the trace: only the top frames are cut.
	if !strings.Contains(stack, "TestCallerStackHandler_TraceStartsAtTheCallSite") {
		t.Fatalf("expected the test frame to survive trimming, got:\n%s", stack)
	}
}

func TestCallerStackHandler_WithAttrsKeepsTheLevel(t *testing.T) {
	var buf bytes.Buffer
	h := buildJSON(&buf, slog.LevelError).WithAttrs([]slog.Attr{slog.String("component", "api")})

	rec := logAndDecode(t, h, &buf, slog.LevelError)
	if _, ok := rec["stack"]; !ok {
		t.Fatalf("expected the stack attribute to survive WithAttrs")
	}
	if rec["component"] != "api" {
		t.Fatalf("expected the attribute to be preserved, got %v", rec["component"])
	}
}

func TestCallerStackHandler_WithGroupKeepsTheLevel(t *testing.T) {
	var buf bytes.Buffer
	h := buildJSON(&buf, slog.LevelError).WithGroup("req")

	rec := logAndDecode(t, h, &buf, slog.LevelError)
	group, ok := rec["req"].(map[string]any)
	if !ok {
		t.Fatalf("expected a req group, got:\n%v", rec)
	}
	if _, ok := group["stack"]; !ok {
		t.Fatalf("expected the stack attribute inside the group, got:\n%v", group)
	}
}
