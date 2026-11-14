package slogcallerdepth

import (
	"context"
	"log/slog"
	"runtime"
	"strings"
)

// newcallDepthHandler 按「包装层深度」构造装饰器。
// skip 语义同 zap.AddCallerSkip：自己多包了一层就填 1，多包两层就填 2。
func NewCallerDepthHandler(handler slog.Handler, skip int) *callDepthHandler {
	return &callDepthHandler{
		handler: handler,
		skip:    skip,
		// state: &pcFixState{},
	}
}

// callDepthHandler 装饰真正的 handler（生产链路上就是 otelslog.Handler）。
//
// skip 的语义同 zap.AddCallerSkip：调用方在自己的 Logger 外面又包了几层
// 包装函数，就填几。不需要登记任何函数名。
type callDepthHandler struct {
	handler slog.Handler
	skip    int
	// state *pcFixState
}

func (h *callDepthHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.handler.Enabled(ctx, l)
}

// Handle 收的是值副本，就地改写 r.PC 再转交 handler 即可，
// 因此调用方完全不需要接触 slog.Record，slog.Info(...) 写法也不变。
func (h *callDepthHandler) Handle(ctx context.Context, r slog.Record) error {
	r.PC = h.callerPC()
	// h.state.add(r)
	return h.handler.Handle(ctx, r)
}

// callerPC 返回真实调用点的 PC。
//
// stdlib 内部的帧（log/slog.*）按函数名前缀自动跳过，不需要用户参与；
// 剩下的包装层数由 h.skip 决定。
//
// 必须返回 runtime.Callers 的原始值：Frame.PC 是返回地址，写回 Record.PC 会偏。
func (h *callDepthHandler) callerPC() uintptr {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:]) // 跳过 runtime.Callers 与 Handle 自身
	remaining := h.skip
	for i := 0; i < n; i++ {
		// 逐 PC 展开，被内联的帧也能正确命中。
		f, _ := runtime.CallersFrames([]uintptr{pcs[i]}).Next()
		if isSlogInternal(f.Function) {
			continue
		}
		if remaining > 0 {
			remaining-- // 这是调用方自己的包装层，跳过
			continue
		}
		return pcs[i]
	}
	return 0
}

// isSlogInternal 判断帧是否属于 log/slog 自身或本装饰器。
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
