package slogcallerdepth

import (
	"context"
	"log/slog"
	"runtime"
	"strings"
)

// NewCallerDepthHandler wraps handler so the reported caller is the first frame
// above skip wrapper layers.
//
// skip has the same meaning as zap.AddCallerSkip: pass 1 when your own code
// wraps the logger once, 2 when it wraps twice.
func NewCallerDepthHandler(handler slog.Handler, skip int) *callDepthHandler {
	return &callDepthHandler{
		handler: handler,
		skip:    skip,
		// state: &pcFixState{},
	}
}

// callDepthHandler decorates the real handler (otelslog.Handler in production).
//
// skip has the same meaning as zap.AddCallerSkip: the number of wrapper layers
// the caller adds around its own logger. No function names need to be
// registered.
type callDepthHandler struct {
	handler slog.Handler
	skip    int
	// state *pcFixState
}

func (h *callDepthHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.handler.Enabled(ctx, l)
}

// Handle receives a copy of the record, so rewriting r.PC in place before
// delegating is safe. Callers never touch slog.Record and slog.Info(...) call
// sites stay unchanged.
func (h *callDepthHandler) Handle(ctx context.Context, r slog.Record) error {
	r.PC = h.callerPC()
	// h.state.add(r)
	return h.handler.Handle(ctx, r)
}

// callerPC returns the PC of the real call site.
//
// Frames inside the standard library (log/slog.*) are skipped automatically by
// function-name prefix, so callers do not have to care. The remaining wrapper
// layers are consumed by h.skip.
//
// The raw runtime.Callers value must be returned: Frame.PC is a return address,
// and writing it back to Record.PC would be off.
func (h *callDepthHandler) callerPC() uintptr {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:]) // skip runtime.Callers and Handle itself
	remaining := h.skip
	for i := 0; i < n; i++ {
		// Expand one PC at a time so inlined frames still match.
		f, _ := runtime.CallersFrames([]uintptr{pcs[i]}).Next()
		if isSlogInternal(f.Function) {
			continue
		}
		if remaining > 0 {
			remaining-- // this is one of the caller's wrappers; skip it
			continue
		}
		return pcs[i]
	}
	return 0
}

// isSlogInternal reports whether the frame belongs to log/slog itself or to this
// decorator.
func isSlogInternal(fn string) bool {
	return strings.HasPrefix(fn, "log/slog.") || strings.Contains(fn, "callDepthHandler")
}

func (h *callDepthHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &callDepthHandler{
		handler: h.handler.WithAttrs(attrs),
		skip:    h.skip,
		// state: h.state,
	}
}

func (h *callDepthHandler) WithGroup(name string) slog.Handler {
	return &callDepthHandler{
		handler: h.handler.WithGroup(name),
		skip:    h.skip,
		// state:   h.state,
	}
}
