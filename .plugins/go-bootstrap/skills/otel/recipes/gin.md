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
    bsgin.WithOtelBaggageFromHeader(logBaggageMembers...), // the Phase 2 answer, a literal
    otelgin.Middleware("orders-api"),                      // creates the server span
)
```

`otelgin` comes from upstream contrib, not from this repository. Keep the service's
version if it has one; otherwise pick it against the service's dependencies with
`bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin github.com/gin-gonic/gin`. Fallback pins (v0.72.0 `@main`,
v0.63.0 `@go-1.23`) are in `references/versions.md`.

**Order matters, and the baggage helper goes first.** `WithOtelBaggageFromHeader`
calls the global propagator's `Extract`, which is
`trace.ContextWithRemoteSpanContext` — it *replaces* whatever span is in the
context. Registered after `otelgin`, it overwrites the SERVER span with the
inbound remote one, and every span the handler creates afterwards becomes a
**sibling** of the SERVER span instead of its child. The trace still exports, the
spans still share a trace id, and no build or test fails; the tree is just wrong.
`WithOtelBaggageFromHeader` also `Inject`s, so downstream headers carry the
current trace and the full baggage set. See `references/context.md` "One Extract
per process" for the mechanism and for what to do when the order is already set.

The order above is the **gin** answer, and gin only. `otelgin` always takes the
global tracer provider, so a helper that extracted first merely forks the trace.
`otelhttp` does not: it prefers a tracer carried in the request context, so a
baggage helper registered *before* it hands `otelhttp` a `nonRecordingSpan` whose
`TracerProvider()` is the noop one, and the SERVER span is never created at all.
Copying this snippet into a `net/http` service therefore deletes the server span
instead of forking it. On `net/http`, extract baggage only
(`propagation.Baggage{}.Extract`) and leave the order alone — see
`references/context.md`, "On net/http the SERVER span can vanish instead of
forking".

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
