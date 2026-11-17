package slogcallerdepth

import (
	"context"
	"log/slog"
	"runtime"
)

// NewCallerDepthHandler wraps handler so the reported caller is the first frame
// above skip wrapper layers.
//
// skip has the same meaning as zap.AddCallerSkip: pass 1 when your own code
// wraps the logger once, 2 when it wraps twice. It is counted from the record's
// own PC, which is where slog recorded the call site.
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
	// r.PC is read before the rewrite: it is the anchor that locates the caller.
	r.PC = h.callerPC(r.PC)
	// h.state.add(r)
	return h.handler.Handle(ctx, r)
}

// callerPC returns the PC of the real call site, or 0 when the record carries
// no usable PC.
//
// The record's own PC is the anchor: slog put it there when the log call was
// made, so locating it in the current stack yields the caller no matter what
// handlers the logger is wrapped with. That is why no list of handler type names
// is needed — a wrapper written outside this module is transparent by
// construction.
//
// h.skip is counted in logical frames starting at the anchor, so an inlined
// wrapper still consumes exactly one skip. Inlined frames share a PC, which is
// why the flat index and the skip count are tracked separately.
//
// The raw runtime.Callers value must be returned: Frame.PC is a return address,
// and writing it back to Record.PC would be off.
func (h *callDepthHandler) callerPC(recordPC uintptr) uintptr {
	if recordPC == 0 {
		return 0 // nothing to anchor on: leave the record's source unset
	}

	var buf [32]uintptr
	n := runtime.Callers(2, buf[:]) // skip runtime.Callers and Handle itself
	pcs := buf[:n]

	idx := -1
	for i := 0; i < n; i++ {
		if pcs[i] == recordPC {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0 // PC belongs to another goroutine or a different stack
	}

	remaining := h.skip
	for i := idx; i < n; i++ {
		frames := runtime.CallersFrames([]uintptr{pcs[i]})
		for {
			if remaining == 0 {
				return pcs[i]
			}
			remaining--
			if _, more := frames.Next(); !more {
				break
			}
		}
	}
	return 0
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
