package otel

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LinPr/go-bootstrap/otel/handler/slogcallerdepth"
	"github.com/LinPr/go-bootstrap/otel/handler/slogcallerstack"
	"github.com/LinPr/go-bootstrap/otel/zapsugar"
	"github.com/go-logr/logr"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/bridges/otellogr"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
	"go.uber.org/zap"
)

type logrusState struct {
	output    io.Writer
	formatter logrus.Formatter
	level     logrus.Level
	hooks     logrus.LevelHooks
}

func snapshotLogrusState() logrusState {

	logger := logrus.StandardLogger()
	return logrusState{
		output:    logger.Out,
		formatter: logger.Formatter,
		level:     logger.Level,
		hooks:     logger.Hooks,
	}
}

func restoreLogrusState(state logrusState) {
	logger := logrus.StandardLogger()
	logger.Out = state.output
	logger.Formatter = state.formatter
	logger.Level = state.level
	logger.Hooks = state.hooks
}

func TestOtelLogger(t *testing.T) {
	previousSlog := slog.Default()
	previousZap := zap.L()
	previousLogrus := snapshotLogrusState()

	t.Cleanup(func() {
		slog.SetDefault(previousSlog)
		zap.ReplaceGlobals(previousZap)
		restoreLogrusState(previousLogrus)
		globalProvider = nil
	})

	tests := []struct {
		name       string
		loggerType LoggerType
	}{
		{name: "slog", loggerType: LoggerTypeSlog},
		// {name: "zap", loggerType: LoggerTypeZap},
		// {name: "logrus", loggerType: LoggerTypeLogrus},
		// {name: "logr", loggerType: LoggerTypeLogr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			globalProvider = nil

			config := newLoggerTestConfig(tt.loggerType)

			provider, err := NewOtelProviders(config)
			if err != nil {
				t.Fatalf("failed to initialize provider: %v", err)
			}

			runLoggerTest(t, tt.loggerType, provider)

			shutdownCtx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if err := ShutdownOtelProvider(shutdownCtx); err != nil {
				t.Fatalf("failed to shutdown provider: %v", err)
			}
		})
	}
}

func newLoggerTestConfig(loggerType LoggerType) *Config {
	return &Config{
		ServiceName:    "go-bootstrap",
		ServiceVersion: "1.0.0",
		ResourceAttributes: []AttributekeyValue{
			{Key: "additional.attribute_1", Value: "value1"},
			{Key: "additional.attribute.2", Value: "value2"},
		},
		Log: LogConfig{
			Enable:     true,
			Exporter:   ExporterTypeStdout,
			RemoteAddr: "http://10.86.11.34:5318/v1/logs",
			Level:      "error",
			Headers: map[string]string{
				"Authorization": "Basic cm9vdEBleGFtcGxlLmNvbTpDb21wbGV4cGFzcyMxMjM=",
				"stream-name":   "go-bootstrap",
			},
			Logger: loggerType,
			Pretty: false,
		},
		Trace: TraceConfig{
			Enable:     false,
			Exporter:   ExporterTypeHTTP,
			RemoteAddr: "http://10.86.11.34:5318/v1/traces",
			Headers: map[string]string{
				"Authorization": "Basic cm9vdEBleGFtcGxlLmNvbTpDb21wbGV4cGFzcyMxMjM=",
				"stream-name":   "go-bootstrap",
			},
			Pretty:        false,
			SamplingRatio: 1.0,
		},
		Metric: MetricConfig{
			Enable: false,
		},
	}
}

func runLoggerTest(t *testing.T, loggerType LoggerType, provider *OtelProviders) {
	t.Helper()

	tracer := otel.Tracer("logger-test-tracer")
	rootCtx, rootSpan := tracer.Start(t.Context(), "logger-test-root")
	defer rootSpan.End()

	emitLogger(t, loggerType, provider, rootCtx, "root")

	time.Sleep(2 * time.Second)
}

