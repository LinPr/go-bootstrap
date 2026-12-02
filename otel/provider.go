package otel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/LinPr/go-bootstrap/otel/handler/slogjson"
	"github.com/LinPr/go-bootstrap/otel/kv"
	"github.com/LinPr/go-bootstrap/otel/processor/severity"
	client_prometheus "github.com/prometheus/client_golang/prometheus"
	client_prometheus_collectors "github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/otlptranslator"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/contrib/bridges/otelzap"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.30.0"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// OtelProviders holds the OpenTelemetry providers.
type OtelProviders struct {
	logProvider    *log.LoggerProvider
	traceProvider  *trace.TracerProvider
	metricProvider *metric.MeterProvider
}

// newOtelProviders creates a new OpenTelemetry provider set.
func newOtelProviders(config *Config) (*OtelProviders, error) {

	conf := DefaultConfig()
	if config != nil {
		// Top-level fields.
		conf.ServiceName = cmp.Or(config.ServiceName, conf.ServiceName)
		conf.ServiceVersion = cmp.Or(config.ServiceVersion, conf.ServiceVersion)
		conf.ResourceAttributes = slices.Clone(config.ResourceAttributes)

		// Log config.
		conf.Log.Enable = config.Log.Enable
		conf.Log.Exporter = cmp.Or(config.Log.Exporter, conf.Log.Exporter)
		conf.Log.Logger = cmp.Or(config.Log.Logger, conf.Log.Logger)
		conf.Log.Level = cmp.Or(config.Log.Level, conf.Log.Level)
		conf.Log.RemoteAddr = cmp.Or(config.Log.RemoteAddr, conf.Log.RemoteAddr)
		maps.Copy(conf.Log.Headers, config.Log.Headers)

		conf.Log.Pretty = config.Log.Pretty
		conf.Log.AttributeCountLimit = cmp.Or(config.Log.AttributeCountLimit, conf.Log.AttributeCountLimit)
		conf.Log.Rotate.Filename = cmp.Or(config.Log.Rotate.Filename, conf.Log.Rotate.Filename)
		conf.Log.Rotate.MaxMB = cmp.Or(config.Log.Rotate.MaxMB, conf.Log.Rotate.MaxMB)
		conf.Log.Rotate.MaxDay = cmp.Or(config.Log.Rotate.MaxDay, conf.Log.Rotate.MaxDay)
		conf.Log.Rotate.MaxBackups = cmp.Or(config.Log.Rotate.MaxBackups, conf.Log.Rotate.MaxBackups)
		conf.Log.Rotate.LocalTime = config.Log.Rotate.LocalTime
		conf.Log.Rotate.Compress = config.Log.Rotate.Compress

		// Trace config.
		conf.Trace.Enable = config.Trace.Enable
		conf.Trace.Exporter = cmp.Or(config.Trace.Exporter, conf.Trace.Exporter)
		conf.Trace.RemoteAddr = cmp.Or(config.Trace.RemoteAddr, conf.Trace.RemoteAddr)
		maps.Copy(conf.Trace.Headers, config.Trace.Headers)
		conf.Trace.Pretty = config.Trace.Pretty
		conf.Trace.SamplingRatio = cmp.Or(config.Trace.SamplingRatio, conf.Trace.SamplingRatio)

		// Metric config.
		conf.Metric.Enable = config.Metric.Enable
		conf.Metric.Exporter = cmp.Or(config.Metric.Exporter, conf.Metric.Exporter)
		conf.Metric.RemoteAddr = cmp.Or(config.Metric.RemoteAddr, conf.Metric.RemoteAddr)
		maps.Copy(conf.Metric.Headers, config.Metric.Headers)
		conf.Metric.Pretty = config.Metric.Pretty
		conf.Metric.IntervalSeconds = cmp.Or(config.Metric.IntervalSeconds, conf.Metric.IntervalSeconds)
		conf.Metric.EnableRuntimeMetrics = config.Metric.EnableRuntimeMetrics
		conf.Metric.CardinalityLimit = cmp.Or(config.Metric.CardinalityLimit, conf.Metric.CardinalityLimit)
	}

	p := &OtelProviders{
		logProvider:    nil,
		traceProvider:  nil,
		metricProvider: nil,
	}

	if err := p.initialize(conf); err != nil {
		return nil, err
	}

	return p, nil
}

