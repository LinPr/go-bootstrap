# Recipe: gin

The `gin` module does **one** thing: it turns selected request headers into baggage
and re-injects the propagator into the request context. It does not create spans.
Pair it with `otelgin` for tracing.

## Wiring

```go
import (
    bsgin "github.com/LinPr/go-bootstrap/gin"
    "go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

router := gin.New()
router.Use(
    otelgin.Middleware("orders-api"),           // creates the server span
    bsgin.WithOtelBaggageFromHeader("x-request-id", "x-tenant-id"), // baggage
)
```

`otelgin` comes from upstream contrib, not from this repository. Pin it to the
version matching the service's ref — v0.72.0 for `@main`, v0.63.0 for `@go-1.23`.
See `references/versions.md`.

Order matters: `otelgin` first, so the span exists before baggage is built on the
enriched context. `WithOtelBaggageFromHeader` also calls `Inject`, so downstream
headers carry the current trace and the full baggage set.

## What it does with each header

For every header name passed:

1. Extract the inbound propagator (`traceparent`, `baggage`) into the context.
2. Append a baggage member whose key is the header name and whose value is the header
   value — long header names, hyphens included.
3. Rebuild baggage; on a member error, log and continue.
4. `Inject` back into `c.Request.Header`.
5. Replace `c.Request` with the enriched context and call `c.Next()`.

On a baggage construction error it logs `failed to create baggage` and continues
without the new members. It never aborts the request.

## Reading a member downstream

```go
b := baggage.FromContext(c.Request.Context())
tenant := b.Member("x-tenant-id").Value()
```

Handlers behind the middleware see the enriched context through `c.Request.Context()`.
Anything that snapshots `c.Request` before middleware ran will not.

## Emitting baggage into logs

Baggage is not automatically attached to log records. Wrap the slog handler:

```go
import bsslogbaggage "github.com/LinPr/go-bootstrap/otel/handler/slogbaggage"

handler := bsslogbaggage.NewBaggageHandler(
    slog.Default().Handler(),
    bsslogbaggage.WithBaggageMembers("x-request-id", "x-tenant-id"),
)
slog.SetDefault(slog.New(handler))
```

Run that after `NewOtelProviders`, or the bridge's logger is replaced.

On `@go-1.23` the package lives at `github.com/LinPr/go-bootstrap/otel/slogbaggage`
instead; the API is the same.

## Verifying

Send one request with `-H 'x-request-id: abc'` over an inbound `traceparent`, then
check the stdout trace exporter: the gin server span should be present, and a log
record emitted inside the handler should carry `trace_id` plus `x-request-id=abc`.
