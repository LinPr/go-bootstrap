# Recipe: logging bridges

`Log.Logger` selects the bridge. Only two are implemented.

## slog (recommended)

```go
cfg := bsotel.DefaultConfig()
cfg.Log.Logger = bsotel.LoggerTypeSlog
cfg.Log.Level = "info"
```

`NewOtelProviders` then:

- creates a `log.LoggerProvider` with a batch processor over the configured exporter
- instantiates the `otelslog` handler with `WithSource(true)`, so records carry
  `code.filepath`, `code.lineno`, `code.function`
- wraps it in a severity processor that drops records below `Level`
- calls `slog.SetDefault` with the resulting logger

Everything that calls `slog.Info` / `slog.Error`, or `slog.Default()` subsequently,
goes to OTel. **Do not call `slog.SetDefault` afterwards** in unrelated init code;
you would replace the bridge and silently stop exporting.

`Pretty: true` (the default) adds a middleware that JSON-encodes composite values —
structs, maps, slices — inside `slog.Attr` before the bridge flattens them with
`%+v`. Without it those values arrive as Go-formatted strings. `error` values always
pass through unchanged. Structs lose unexported fields when encoded.

### Request headers on every record

`slogbaggage` copies selected **baggage members** onto log records, so a log line
carries the request id the request arrived with. The keys are a product decision, not
a default: ask the user which headers their gateway sets (a request id, a tenant id, a
correlation id) in Phase 2, and put the answer in the service's config rather than a
literal here.

```go
// Import path by branch (see references/capability-matrix.md):
//   @main      github.com/LinPr/go-bootstrap/otel/handler/slogbaggage
//   @go-1.23   github.com/LinPr/go-bootstrap/otel/slogbaggage
import bsslogbaggage "github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"

if members := cfg.Observability.Log.BaggageMembers; len(members) > 0 {
    handler := bsslogbaggage.NewBaggageHandler(
        slog.Default().Handler(),
        bsslogbaggage.WithBaggageMembers(members...),
    )
    slog.SetDefault(slog.New(handler)) // must run AFTER NewOtelProviders
}
```

Two prerequisites that are easy to miss:

- the keys have to be in **baggage** already. `gin` gets that from
  `WithOtelBaggageFromHeader`, gRPC from `UnaryServerBaggageInterceptor`; `net/http`
  has no such middleware, so promote the header with
  `baggage.NewMember` + `baggage.ContextWithBaggage` in the handler.
- with an empty list, skip the wrapper entirely instead of wrapping with no members.

On `@go-1.23` the package is `github.com/LinPr/go-bootstrap/otel/slogbaggage`; the
API is identical, only the import path differs.

`Log.Level` accepts `debug`, `info`, `warn`, `error` (case-insensitive, trimmed).
Anything else fails with `unsupported log level: <value>`.

## zap (only when the service is already on it)

`slog` is the bridge to recommend. Use `zap` only when the service already logs with
it everywhere and converting the call sites is out of scope; state that in the plan.

```go
cfg.Log.Logger = bsotel.LoggerTypeZap
cfg.Log.Level = "info"
```

This builds an `otelzap` core, applies `zap.IncreaseLevel`, `zap.AddCaller()` and
`zap.AddStacktrace(zapcore.ErrorLevel)`, and calls `zap.ReplaceGlobals`.

Use `zapsugar` when you want trace correlation from a `context.Context`:

```go
zapsugar.Infow(ctx, "user logged in", "user_id", 123)

logger := zapsugar.NewSubScopedZapSugar("auth", nil) // nil = global zap logger
logger = logger.WithAttribute("request_id", reqID)
logger.WithBaggageMembers("user.id").Infow(ctx, "handling request")
```

Trace correlation through `zapsugar` only works when `Log.Logger` is `LoggerTypeZap`:
it passes the span context from `ctx` into the `otelzap` core.

Note that `WithAttribute`, `WithBaggageMembers` and `WithOptions` **mutate the
receiver**. Clone the `ZapSugar` per request rather than sharing one across goroutines.

## logrus and logr: refuse

`LoggerTypeLogrus` and `LoggerTypeLogr` are accepted and install nothing. There is no
error and no warning; logs simply keep going where they already went. If the service
uses one of them:

1. Say plainly that this bridge is a no-op.
2. Offer to either (a) add the corresponding contrib bridge yourself, or (b) move
   the call sites to `slog`/`zap`.
3. Do not quietly select `slog` and claim the logrus call sites are covered.

## Verifying the bridge

With a stdout exporter, start the service and trigger one log line:

```bash
go run ./cmd/api 2>&1 | head -40
```

Expect a JSON record with `SeverityText`, `Body`, and a `trace_id` that is non-zero
when the call happened inside a span (most bridges pick up span context from `ctx`;
use the `Context` variants: `slog.InfoContext`, `zapsugar.Infow(ctx, ...)`).

If `trace_id` is all zeros, the call site is not passing a context that carries the
span. Fix the call site, not the exporter.

**The stdout log record is an OTLP JSON envelope, not a flat object.** The record's
top level has `Timestamp`, `Severity`, `Body.{Type,Value}`, `Attributes[]` and
`TraceID`; business attributes (including baggage members) are entries in
`Attributes`, not top-level keys. When asserting automatically, parse the JSON and read
`TraceID` and the `Attributes` list — do not grep for `"trace_id":"…"`, which never
matches this shape. `scripts/verify_trace.py` already parses it correctly.