func emitLogger(t *testing.T, loggerType LoggerType, provider *OtelProviders, ctx context.Context, phase string) {
	t.Helper()

	message := string(loggerType) + ": " + phase + " telemetry check"
	type Person struct {
		Name   string
		Age    int
		gemder string
	}
	person := Person{Name: "Alice", Age: 30, gemder: "Female"}
	switch loggerType {
	case LoggerTypeSlog:
		slog.DebugContext(ctx, message+" debug", "phase", phase)
		slog.InfoContext(ctx, message+" info", "phase", phase)
		slog.WarnContext(ctx, message+" warn", "phase", phase)
		slog.ErrorContext(ctx, message+" error", "phase", phase)

		slog.Debug(message+" debug (person)", "phase", phase, "person", person)
		slog.Info(message+" info (person)", "phase", phase, "person", person)
		slog.Warn(message+" warn (person)", "phase", phase, "person", person)
		slog.Error(message+" error (person)", "phase", phase, "person", person)

		logger := slog.Default().WithGroup("sublogger")
		logger.DebugContext(ctx, message+" debug (sub)", "phase", phase)
		logger.InfoContext(ctx, message+" info (sub)", "phase", phase)
		logger.WarnContext(ctx, message+" warn (sub)", "phase", phase)
		logger.ErrorContext(ctx, message+" error (sub)", "phase", phase)

	case LoggerTypeZap:
		zap.L().Debug(message+" debug", zap.Any("context", ctx), zap.String("phase", phase))
		zap.L().Info(message+" info", zap.Any("context", ctx), zap.String("phase", phase))
		zap.L().Warn(message+" warn", zap.Any("context", ctx), zap.String("phase", phase))
		zap.L().Error(message+" error", zap.Any("context", ctx), zap.String("phase", phase))

		zapsugar.Debugw(ctx, message+" debug (zapsugar)", "phase", phase)
		zapsugar.Infow(ctx, message+" info (zapsugar)", "phase", phase)
		zapsugar.Warnw(ctx, message+" warn (zapsugar)", "phase", phase)
		zapsugar.Errorw(ctx, message+" error (zapsugar)", "phase", phase)

		zapsugar.Debugw(ctx, message+" debug (person)", "phase", phase, zap.Any("person", person))
		zapsugar.Infow(ctx, message+" info (person)", "phase", phase, zap.Any("person", person))
		zapsugar.Warnw(ctx, message+" warn (person)", "phase", phase, zap.Any("person", person))
		zapsugar.Errorw(ctx, message+" error (person)", "phase", phase, zap.Any("person", person))

		subLogger := zapsugar.NewSubScopedZapSugar("sublogger", zap.L().Sugar())
		subLogger.Infow(ctx, message+" info (sublogger)", "phase", phase)
		subLogger.Warnw(ctx, message+" warn (sublogger)", "phase", phase)
		subLogger.Errorw(ctx, message+" warn (sublogger)", "phase", phase)

		baggageLogger := zapsugar.NewSubScopedZapSugar("baggage-test", subLogger.Logger()).
			WithBaggageMembers("user.id", "request.id")
		ctxWithBaggage := addBaggageToCtx(ctx, "user.id", "12345", "request.id", "req-789", "session.id", "sess-ignored")
		baggageLogger.Warnw(ctxWithBaggage, message+" info (baggageLogger)", "phase", phase)
		baggageLogger.Errorw(ctxWithBaggage, message+" warn (baggageLogger)", "phase", phase)

		zap.ReplaceGlobals(baggageLogger.Logger().Desugar())
		zapsugar.Warnw(ctxWithBaggage, message+" debug (ReplaceGlobals)", "phase", phase)
		zapsugar.Errorw(ctxWithBaggage, message+" info (ReplaceGlobals)", "phase", phase)

	case LoggerTypeLogrus:
		logrus.WithContext(ctx).WithField("phase", phase).Debug(message + " debug")
		logrus.WithContext(ctx).WithField("phase", phase).Info(message + " info")
		logrus.WithContext(ctx).WithField("phase", phase).Warn(message + " warn")
		logrus.WithContext(ctx).WithField("phase", phase).Error(message + " error")

		subLogger := logrus.WithField("module", "sublogger")
		subLogger.WithContext(ctx).WithField("phase", phase).Info(message + " info (sub)")
		subLogger.WithContext(ctx).WithField("phase", phase).Warn(message + " warn (sub)")

	case LoggerTypeLogr:
		logger := logr.New(otellogr.NewLogSink("integration", otellogr.WithLoggerProvider(provider.GetLoggerProvider())))
		logger.WithValues("context", ctx, "phase", phase).V(1).Info(message + " debug")
		logger.WithValues("context", ctx, "phase", phase).Info(message + " info")
		logger.WithValues("context", ctx, "phase", phase).Error(fmt.Errorf("synthetic error"), message+" error")
	default:
		t.Fatalf("unsupported logger type: %s", loggerType)
	}
}

