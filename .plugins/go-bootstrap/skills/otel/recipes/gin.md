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
    otelgin.Middleware("orders-api"),                     // creates the server span
    bsgin.WithOtelBaggageFromHeader(logBaggageMembers...), // the Phase 2 answer, a literal
)
```

`otelgin` comes from upstream contrib, not from this repository. Keep the service's
version if it has one; otherwise pick it against the service's dependencies with
`bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin github.com/gin-gonic/gin`. Fallback pins (v0.72.0 `@main`,
v0.63.0 `@go-1.23`) are in `references/versions.md`.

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

Baggage is not attached to log records by itself. `InitLogging()` (Phase 3) wraps the
slog handler with the members the user chose; the headers passed to
`WithOtelBaggageFromHeader` must be the same list. See `references/migration.md`
"Request headers in logs".

## Verifying

Send one request with `-H 'x-request-id: abc'` over an inbound `traceparent`, then
check the stdout trace exporter: the gin server span should be present, and a log
record emitted inside the handler should carry `trace_id` plus `x-request-id=abc`.
