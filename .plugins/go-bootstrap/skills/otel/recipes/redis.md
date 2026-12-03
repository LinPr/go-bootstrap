# Recipe: redis (go-redis v9)

`github.com/redis/go-redis/v9` ships its own OpenTelemetry support in
`github.com/redis/go-redis/extra/redisotel/v9`. There is no wrapper type and no
call-site change: two functions attach hooks to a client you already built.

**Use the service's `go-redis` version for `redisotel`** — they are released together:
`bash scripts/pick_version.sh github.com/redis/go-redis/extra/redisotel/v9 github.com/redis/go-redis/v9`.

```bash
go doc github.com/redis/go-redis/extra/redisotel/v9
```

## Attach the hooks

```go
import (
    "github.com/redis/go-redis/extra/redisotel/v9"
    "github.com/redis/go-redis/v9"
)

client := redis.NewClient(&redis.Options{ /* existing options */ })

if err := redisotel.InstrumentTracing(client,
    redisotel.WithDBStatement(false), // keeps command arguments out of spans
); err != nil {
    return fmt.Errorf("instrument redis tracing: %w", err)
}
if err := redisotel.InstrumentMetrics(client); err != nil {
    return fmt.Errorf("instrument redis metrics: %w", err)
}
```

Both take `redis.UniversalClient`, so `NewClient`, `NewClusterClient` and
`NewFailoverClient` all work.

Tracing and metrics are independent. A service that only wants traces calls only
`InstrumentTracing`; there is no error and no partial install if you skip the
other.

## The context rule

The hook reads the context passed to the command. `client.Get(ctx, key)` with
the caller's `ctx` parents the span; `context.Background()` starts a new trace.

```go
func (c *cache) Bump(ctx context.Context, key string) (int64, error) {
    return c.rdb.Incr(ctx, key).Result()
}
```

Two things are specific to redis and worth stating in the plan:

- **Do not store a context on the client.** The client is long-lived; the context
  travels per call.
- **Pipelines and transactions keep the parent.** `client.Pipeline()` and
  `client.TxPipelined(ctx, fn)` take the context on `Exec`, and the individual
  commands nest under it.

## Attributes

- `WithDBStatement(false)` (the safest default) records only the command name.
  Setting it to `true` records arguments too — a privacy decision, not a
  debugging convenience.
- `WithDBSystem("redis")` and `WithPoolName(name)` are optional; the defaults
  are correct for a single Redis. Set `WithPoolName` when a service talks to
  several Redis instances so the spans stay distinguishable.
- `WithCallerEnabled(true)` adds the Go caller, useful in a monolith.

`InstrumentMetrics` emits `db.client.connections.*`-style metrics through the
global meter provider. `WithSemConvCompliantMetrics(true)` is available for
services that already migrated their dashboards to the stable names.

## Verification

One command should produce a span whose parent is the caller's span and whose name
is the lowercased command (`get`, `incr`, `ping`) — the hook passes
`cmd.FullName()`, not the Go method name. If the span has no parent, the call site
passed a context that did not come from the request.

Note: this recipe covers go-redis v9 only. `redigo` and `rueidis` need different
packages — stop and ask the user before swapping in an alternative.