func addBaggageToCtx(ctx context.Context, pairs ...string) context.Context {
	members := make([]baggage.Member, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		m, _ := baggage.NewMember(pairs[i], pairs[i+1])
		members = append(members, m)
	}
	bag, _ := baggage.New(members...)
	return baggage.ContextWithBaggage(ctx, bag)
}

//go:noinline
func callslog(ctx context.Context, msg string) {
	slog.ErrorContext(ctx, msg)
}

// handleRequest is business code: it never touches slog, it only calls callslog.
// This is where the source is expected to point, i.e. the line calling callslog.
//
//go:noinline
func handleRequest(ctx context.Context, msg string) {
	callslog(ctx, msg)
}

// serviceA adds one more wrapper layer, simulating the
// service -> handleRequest -> callslog chain, to show that skip=2 still walks
// past two wrappers and lands on serviceA.
//
//go:noinline
func serviceA(ctx context.Context, msg string) {
	handleRequest(ctx, msg)
}

// recordSink is just an observation point: it fixes nothing, it only stores the
// Record it receives. That Record's PC has already been rewritten by
// slogcallerdepth.
type recordSink struct {
	inner slog.Handler
	mu    sync.Mutex
	last  slog.Record
}

func (s *recordSink) Enabled(ctx context.Context, l slog.Level) bool {
	return s.inner.Enabled(ctx, l)
}

func (s *recordSink) Handle(ctx context.Context, r slog.Record) error {
	s.mu.Lock()
	s.last = r.Clone()
	s.mu.Unlock()
	return s.inner.Handle(ctx, r)
}

func (s *recordSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recordSink{inner: s.inner.WithAttrs(attrs)}
}

func (s *recordSink) WithGroup(name string) slog.Handler {
	return &recordSink{inner: s.inner.WithGroup(name)}
}

// startSlogOtelProvider installs the real production slog handler through
// NewOtelProviders and returns it, so tests can decorate the handler that
// setupLoggerBridge actually builds.
func startSlogOtelProvider(t *testing.T) slog.Handler {
	t.Helper()

	previousSlog := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(previousSlog)
		globalProvider = nil
	})

	globalProvider = nil

	if _, err := NewOtelProviders(newLoggerTestConfig(LoggerTypeSlog)); err != nil {
		t.Fatalf("failed to initialize provider: %v", err)
	}
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := ShutdownOtelProvider(shutdownCtx); err != nil {
			t.Errorf("failed to shutdown provider: %v", err)
		}
	})

	return slog.Default().Handler()
}

