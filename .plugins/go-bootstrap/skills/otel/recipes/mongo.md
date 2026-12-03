# Recipe: mongodb (official driver)

`go.mongodb.org/mongo-driver` has no built-in telemetry hook, but it accepts an
event command monitor, and the contrib package supplies one:

`go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo`

```bash
go doc go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo
```

## Install the monitor

The monitor is a `ClientOptions` knob, so it must be set before `mongo.Connect`:

```go
import (
    "go.mongodb.org/mongo-driver/mongo"
    "go.mongodb.org/mongo-driver/mongo/options"
    "go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo"
)

opts := options.Client().
    ApplyURI(uri).
    SetMonitor(otelmongo.NewMonitor())

client, err := mongo.Connect(ctx, opts)
```

`SetMonitor` replaces the command monitor, so a service that already has one has
to chain them rather than call `SetMonitor` twice. Say so in the plan instead of
silently dropping the existing monitor.

Note the driver version boundary: `otelmongo` is built against mongo-driver
v1.x. Driver v2 changed the event API, so v1 instrumentation packages do not
compile against it. Check `dep_mongo` from the detection output: a v2 module path
means stop and ask the user.

Pick the `otelmongo` version against the service's driver and OTel:
`bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo go.mongodb.org/mongo-driver`.

## The context rule

Mongo spans come from the context on each operation, so the rules are the same
as for redis and gorm: `ctx` first parameter, passed to every call.

```go
func (s *store) Save(ctx context.Context, o *order) error {
    _, err := s.coll.InsertOne(ctx, o)
    return err
}
```

`client.Connect(ctx, ...)` uses the context only for the initial handshake; the
context that matters for spans is the one passed to `InsertOne`, `FindOne`,
`UpdateOne`, cursors and `mongo.Session` callbacks.

A cursor must be drained with its own context kept alive:

```go
cur, err := coll.Find(ctx, filter)
if err != nil { return err }
defer cur.Close(context.WithoutCancel(ctx))
```

`defer cur.Close(ctx)` after a cancelled request leaks the cursor without
closing it; `context.WithoutCancel` keeps the close working while preserving
values.

## Semantics

`otelmongo` emits the stable database semantic conventions by default. Setting
`OTEL_SEMCONV_STABILITY_OPT_IN=database/dup` additionally emits the older
v1.21.0 names — only do that when existing dashboards require the old keys, and
record the choice in the hand-off.

`NewMonitor()` takes no required options; the tracer provider comes from the
global provider installed by `NewOtelProviders`.

## Shutdown

The driver's own internal goroutines outlive request contexts but not process
shutdown. Disconnect with a context that is not already cancelled:

```go
defer func() {
    ctx, cancel := context.WithTimeout(context.WithoutCancel(runCtx), 5*time.Second)
    defer cancel()
    _ = client.Disconnect(ctx)
}()
```

Using the cancelled run context here makes the disconnect fail silently and the
process lingers.

## Verification

One `InsertOne` should produce a span named `<collection>.<command>`
(`orders.insert`), with kind `client`, parented by the caller's span and carrying
`db.system=mongodb`, a non-empty `db.namespace`, and `server.address`. A span with
no parent means the call site used a background context.
