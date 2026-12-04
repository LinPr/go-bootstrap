# API surface (offline fallback)

This is a snapshot for when `go doc` cannot run. **If the installed source disagrees
with this file, the installed source is correct** — confirm with:

```bash
go doc github.com/LinPr/go-bootstrap/otel
go doc github.com/LinPr/go-bootstrap/otel/filelog
go doc github.com/LinPr/go-bootstrap/otel/handler/slogbaggage
go doc github.com/LinPr/go-bootstrap/otel/handler/slogcallerdepth
go doc github.com/LinPr/go-bootstrap/otel/handler/slogcallerstack
go doc github.com/LinPr/go-bootstrap/otel/handler/slogjson
go doc github.com/LinPr/go-bootstrap/otel/processor/severity
go doc github.com/LinPr/go-bootstrap/otel/kv
go doc github.com/LinPr/go-bootstrap/http
go doc github.com/LinPr/go-bootstrap/grpc
go doc github.com/LinPr/go-bootstrap/gin
go doc github.com/LinPr/go-bootstrap/resty
```

and mention the discrepancy in the hand-off so the skill gets updated.

## `otel`

```go
func NewOtelProviders(config *Config) (*OtelProviders, error)
func ShutdownOtelProvider(ctx context.Context) error
func GetOtelProvider() *OtelProviders

type OtelProviders struct{ /* unexported fields */ }
func (p *OtelProviders) Shutdown(ctx context.Context) error
func (p *OtelProviders) GetLoggerProvider() log.LoggerProvider
func (p *OtelProviders) GetTracerProvider() trace.TracerProvider
func (p *OtelProviders) GetMeterProvider() metric.MeterProvider

func DefaultConfig() *Config

type Config struct {
    ServiceName        string
    ServiceVersion     string
    ResourceAttributes []AttributekeyValue
    Log                LogConfig
    Trace              TraceConfig
    Metric             MetricConfig
}

type AttributekeyValue struct {
    Key   string
    Value any
}

type LogConfig struct {
    Enable              bool
    Exporter            ExporterType
    Logger              LoggerType
    Level               string
    RemoteAddr          string
    Headers             map[string]string
    Pretty              bool
    Rotate              Rotate
    AttributeCountLimit int
}

type Rotate struct {
    Filename   string
    MaxMB      int
    MaxDay     int
    MaxBackups int
    LocalTime  bool
    Compress   bool
}

type TraceConfig struct {
    Enable        bool
    Exporter      ExporterType
    RemoteAddr    string
    Headers       map[string]string
    Pretty        bool
    SamplingRatio float64
}

type MetricConfig struct {
    Enable               bool
    Exporter             ExporterType
    RemoteAddr           string
    Headers              map[string]string
    Pretty               bool
    IntervalSeconds      int
    EnableRuntimeMetrics bool
    CardinalityLimit     int
}

type ExporterType string
const (
    ExporterTypeStdout       ExporterType = "stdout"
    ExporterTypeHTTP         ExporterType = "http"
    ExporterTypeGRPC         ExporterType = "grpc"
    ExporterTypeFile         ExporterType = "file"
    ExporterTypeFileJson     ExporterType = "file_json"
    ExporterTypeFileOtlpJson ExporterType = "file_otlp_json"
)

type LoggerType string
const (
    LoggerTypeSlog   LoggerType = "slog"
    LoggerTypeZap    LoggerType = "zap"
    LoggerTypeLogrus LoggerType = "logrus" // no-op
    LoggerTypeLogr   LoggerType = "logr"   // no-op
)
```

## `otel/filelog`

```go
type LogFormat string
const (
    LogFormatOtlpJson LogFormat = "otlp_json" // default
    LogFormatJson     LogFormat = "json"
)

type Exporter struct{ /* unexported */ }
func New(options ...Option) (*Exporter, error)
func (e *Exporter) Export(ctx context.Context, records []log.Record) error
func (e *Exporter) Shutdown(context.Context) error
func (e *Exporter) ForceFlush(context.Context) error

type Option interface{ /* unexported method */ }
func WithWriter(w io.Writer) Option
func WithFormat(format LogFormat) Option
```

Standalone use — any `io.Writer`, no `Config` needed:

```go
exporter, err := filelog.New(
    filelog.WithWriter(os.Stdout),
    filelog.WithFormat(filelog.LogFormatJson),
)
```

## `otel/kv`

```go
func FromNameValue(k string, v any) attribute.KeyValue
```

## `otel/propagation`

```go
func UnmarshalSpanContextConfig(data []byte, spanCtxCfg *trace.SpanContextConfig) error
func ExtractPropagationsFromRequestHeader(headers http.Header) (trace.SpanContext, baggage.Baggage)
```

## `otel/handler/slogbaggage`

```go
type Option func(*baggageHandler)
func WithBaggageMembers(members ...string) Option
func NewBaggageHandler(handler slog.Handler, opts ...Option) slog.Handler
```

## `otel/handler/slogcallerdepth`

```go
func NewCallerDepthHandler(handler slog.Handler, skip int) *callDepthHandler
```