// initialize initializes the OpenTelemetry SDK.
func (p *OtelProviders) initialize(c *Config) error {
	// Set up context propagation.
	p.initPropagator()

	// Create the resource.
	res, err := p.createResource(c.ServiceName, c.ServiceVersion, c.ResourceAttributes)
	if err != nil {
		return fmt.Errorf("failed to create resource: %w", err)
	}

	// Initialize logs.
	if err := p.initLog(&c.Log, res); err != nil {
		return fmt.Errorf("failed to initialize log provider: %w", err)
	}

	// Initialize traces.
	if err := p.initTrace(c.Trace, res); err != nil {
		return fmt.Errorf("failed to initialize trace provider: %w", err)
	}

	// Initialize metrics.
	if err := p.initMetric(c.Metric, res); err != nil {
		return fmt.Errorf("failed to initialize metric provider: %w", err)
	}

	return nil
}

// createResource creates an OpenTelemetry resource.
func (p *OtelProviders) createResource(serviceName, serviceVersion string, resourceAttributes []AttributekeyValue) (*resource.Resource, error) {

	attrs := make([]attribute.KeyValue, 0, len(resourceAttributes))
	for _, ra := range resourceAttributes {
		attrs = append(attrs, kv.FromNameValue(ra.Key, ra.Value))
	}
	return resource.New(
		context.Background(),
		resource.WithFromEnv(), // Read environment variables first.
		resource.WithAttributes( // Set service information last so it wins.
			semconv.ServiceNameKey.String(serviceName),
			semconv.ServiceVersionKey.String(serviceVersion),
		),
		resource.WithAttributes(attrs...),
		// resource.WithHost(),  // not recommend, may cause high cardinality
		// resource.WithProcess(),
		// resource.WithTelemetrySDK(),

	)
}

// initPropagator initializes the propagator.
func (p *OtelProviders) initPropagator() {
	prop := propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	)
	otel.SetTextMapPropagator(prop)
}

// initLog initializes the log provider.
func (p *OtelProviders) initLog(logConfig *LogConfig, res *resource.Resource) error {
	if !logConfig.Enable {
		return nil
	}

	logExporter, err := p.createLogExporter(logConfig)
	if err != nil {
		return fmt.Errorf("failed to create log exporter: %w", err)
	}

	var processor log.Processor
	processor = log.NewBatchProcessor(
		logExporter,
	)
	if logConfig.Logger == LoggerTypeSlog {
		slogSeverity, _, err := severity.ParseLogLevel(logConfig.Level)
		if err != nil {
			return err
		}
		processor = severity.NewSeverityProcessor(
			processor,
			slogSeverity,
		)
	}

	p.logProvider = log.NewLoggerProvider(
		log.WithProcessor(
			processor,
		),
		log.WithResource(res),
		log.WithAttributeCountLimit(logConfig.AttributeCountLimit),
	)

	// TODO: update this to use logs api not ask when otel 1.47 version released
	global.SetLoggerProvider(p.logProvider)

	// Configure the global log bridge based on the selected logger type.
	if err := p.setupLoggerBridge(logConfig); err != nil {
		return fmt.Errorf("failed to setup logger bridge: %w", err)
	}

	slog.Info("log provider initialized", "exporter", string(logConfig.Exporter), "logger", string(logConfig.Logger))
	return nil
}

// setupLoggerBridge configures the log bridge.
func (p *OtelProviders) setupLoggerBridge(logConfig *LogConfig) error {

	_, zapLevel, err := severity.ParseLogLevel(logConfig.Level)
	if err != nil {
		return err
	}

	switch logConfig.Logger {
	case LoggerTypeSlog:
		var handler slog.Handler
		handler = otelslog.NewHandler(
			"global",
			otelslog.WithLoggerProvider(p.logProvider),
			otelslog.WithSource(true),
		)

		// Wrap the otelslog handler so struct/map/slice attributes are JSON
		// encoded here, before the bridge flattens them via fmt %+v.
		// Note: when serializing structs, unexported fields are not serialized;
		// enable this behavior as appropriate.
		if logConfig.Pretty {
			handler = slogjson.NewjsonHandler(handler, logConfig.Pretty)
		}

		logger := slog.New(handler)
		slog.SetDefault(logger)

	case LoggerTypeZap:
		zap.NewExample()
		logger := zap.New(
			otelzap.NewCore(
				"global",
				otelzap.WithLoggerProvider(p.logProvider),
			),
			zap.IncreaseLevel(zapLevel),
			zap.AddCaller(),
			zap.AddStacktrace(zapcore.ErrorLevel),
		)
		zap.ReplaceGlobals(logger)

	case LoggerTypeLogrus:

		// hook := otellogrus.NewHook(
		// 	"global",
		// 	otellogrus.WithLoggerProvider(p.logProvider),
		// )
		// logger := logrus.New()
		// logger.AddHook(hook)
		// logger.SetLevel(logrusLevel)

		// // Set as the global logger.
		// logrus.SetFormatter(logger.Formatter)
		// logrus.SetOutput(logger.Out)
		// logrus.SetLevel(logger.Level)
		// logrus.AddHook(hook)

	case LoggerTypeLogr:
		// logSink := otellogr.NewLogSink(
		// 	"global",
		// 	otellogr.WithLoggerProvider(p.logProvider),
		// )
		// // logr instances are managed by the caller; this only creates an example.
		// loggger := logr.New(logSink)
		// // TODO:
		// _ = loggger // Avoid unused warnings; applications can use this logger.
		// // otel.SetLogger(loggger)
	default:
		return fmt.Errorf("unsupported logger type: %s", logConfig.Logger)
	}

	return nil
}