// TestSlogCallerWithOtelProvider covers the production path: the terminal
// handler is the real otelslog bridge that setupLoggerBridge installs, so the
// decorators are verified against the handler that ships, not a stand-in.
func TestSlogCallerWithOtelProvider(t *testing.T) {
	otelHandler := startSlogOtelProvider(t)
	if _, ok := otelHandler.(*otelslog.Handler); !ok {
		t.Fatalf("expected the real otelslog handler, got %T", otelHandler)
	}

	// skip counts business frames: the decorated logger is installed as the
	// default, so business code stays untouched, exactly as in production.
	t.Run("skip counts business frames", func(t *testing.T) {
		for _, tc := range []struct {
			skip int
			want string
			run  func(ctx context.Context)
		}{
			{0, "callslog", func(ctx context.Context) { callslog(ctx, "direct") }},
			{1, "handleRequest", func(ctx context.Context) { handleRequest(ctx, "one wrapper") }},
			{2, "serviceA", func(ctx context.Context) { serviceA(ctx, "two wrappers") }},
		} {
			t.Run(fmt.Sprintf("skip=%d/%s", tc.skip, tc.want), func(t *testing.T) {
				sink := &recordSink{inner: otelHandler}
				slog.SetDefault(slog.New(slogcallerdepth.NewCallerDepthHandler(sink, tc.skip)))
				t.Cleanup(func() { slog.SetDefault(slog.New(otelHandler)) })

				tc.run(t.Context())

				checkSource(t, sink.last, tc.want, 0)
			})
		}
	})

	// Neither the nesting order of the two decorators nor the number of handler
	// layers this module cannot name may move the reported caller.
	t.Run("handler layers and order", func(t *testing.T) {
		for _, order := range []string{"depth outermost", "stack outermost"} {
			for _, layers := range []int{0, 1, 5, 20} {
				t.Run(fmt.Sprintf("%s/layers=%d", order, layers), func(t *testing.T) {
					sink := &recordSink{inner: otelHandler}
					wantLine := logFromOtelBridge(decoratedOtelChain(sink, layers, order == "depth outermost"))

					checkSource(t, sink.last, "logFromOtelBridge", wantLine)
					checkStack(t, sink.last, "logFromOtelBridge", wantLine)
				})
			}
		}
	})

	// The bridge reads the record's PC directly, so the rewrite must be visible
	// in the exported code.* attributes, not only in the slog.Record.
	t.Run("exported attributes", func(t *testing.T) {
		provider := &captureLoggerProvider{}
		bridge := otelslog.NewHandler(
			"global",
			otelslog.WithLoggerProvider(provider),
			otelslog.WithSource(true),
		)

		wantLine := logFromOtelBridge(decoratedOtelChain(bridge, 3, true))
		attrs := attributesOf(provider.last(t))

		for key, want := range map[string]string{
			"code.file.path":     "init_otel_test.go",
			"code.function.name": "logFromOtelBridge",
		} {
			if got := attrs[key].AsString(); !strings.HasSuffix(got, want) {
				t.Fatalf("expected %s to end with %q, got %q", key, want, got)
			}
		}
		if got := attrs["code.line.number"].AsInt64(); got != int64(wantLine) {
			t.Fatalf("expected code.line.number %d, got %d", wantLine, got)
		}
		checkTrace(t, attrs["stack"].AsString(), "logFromOtelBridge", wantLine)
	})

	// Wait for the stdout exporter to flush the records.
	time.Sleep(2 * time.Second)
}

// passThroughHandler is a handler written outside this module: nothing in
// slogcallerdepth or slogcallerstack knows its name, so it stands in for any
// middleware a caller installs between the logger and the otel bridge.
type passThroughHandler struct{ next slog.Handler }

func (h *passThroughHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *passThroughHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.next.Handle(ctx, r)
}

func (h *passThroughHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &passThroughHandler{next: h.next.WithAttrs(attrs)}
}

func (h *passThroughHandler) WithGroup(name string) slog.Handler {
	return &passThroughHandler{next: h.next.WithGroup(name)}
}

// passThroughLayers wraps h in n handlers this module cannot recognise.
func passThroughLayers(h slog.Handler, n int) slog.Handler {
	for i := 0; i < n; i++ {
		h = &passThroughHandler{next: h}
	}
	return h
}

// decoratedOtelChain builds the chain under test above the real otelslog
// handler: the two decorators in either order, with n unknown handlers between
// them and the bridge. Handler depth must not affect the reported caller, so
// every combination must resolve to the same business frame.
func decoratedOtelChain(otelHandler slog.Handler, layers int, depthOutermost bool) slog.Handler {
	base := passThroughLayers(otelHandler, layers)
	if depthOutermost {
		return slogcallerdepth.NewCallerDepthHandler(
			slogcallerstack.NewCallerStackHandler(base, slog.LevelError), 0)
	}
	return slogcallerstack.NewCallerStackHandler(
		slogcallerdepth.NewCallerDepthHandler(base, 0), slog.LevelError)
}

