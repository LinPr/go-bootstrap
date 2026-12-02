package slogcallerstack

import (
	"context"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
)

// NewCallerStackHandler wraps handler so records at or above level carry a
// "stack" attribute holding the caller's stack trace.
//
// It is the slog counterpart of zap.AddStacktrace, and level has the same
// meaning: pass slog.LevelError to attach a stack only to errors, or nil to
// never attach one.
//
// The trace starts at the call site regardless of what else is in the handler
// chain. Both this package and slogcallerdepth locate the caller from the
// record's PC, which slog captured at the call site, rather than by skipping
// handler type names, so middleware written outside this module is invisible to
// the trace.
//
// The trace costs one stack walk and one allocation per qualifying record, so
// keeping level at error or above is worth it on a hot path.
func NewCallerStackHandler(handler slog.Handler, level slog.Leveler) *callerStackHandler {
	return &callerStackHandler{
		handler: handler,
		level:   level,
	}
}

// callerStackHandler decorates the real handler with a stack trace attribute.
type callerStackHandler struct {
	handler slog.Handler
	level   slog.Leveler // nil disables stack traces
}

func (h *callerStackHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.handler.Enabled(ctx, l)
}

// Handle attaches the trace before delegating, because the trace walks the
// logging goroutine's stack: once this frame is popped the caller frames are
// still there, but the record would already be on its way out.
//
// The record is a copy, so adding the attribute does not affect the caller's
// slog.Record and the slog.Error(...) call sites stay unchanged.
func (h *callerStackHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.level != nil && r.Level >= h.level.Level() {
		if trace := stackTrace(r.PC); trace != "" {
			r.AddAttrs(slog.String("stack", trace))
		}
	}
	return h.handler.Handle(ctx, r)
}

func (h *callerStackHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &callerStackHandler{
		handler: h.handler.WithAttrs(attrs),
		level:   h.level,
	}
}

func (h *callerStackHandler) WithGroup(name string) slog.Handler {
	return &callerStackHandler{
		handler: h.handler.WithGroup(name),
		level:   h.level,
	}
}

// stackTrace renders the caller's stack in the same shape zap emits:
// "func\n\tfile:line" per frame, newest first, without the "goroutine N
// [running]:" banner that debug.Stack() prints.
//
// Rendering starts at the record's PC, which slog recorded as the frame that
// called it. Everything below that index is the handler chain — including slog's
// own internals and any wrapper the caller installed — so the first line is
// always the code that logged. That is deliberately not a name-based skip: no
// fixed list of handler types could cover wrappers written outside this module.
//
// It returns "" when pc is not on the current stack (zero, or a record built on
// another goroutine), because there is then no honest place to start.
func stackTrace(pc uintptr) string {
	if pc == 0 {
		return ""
	}

	var buf [64]uintptr
	n := runtime.Callers(2, buf[:]) // skip runtime.Callers and stackTrace
	pcs := buf[:n]

	start := -1
	for i := 0; i < n; i++ {
		if pcs[i] == pc {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}

	var b strings.Builder
	frames := runtime.CallersFrames(pcs[start:])
	for {
		f, more := frames.Next()
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(f.Function)
		b.WriteString("\n\t")
		b.WriteString(f.File)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(f.Line))
		if !more {
			return b.String()
		}
	}
}
