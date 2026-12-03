# Recipe: gorm

Use gorm's **own** OpenTelemetry plugin, `gorm.io/plugin/opentelemetry/tracing`,
maintained by the gorm organisation. It installs into the callback chain, so every
query, transaction and migration becomes a span without touching the call sites.

Pick the version against the service's gorm and OTel, then check the API:

```bash
bash scripts/pick_version.sh gorm.io/plugin/opentelemetry/tracing gorm.io/gorm
go doc gorm.io/plugin/opentelemetry/tracing
```

Pass the **package** (`.../tracing`), not the module: the transitive upgrade below only
appears when the package is fetched.

Every release declares `go 1.22` or lower, but that is not the whole story. Measured
on a Go 1.23 service with gorm 1.25.12:

| Plugin | Dialector it imports | Effect on the service |
| --- | --- | --- |
| `v0.1.15`, `v0.1.16` | `gorm.io/driver/clickhouse v0.7.0` | **raises gorm to v1.30.0** |
| `v0.1.13`, `v0.1.14` | `gorm.io/driver/clickhouse v0.6.1` | gorm unchanged; pulls `github.com/ugorji/go v1.1.4` (below) |
| `v0.1.12` and older | no clickhouse | gorm unchanged, but spans use semconv v1.10 (`db.statement`, `db.system`) |

`pick_version.sh` simulates the `go get` and reports the upgrade, so it picks `v0.1.14`
there and `v0.1.16` for a gorm 1.31 service.

## Install the plugin

```go
import (
    "go.opentelemetry.io/otel/attribute"
    "gorm.io/plugin/opentelemetry/tracing"
)

db, err := gorm.Open(dialector, &gorm.Config{ /* existing config */ })
if err != nil {
    return err
}
if err := db.Use(tracing.NewPlugin(
    tracing.WithAttributes(attribute.String("db.namespace", dbName)),
    tracing.WithoutQueryVariables(),
    tracing.WithoutMetrics(),
)); err != nil {
    return fmt.Errorf("install gorm tracing: %w", err)
}
```

- **`db.Use` once, on the `*gorm.DB` the service keeps.** A second `gorm.Open` is a
  separate, uninstrumented handle; a second `db.Use` registers the callbacks twice.
- **`WithAttributes(db.namespace)`** — there is no database-name option; the stable
  conventions carry the name as `db.namespace`. Without it the attribute is the
  dialector name (`sqlite`, `mysql`).
- **`WithoutQueryVariables()`** keeps bound parameters out of `db.query.text`. They are
  user data; keep it unless a reviewer approved capturing them.
- **`WithoutMetrics()`** is the default here. Without it the plugin registers
  `go.sql.connections_*` pool gauges on the global meter — names the conventions do
  not define (`db.client.connection.*`), and metrics a service that declined metrics
  never agreed to. Drop the option only if the user wants those gauges, and record
  them as custom metrics in the report.
- The plugin picks up the global tracer provider `NewOtelProviders` installed; no
  `WithTracerProvider` is needed.

## What it adds to `go.mod`

`tracing` imports the mysql, postgres **and clickhouse** dialectors to read
`server.address`, so they are compiled into the binary whichever database the service
uses. Measured on `example/`: 18 new indirect requirements (`clickhouse-go/v2`,
`pgx/v5`, `go-sql-driver/mysql`, the three `gorm.io/driver/*`, ...), and no existing
requirement moved. Put that in the plan's risks; on most services it is a binary-size
cost, not a conflict. `pick_version.sh` rejects a release that would move the go
directive, any direct requirement or the OTel API.

**`ambiguous import: github.com/ugorji/go/codec` with gin.** `v0.1.13`/`v0.1.14` reach
`github.com/ugorji/go v1.1.4`, which still contains the `codec` package that gin
imports from the separate `github.com/ugorji/go/codec` module. A gin service then fails
`go mod tidy` and `go build`. Measured fix, which leaves gorm and codec where they are:

```bash
go get github.com/ugorji/go@v1.2.14   # v1.2.x no longer contains codec/
go mod tidy
```

## Pass the context

The plugin starts each span from `tx.Statement.Context`. The rules in
`references/context.md` "gorm" decide whether the span joins the request: every call
is `r.db.WithContext(ctx)...`, never a handle with a context stored in it.

## What the spans look like

Measured with v0.1.16 on `example/`:

| Field | Value |
| --- | --- |
| span name | `<operation> <table>` — `select orders`, `insert orders` — set when the statement finishes; `gorm.Raw` / `gorm.Row` for raw SQL and migrations |
| kind | client |
| scope | `gorm.io/plugin/opentelemetry` |
| attributes | `db.system.name`, `db.namespace`, `db.operation.name`, `db.query.text`, `db.rows_affected`; `server.address` for mysql/postgres/clickhouse |

Do not search for `gorm.Query` when verifying: that name only survives when the plugin
cannot summarise the statement.

## Verify

With the stdout exporter, one request that reads the database should produce a
`select <table>` span whose parent is the service span of that request. Spans from
startup migration and seeding are roots — expected, there is no request yet. If the
request's query span is a root too, the call site dropped the ctx.
`example/e2e` asserts exactly this (`TestSQLRepository`), and fails when
`WithContext(ctx)` is removed.

If gorm's own logger floods the output, silence it with
`gorm.Config{Logger: logger.Discard}`.
