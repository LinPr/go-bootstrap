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
