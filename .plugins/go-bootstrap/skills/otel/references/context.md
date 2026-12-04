# Context propagation

OpenTelemetry has no ambient state: a span is only parented if the *caller's*
`context.Context` reaches the instrumentation. That makes the ctx convention part of
the integration, not a style preference. State it in the plan and apply it
everywhere.

### The rule

- **Every function that performs I/O, or calls something that does, takes
  `ctx context.Context` as its first parameter.** Handlers, service methods,
  repository methods, clients. The name is always `ctx`, first, never last.
- **Pass the received ctx down unchanged.** Do not create a new one. Derived contexts
  are for adding a deadline or cancellation on top of the caller's:

  ```go
  // good: keeps trace values, adds a timeout for this hop
  ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
  defer cancel()
  resp, err := c.rdb.Get(ctx, key).Result()
  ```
- **Never call `context.Background()` or `context.TODO()` below `main`** (or the
  service's `Run` function). Those two calls are exactly how a trace breaks: the span
  still gets created, but under a fresh trace id, so the request looks untraced.
  The one legitimate exception is a shutdown path that must outlive the request, and
  it must be written as `context.WithoutCancel(ctx)` plus a timeout.
- **Never store a context in a struct field.** A client, repository or handler holds
  configuration and dependencies, not a request. Store the *client* and take `ctx`
  per call; a `*gorm.DB` that already carries a context is the same bug in disguise.
- **`main` owns exactly two contexts**: the startup/handshake context and the
  long-running run context that is cancelled by `SIGTERM`. Everything else is derived
  from the request.

### What it looks like per layer

| Layer | Where ctx comes from | Where it goes |
| --- | --- | --- |
| `net/http` handler | `r.Context()` | every call, and `bshttp` middleware already put the span in it |
| gin handler | `c.Request.Context()` | same; do not use `c` as a carrier |
| gRPC handler | the `ctx` argument | same |
| service method | first parameter | repository/client methods |
| gorm | `db.WithContext(ctx)` per call | never at handle construction |
| redis / mongo | first argument of each command | — |
| Kafka producer | `ProduceSync(ctx, ...)` | becomes the message headers |
| Kafka consumer | `PollFetches(ctx)` for the loop | `record.Context` for per-record work |
| goroutine started from a request | the request ctx, or `context.WithoutCancel` if it must outlive it | copy it into the goroutine, never read it from a closure over a mutable field |

Two corollaries worth writing into the plan:

- A detached goroutine that uses `context.Background()` loses the trace. If the work
  should still be attributable, use `context.WithoutCancel(ctx)` so the values
  (including the span context) survive and only cancellation is dropped.
- A `context.WithValue` chain must not carry a `*gorm.DB`, a client or a logger. The
  context carries span and baggage, nothing else.

### gorm

gorm's `tracing` plugin (and any callback-based instrumentation) starts each span
from the statement's context, so these rules decide whether the spans are parented:

- every repository method takes `ctx` first and starts from the shared, context-free
  handle: `r.db.WithContext(ctx).First(&o, id)`;
- never `db.Session(&gorm.Session{Context: ctx})` at construction time — it freezes
  one request's context into the handle and every later caller inherits it;
- `db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { ... })` — statements use
  `tx`, which carries the context.

`db.First(...)` without `WithContext` yields a new trace per query.

### The grep (Phase 5 gate)

```bash
grep -rn --include='*.go' --exclude='*_test.go' -E 'context\.(Background|TODO)\(\)' . \
  | grep -v '/main.go:'
```

Every remaining hit must be a shutdown path written as
`context.WithoutCancel(ctx)` plus a timeout, or code with no request at all
(startup, a background worker's root). List the ones you kept in the hand-off.

## One Extract per process

A trace can be broken while every gate stays green: the spans export, they share a
trace id, `verify_trace.py` reports a healthy `spans=5`, and the tree in the
collector is still wrong. This is that failure.

### Why

The W3C propagator's `Extract` does not *annotate* a context with remote context —
it **replaces the current span**:

```go
// go.opentelemetry.io/otel/propagation/trace_context.go
func (tc TraceContext) Extract(ctx context.Context, carrier TextMapCarrier) context.Context {
    sc := tc.extract(carrier)
    if !sc.IsValid() {
        return ctx
    }
    return trace.ContextWithRemoteSpanContext(ctx, sc) // replaces, does not add
}
```

So the ordering rule is not "extract early" but **"extract exactly once, in the
middleware that creates the SERVER span"** — `otelgin.Middleware`,
`otelhttp.NewHandler`, `otelgrpc.NewServerHandler`. Those already extract; every
later `Extract` in the same process is a second parse that overwrites the span they
created.

| When the ctx reaches `tracer.Start` | Action span's parent | Trace tree |
| --- | --- | --- |
| before any second `Extract` | the SERVER span | chain ✅ |
| after a second `Extract` | the upstream remote span | siblings ❌ |

### The two shapes it takes

1. **A baggage/header helper registered after the span middleware.** The helper
   looks like it only reads headers, but its `Extract` writes the remote span
   context back and the middleware after it sees the wrong current span. In this
   repository that was `bsgin.WithOtelBaggageFromHeader` (`c.Request =
   c.Request.WithContext(ctx)`) and `bshttp.WithBaggage` (`next.ServeHTTP(w,
   r.WithContext(ctx))`). Both now extract baggage only, which is what makes them
   correct in either position; see "The fixes" below.
2. **A defensive `Extract` in the business layer** — in a dispatcher, an action
   runner, a middleware someone added "so the trace propagates". It runs after the
   span exists, so it forks every span below it. Delete it; the context it was
   given already carries the span.

`gRPC` has a third shape with no ordering fix: `StatsHandler.TagRPC` runs before
the interceptor chain, so `otelgrpc` always creates the SERVER span before any
`UnaryServerInterceptor` can run. A baggage interceptor that extracts with the
global composite propagator therefore *always* forks, whatever the interceptor
order. Reorder nothing; change the extract (see below).

### On net/http the SERVER span can vanish instead of forking

The fork is the mild version. On `net/http` the same second `Extract` can delete
the SERVER span outright, and nothing reports it. `otelhttp` prefers a tracer
carried *in the request context* over the global provider:

```go
// otelhttp@v0.72.0/handler.go:112-120 — note r.Context(), not the extracted ctx
tracer := h.tracer
if tracer == nil {
    if span := trace.SpanFromContext(r.Context()); span.SpanContext().IsValid() {
        tracer = newTracer(span.TracerProvider())
    } else {
        tracer = newTracer(otel.GetTracerProvider())
    }
}
```

A helper registered *before* `otelhttp` that extracts with the global propagator
puts a `nonRecordingSpan` on `r.Context()` — `ContextWithRemoteSpanContext` wraps
the remote `SpanContext` in `nonRecordingSpan`, which embeds `noopSpan`, so
`TracerProvider()` returns the **noop** provider. `otelhttp` then builds its tracer
from that and every span it starts is dropped. Observed on this repository's own
example: 17 spans exported, `SpanKind=2` only for gRPC, `GET /orders/{id}` never
appears, and the HTTP metrics are present because `MeterProvider` comes from
`otel.GetMeterProvider()` unconditionally. The client's `HTTP GET` span was
exported and had no server counterpart, which is the easiest way to spot it.

`otelgin` and `otelgrpc` do not do this — they always take the global provider — so
the disappearance is specific to `otelhttp`. Do not generalize the symptom; check
which instrumentation package you are wiring.

Consequence for the order-of-registration advice above: on `net/http`, putting the
baggage helper first is what *causes* the missing SERVER span, so reordering is not
the fix there — extract baggage only, and the order stops mattering on all three
transports.

### The fixes

Use the first one. It is the only one that works on every transport, and the only
one whose correctness does not depend on registration order. All were verified
against `otelgin`, `otelhttp` and `otelgrpc`.

**Extract baggage only.** A helper whose job is baggage has no reason to parse
`traceparent`, and `propagation.Baggage{}` touches no span context:

```go
// instead of otel.GetTextMapPropagator().Extract(...)
ctx := propagation.Baggage{}.Extract(ctx, propagation.HeaderCarrier(r.Header))
```

This makes the helper order-independent — verified: with it, wiring
`WithOtelBaggageFromHeader` before *or* after `otelgin` produces the same correct
tree, and it is what brings `otelhttp`'s SERVER span back. All three helpers in this
repository do it now: `bsgin.WithOtelBaggageFromHeader`, `bshttp.WithBaggage`, and
`bsgrpc.UnaryServerBaggageInterceptor` / `StreamServerBaggageInterceptor`. Use it for
gRPC, where ordering is not available, and for net/http, where the wrong order
deletes the span.

**Save and restore** when the `Extract` is genuinely needed — the helper must see
the remote span context, or the code is not yours to change:

```go
cur := trace.SpanFromContext(ctx)
ctx = otel.GetTextMapPropagator().Extract(ctx, carrier)
ctx = trace.ContextWithSpan(ctx, cur)   // put the SERVER span back
```

Verified on the gRPC path: the handler's span hangs off the SERVER span again.

**Reorder** only to put the baggage helper *after* the span middleware, and only
as a stop-gap. It fixes the sibling fork on gin and gRPC-style reordering cases,
but on net/http a helper moved to the outside is exactly what deletes the SERVER
span, so reordering the `WithBaggage`/`OtelMiddleware` pair is not a fix — it
swaps one silent defect for another. Change the extract instead.

### The grep (Phase 5 gate)

```bash
grep -rn --include='*.go' --exclude='*_test.go' \
  -E '(GetTextMapPropagator|Propagators)\(?\)?\.Extract|\.Extract\(' . \
  | grep -viE '(_test\.go|/main\.go)'
```

Every hit is a candidate and must be justified in one line:

| Where it is | Verdict |
| --- | --- |
| inside the span-creating middleware's own package | expected, it is the one parse |
| a baggage/header helper | change it to `propagation.Baggage{}.Extract`, or register it before the span middleware |
| a business-layer function that received `ctx` from a handler | **delete it** — the ctx already carries the span |

More than one `Extract` on the inbound path of a request is the defect, not the
count of files.

The span count is not a substitute for this grep. A **missing** SERVER span and a
**forked** one both leave `verify_trace.py`'s `spans=N` looking reasonable, so run
the grep and read the tree; do not infer the shape from the total.

### Reading the tree

A forked trace is visible without a collector: for the request, the span the
handler created must have the SERVER span as its parent, not the remote span the
caller sent. The rule from the incident is worth repeating verbatim — **只看 child
的 parent 是否等于本进程期望的那个 span**. "CLIENT with a SERVER underneath" is
correct cross-process parenting, not a fork; two spans sharing an *upstream* parent
is the fork.

This rule is what `verify_trace.py --require-parented` automates, and it is the
whole of what it automates. It answers "did a second extract re-parent something",
which needs no knowledge of the service and therefore works everywhere. It does
not answer "is every span that should exist here" — a deleted SERVER span leaves
the remaining spans correctly parented, so the check passes. That second question
needs the service's own test: one SERVER span per instrumented transport, asserted
per instrumentation scope, plus the same no-orphan rule. `example/e2e` in
`go-bootstrap` is the reference implementation.

Two more shapes worth naming, because both look healthy in a span count:

- **A CLIENT span with no SERVER span.** The peer exported nothing, or — on
  net/http — this process dropped its own SERVER span as described above. Look for
  the SERVER span by `SpanKind` first; do not assume the peer is at fault.
- **A SERVER span whose parent is itself remote, with no CLIENT above it in the
  capture.** That is normal when the caller is a process the capture does not
  include. It is only suspicious when the same capture also contains the caller's
  CLIENT span.

