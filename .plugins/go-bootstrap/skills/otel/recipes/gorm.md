# Recipe: gorm

gorm has no official OpenTelemetry plugin. Use
`github.com/uptrace/opentelemetry-go-extra/otelgorm`, which installs into the
callback chain: every query, transaction and migration becomes a span without
touching the call sites.

Check the installed API before generating code:

```bash
go doc github.com/uptrace/opentelemetry-go-extra/otelgorm
```

## Install the plugin

```go
import (
    "github.com/uptrace/opentelemetry-go-extra/otelgorm"
)

db, err := gorm.Open(dialector, &gorm.Config{ /* existing config */ })
if err != nil {
    return err
}
if err := db.Use(otelgorm.NewPlugin(
    otelgorm.WithDBName(serviceName),
    otelgorm.WithoutQueryVariables(), // see "Query values" below
)); err != nil {
    return fmt.Errorf("install otelgorm: %w", err)
}
```

`db.Use` must happen once, on the `*gorm.DB` the service keeps. A second
`gorm.Open` elsewhere is a separate handle and stays uninstrumented.

The plugin takes the database system from the dialector, so a normal
`postgres.Open(dsn)` / `mysql.Open(dsn)` needs no extra option. `WithDBName`
matters: without it the span has a `db.name` of `""`, which is worse than
useless in a query.

## Pass the context

This is the part that decides whether the trace is usable. gorm builds its spans
from the context on the `*gorm.DB`:
`db.WithContext(ctx)` is the only way to parent them onto the caller's span.

```go
func (r *orderRepo) Find(ctx context.Context, id uint) (*order, error) {
    var o order
    // db is the shared instrumented handle; never store a *gorm.DB that already
    // has a context on it, or every caller inherits the first caller's context.
    if err := r.db.WithContext(ctx).First(&o, id).Error; err != nil {
        return nil, err
    }
    return &o, nil
}
```

Rules:

- Every repository method takes `ctx context.Context` as its first parameter.
- Every call starts from the zero-context handle and attaches `WithContext(ctx)`.
- Never call `db.Session(&gorm.Session{Context: ctx})` at construction time; that
  freezes one context into the handle.
- A transaction inherits the context from the `tx` it is given, so
  `db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { ... })` keeps the
  statements parented under the transaction span.

Using `db.First(...)` with no `WithContext` produces a span with no parent — a
new trace per query. That is the single most common mistake with this plugin.

## Query values

`WithoutQueryVariables()` keeps the bound parameters out of the `db.statement`
attribute. Keep it unless a reviewer has approved capturing user data; the
values end up in your trace backend, with its retention policy.

## Metrics

`otelgorm` records `db.client.connections.*` style metrics through `otelsql`,
which is a dependency, and it honours the global meter provider that
`NewOtelProviders` installed. `WithoutMetrics()` turns that off for a service
that only agreed to traces.

## Verification

With the stdout trace exporter, one repository call should print one of the
fixed span names `gorm.Query`, `gorm.Create`, `gorm.Update`, `gorm.Delete`,
`gorm.Row` or `gorm.Raw` — the plugin names spans by callback, not by table — with
the caller's `trace_id`, span kind `client`, and a non-empty `db.name`. If gorm's
own logger floods the output, silence it:

```go
gormlogger.Default.LogMode(gormlogger.Silent)
```