// initTrace initializes the trace provider.
func (p *OtelProviders) initTrace(traceConfig TraceConfig, res *resource.Resource) error {
	if !traceConfig.Enable {
		return nil
	}

	traceExporter, err := createTraceExporter(traceConfig)
	if err != nil {
		return fmt.Errorf("failed to create trace exporter: %w", err)
	}

	sampler := trace.ParentBased(trace.TraceIDRatioBased(traceConfig.SamplingRatio))
	p.traceProvider = trace.NewTracerProvider(
		trace.WithSampler(sampler),
		trace.WithBatcher(traceExporter, trace.WithBatchTimeout(time.Second)),
		trace.WithResource(res),
	)

	otel.SetTracerProvider(p.traceProvider)

	slog.Info("trace provider initialized", "exporter", string(traceConfig.Exporter))
	return nil
}

// initMetric initializes the metric provider.
func (p *OtelProviders) initMetric(metricConfig MetricConfig, res *resource.Resource) error {
	if !metricConfig.Enable {
		return nil
	}

	promeExporter, err := prometheus.New(
		prometheus.WithTranslationStrategy(otlptranslator.NoTranslation),
	)
	if err != nil {
		return fmt.Errorf("failed to create prometheus exporter: %w", err)
	}

	// The Prometheus exporter registers itself into the process-wide default
	// registry, and so do the client_golang collectors that are created lazily
	// the first time that registry is gathered. Unregister them here so the
	// runtime metrics above are the only Go/process metrics on /metrics,
	// instead of being duplicated next to go_memstats_*/process_*.
	client_prometheus.Unregister(client_prometheus_collectors.NewProcessCollector(client_prometheus_collectors.ProcessCollectorOpts{}))
	client_prometheus.Unregister(client_prometheus_collectors.NewGoCollector())

	otlpExporter, err := createMetricExporter(metricConfig)
	if err != nil {
		return fmt.Errorf("failed to create metric exporter: %w", err)
	}

	// both OTLP and Prometheus readers are added to the meter provider.
	meterProvider := metric.NewMeterProvider(
		metric.WithReader(
			promeExporter,
		),
		metric.WithReader(
			metric.NewPeriodicReader(
				otlpExporter,
				metric.WithInterval(time.Duration(metricConfig.IntervalSeconds)*time.Second),
				// metric.WithTimeout()
			),
		),
		metric.WithResource(res),
		metric.WithCardinalityLimit(metricConfig.CardinalityLimit),
		metric.WithExemplarFilter(exemplar.TraceBasedFilter),
	)

	p.metricProvider = meterProvider
	otel.SetMeterProvider(meterProvider)

	// Enable Go runtime metrics.
	if metricConfig.EnableRuntimeMetrics {
		if err := runtime.Start(
			runtime.WithMinimumReadMemStatsInterval(time.Duration(metricConfig.IntervalSeconds) * time.Second),
		); err != nil {
			return fmt.Errorf("failed to start runtime metrics: %w", err)
		}
	}

	slog.Info("metric provider initialized", "exporter", string(metricConfig.Exporter))
	return nil
}

// Shutdown closes all providers.
func (p *OtelProviders) Shutdown(ctx context.Context) error {
	var errs []error

	if p.logProvider != nil {
		_ = p.logProvider.ForceFlush(ctx)
		if err := p.logProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("log provider shutdown: %w", err))
		}
	}

	if p.traceProvider != nil {
		_ = p.traceProvider.ForceFlush(ctx)
		if err := p.traceProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("trace provider shutdown: %w", err))
		}
	}

	if p.metricProvider != nil {
		_ = p.metricProvider.ForceFlush(ctx)
		if err := p.metricProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("metric provider shutdown: %w", err))
		}
	}

	return errors.Join(errs...)
}