## `otel/handler/slogcallerstack`

```go
func NewCallerStackHandler(handler slog.Handler, level slog.Leveler) *callerStackHandler
```

`level` behaves like `zap.AddStacktrace`: records at or above it get a `stack`
attribute. `nil` disables stack traces entirely.

Both handlers locate the caller from `slog.Record.PC`, the frame `log/slog`
recorded at the call site, instead of skipping handler frames by type name. The
trace therefore starts at the call site and the reported caller is correct in any
composition — including chains that contain handlers written outside this module,
whose type names cannot be known in advance. `skip` in `NewCallerDepthHandler` is
a fallback used only when the record carries no usable PC.

## `otel/handler/slogjson`

```go
func NewjsonHandler(h slog.Handler, pretty bool) slog.Handler
```

## `otel/processor/severity`

```go
func ParseLogLevel(level string) (otellog.Severity, zapcore.Level, error)
func NewSeverityProcessor(downstream log.Processor, minSeverity otellog.Severity) *severityProcessor
```

`ParseLogLevel` accepts `debug` / `info` / `warn` / `error`, case-insensitive and
trimmed; an empty string means `info` and anything else returns
`unsupported log level: <value>`. It returns the OTel severity and the matching
`zapcore.Level` together, so the slog processor and the zap pipeline share one
parser.

## `otel/zapsugar`

```go
func NewSubScopedZapSugar(name string, logger *zap.SugaredLogger) *ZapSugar
func (s *ZapSugar) Logger() *zap.SugaredLogger
func (s *ZapSugar) WithBaggageMembers(members ...string) *ZapSugar
func (s *ZapSugar) WithOptions(opts ...zap.Option) *ZapSugar
func (s *ZapSugar) WithAttribute(name string, args any) *ZapSugar
func (s *ZapSugar) Debugw/Infow/Warnw/Errorw(ctx context.Context, msg string, args ...any)
func (s *ZapSugar) Debugf/Infof/Warnf/Errorf(ctx context.Context, template string, args ...any)

// package-level equivalents
func Debugw/Infow/Warnw/Errorw(ctx context.Context, msg string, args ...any)
func Debugf/Infof/Warnf/Errorf(ctx context.Context, template string, args ...any)
```

Trace correlation through `zapsugar` requires `Log.Logger` to be `LoggerTypeZap`.

## `http`

```go
func NewHttpClientOtelTransport(base http.RoundTripper, opts ...otelhttp.Option) *otelhttp.Transport
func NewHttpServerOtelHandler(handler http.Handler, operation string, opts ...otelhttp.Option) http.Handler

type Middleware func(http.Handler) http.Handler
type HandlerChain struct{ /* unexported */ }
func NewHandlerChain(handler http.Handler) *HandlerChain
func (c *HandlerChain) Use(middlewares ...Middleware) *HandlerChain
func (c *HandlerChain) Build() http.Handler
func Chain(handler http.Handler, middlewares ...Middleware) http.Handler
func OtelMiddleware(operation string) Middleware
func WithServerDebugLog(next http.Handler) http.Handler

type ClientOption func(*http.Client)
func WithOtelHttpTransport(base http.RoundTripper) ClientOption
func WithClientDebugLog() ClientOption
func NewHttpClient(opts ...ClientOption) *http.Client
```

## `grpc`

```go
type MetadataCarrier metadata.MD
func Inject(ctx context.Context, propagators propagation.TextMapPropagator) context.Context
func Extract(ctx context.Context, propagators propagation.TextMapPropagator) context.Context

func UnaryServerBaggageInterceptor(mdKeys ...string) grpc.UnaryServerInterceptor
func StreamServerBaggageInterceptor(mdKeys ...string) grpc.StreamServerInterceptor
func UnaryClientLoggingInterceptor() grpc.UnaryClientInterceptor
func StreamClientLoggingInterceptor() grpc.StreamClientInterceptor
func UnaryServerLoggingInterceptor() grpc.UnaryServerInterceptor
func StreamServerLoggingInterceptor() grpc.StreamServerInterceptor
func NewServerMessageSizeStatsHandler() stats.Handler
func NewClientMessageSizeStatsHandler() stats.Handler
```

These are baggage/logging/metrics helpers only. They do not create spans; use
`otelgrpc` for span instrumentation.

## `gin`

```go
func WithOtelBaggageFromHeader(headers ...string) gin.HandlerFunc
```

Does not create spans. Pair with `otelgin`.

## `resty` (v3)

```go
func WithOtelPropagationInjection() restyv3.RequestMiddleware
```

`main` only:

```go
func NewSlogLogger(opts ...Option) resty.Logger
func CustomLogFormatter(dl *resty.DebugLog) string
func WithLogBlackList(blackList LogBlackList) Option
func WithoutRequestHeader() Option
```

## `task`

```go
func NewTaskPool[T any](workers int) *taskPool[T]
func (p *taskPool[T]) Submit(fn func(context.Context) T)
func (p *taskPool[T]) Run(ctx context.Context) []T
```