// logFromOtelBridge is the call site every otel-bridge test expects to be
// reported. It returns the line of the slog call, read from the runtime, so the
// assertion cannot drift when the file is edited.
//
//go:noinline
func logFromOtelBridge(h slog.Handler) (line int) {
	_, _, line, _ = runtime.Caller(0)
	slog.New(h).ErrorContext(context.Background(), "otel bridge")
	return line + 1
}

// checkSource asserts the record points at wantFunc in init_otel_test.go, and
// at wantLine too when it is non-zero.
func checkSource(t *testing.T, r slog.Record, wantFunc string, wantLine int) {
	t.Helper()

	src := r.Source()
	if src == nil {
		t.Fatalf("record has no source (PC == 0)")
	}
	if !strings.HasSuffix(src.Function, wantFunc) || !strings.HasSuffix(src.File, "init_otel_test.go") {
		t.Fatalf("expected %s in init_otel_test.go, got %s (%s:%d)", wantFunc, src.Function, src.File, src.Line)
	}
	if wantLine != 0 && src.Line != wantLine {
		t.Fatalf("expected line %d, got %d", wantLine, src.Line)
	}
}

// checkStack asserts the record carries a trace that starts at the caller.
func checkStack(t *testing.T, r slog.Record, wantFunc string, wantLine int) {
	t.Helper()

	var stack string
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "stack" {
			stack = a.Value.String()
			return false
		}
		return true
	})
	checkTrace(t, stack, wantFunc, wantLine)
}

// checkTrace asserts the trace starts at wantFunc, mentions wantLine, and holds
// no handler frames: neither this module's decorators nor the unrecognised
// pass-through layers nor the bridge may leak in.
func checkTrace(t *testing.T, trace, wantFunc string, wantLine int) {
	t.Helper()

	if first, _, _ := strings.Cut(trace, "\n"); !strings.HasSuffix(first, wantFunc) {
		t.Fatalf("expected the trace to start at %s, got:\n%s", wantFunc, trace)
	}
	if want := fmt.Sprintf(":%d", wantLine); !strings.Contains(trace, want) {
		t.Fatalf("expected the trace to mention %s, got:\n%s", want, trace)
	}
	for _, unwanted := range []string{"passThroughHandler", "callDepthHandler", "callerStackHandler", "log/slog.", "otelslog"} {
		if strings.Contains(trace, unwanted) {
			t.Fatalf("expected %q to be absent from the trace, got:\n%s", unwanted, trace)
		}
	}
}

// captureLoggerProvider is an in-memory log.LoggerProvider. It records what the
// otelslog bridge emits, so the exported code.* attributes can be asserted
// instead of the intermediate slog.Record.
type captureLoggerProvider struct {
	embedded.LoggerProvider
	mu      sync.Mutex
	records []otellog.Record
}

func (p *captureLoggerProvider) Logger(string, ...otellog.LoggerOption) otellog.Logger {
	return &captureLogger{provider: p}
}

func (p *captureLoggerProvider) last(t *testing.T) otellog.Record {
	t.Helper()

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.records) == 0 {
		t.Fatalf("expected the bridge to emit a record, got none")
	}
	return p.records[len(p.records)-1]
}

type captureLogger struct {
	embedded.Logger
	provider *captureLoggerProvider
}

func (l *captureLogger) Emit(_ context.Context, r otellog.Record) {
	l.provider.mu.Lock()
	l.provider.records = append(l.provider.records, r.Clone())
	l.provider.mu.Unlock()
}

func (l *captureLogger) Enabled(context.Context, otellog.EnabledParameters) bool { return true }

// attributesOf flattens a log.Record into a map keyed by attribute name.
func attributesOf(r otellog.Record) map[string]attribute.Value {
	out := make(map[string]attribute.Value)
	r.WalkAttributes(func(kv attribute.KeyValue) bool {
		out[string(kv.Key)] = kv.Value
		return true
	})
	return out
}
