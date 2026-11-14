package otel

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LinPr/go-bootstrap/otel/handler/slogcallerdepth"
	"github.com/LinPr/go-bootstrap/otel/zapsugar"
	"github.com/go-logr/logr"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/bridges/otellogr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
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

func sourceFunc(r slog.Record) string {
	src := r.Source()
	if src == nil {
		return "<nil>"
	}
	fn := src.Function
	if i := strings.LastIndex(fn, "/"); i >= 0 {
		fn = fn[i+1:] // drop the import path
	}
	if i := strings.Index(fn, "."); i >= 0 {
		fn = fn[i+1:] // drop the package name, keep "Func" or "(*T).Method"
	}
	return fn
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

// TestSlogCallerDepth initializes a dedicated otel provider through the same
// path as TestOtelLogger, then logs normally with slog to observe which line the
// caller lands on. It makes no assertions.
func TestSlogCallerDepth(t *testing.T) {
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

	// The handler used in production: otelslog.NewHandler("global", WithSource(true)),
	// wrapped by setupLoggerBridge into slog.New and installed with SetDefault.
	otelHandler := slog.Default().Handler()
	t.Logf("wrapped handler = %T", otelHandler)

	ctx := t.Context()

	// callslog uses the package-level slog.ErrorContext, so install the decorated
	// logger back as the default: business code stays untouched and the fix
	// happens entirely at initialization time.
	cases := []struct {
		name string
		skip int
		run  func()
	}{
		{
			name: "skip=0",
			skip: 0,
			run:  func() { slog.ErrorContext(ctx, "direct") },
		},
		{
			name: "skip=1",
			skip: 1,
			run:  func() { handleRequest(ctx, "one wrapper") },
		},
		{
			name: "skip=2",
			skip: 2,
			run:  func() { serviceA(ctx, "two wrappers") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// sink lives inside slogcallerdepth, so the PC is already corrected.
			sink := &recordSink{inner: otelHandler}
			h := slogcallerdepth.NewCallerDepthHandler(sink, tc.skip)
			slog.SetDefault(slog.New(h))
			t.Cleanup(func() { slog.SetDefault(slog.New(otelHandler)) })

			tc.run()

			r := sink.last
			src := r.Source()
			if src == nil {
				t.Fatalf("record has no source (PC == 0)")
			}
			t.Logf("source = %s (%s:%d)", sourceFunc(r), src.File, src.Line)
		})
	}

	// Wait for the stdout exporter to flush the records.
	time.Sleep(2 * time.Second)
}
