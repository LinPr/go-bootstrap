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

To add baggage members to every record, wrap the handler. Do this **before**
`NewOtelProviders` runs if you want the default logger to include it, or accept that
`NewOtelProviders` overwrites `slog.Default`:

```go
import bsslogbaggage "github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"

handler := bsslogbaggage.NewBaggageHandler(
    slog.Default().Handler(),
    bsslogbaggage.WithBaggageMembers("user.id", "request.id"),
)
slog.SetDefault(slog.New(handler)) // must run AFTER NewOtelProviders
```

On `@go-1.23` the package is `github.com/LinPr/go-bootstrap/otel/slogbaggage`; the
API is identical, only the import path differs.

`Log.Level` accepts `debug`, `info`, `warn`, `error` (case-insensitive, trimmed).
Anything else fails with `unsupported log level: <value>`.

## zap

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
