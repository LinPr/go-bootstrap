# Examples

Runnable end states for the two skills in `.plugins/go-bootstrap`. This module
targets the `main` branch's toolchain: go 1.26.10 modules under `go.work` 1.27.1,
and `otelgrpc` v0.72.0. On `go-1.23`, use v0.63.0 for the contrib
instrumentation; see the version table in the skill's `references/versions.md`.

```bash
cd example
go run ./otel        # OpenTelemetry initialization + net/http + gRPC
go run ./taskpool    # bounded parallel fan-out, ordered results, cancellation
```

Alternatively, from the repository root:

```bash
go run github.com/LinPr/go-bootstrap/example/otel
go run github.com/LinPr/go-bootstrap/example/taskpool
```

## `otel` — what the `/go-bootstrap:otel` skill produces

| File | Role |
| --- | --- |
| `otel/config.yaml` | the service configuration; `observability` is a top-level section |
| `otel/config.go` | Phase 3: the service's own config struct, its validation, and the mapping onto `bsotel.Config` |
| `otel/main.go` | loads the file, calls `bsotel.NewOtelProviders` once, starts both servers, makes one end-to-end request |
| `otel/http.go` | Phase 5: `NewHttpServerOtelHandler` + a client with the OTel transport |
| `otel/grpc.go` | Phase 5: `otelgrpc` spans plus `bsgrpc` baggage, logging and payload metrics |
| `otel/metrics.go` | application instruments created after the meter provider is installed |
| `otel/store.go` | Phase 5b: `otelgorm` on a gorm handle, sqlite in memory |
| `otel/redis.go` | Phase 5b: `redisotel` hooks on a go-redis v9 client, miniredis in process |
| `otel/kafka.go` | Phase 5b: `kotel` hooks on a franz-go client, kfake in process |
| `otel/mongo.go` | Phase 5b: `otelmongo` command monitor; skipped unless `MONGO_URI` is set |

There is no `internal/observability` wrapper and no `Init` layer. The service reads
its own configuration, maps it onto `bsotel.Config`, and hands it to
`NewOtelProviders` directly — the same shape a business service should use.

The flow is one trace across both protocols:

```
main (demo-root span)
  └─ HTTP client span ──► net/http server span
                            └─ HTTP handler
                                 └─ gRPC client span ──► gRPC server span
                                                            └─ health.Check
```

Phase 5b then adds one trace per data store, each on the client the service
already owns: gorm (`gorm.*`), redis (`get`, `incr`, `ping`), Kafka
(`<topic> publish`, `<topic> receive`) and, when `MONGO_URI` is set, mongo
(`orders.insert`). gorm, redis and Kafka run against in-process fakes, so
`go run ./otel` needs no Docker; mongo is the one store that needs a server.

The HTTP handler forwards `x-request-id` and `x-tenant-id` as gRPC metadata;
`UnaryServerBaggageInterceptor` promotes them to baggage, and the wrapped slog
handler puts them on every record emitted on the gRPC side. Records, spans and
metrics all go to stdout.

Things the skill tells you not to do, and this example does not:

- it starts from `DefaultConfig()`, never from `Config{}`
- it pins `otelgrpc` to `v0.72.0` (the `go-1.23` branch uses `v0.63.0`)
- it uses full URLs for HTTP exporters and `host:port` for gRPC ones
- it shuts down with a timeout

To send to a collector instead of stdout, edit `otel/config.yaml`: set each
`exporter` to `http` or `grpc` and give the matching `remote_addr`. Both OTLP
exporters are insecure; terminate TLS in the Collector.
`BS_OTEL_ENDPOINT` switches all three signals to gRPC at once, which is how the
skill's `scripts/weaver_check.sh` runs its conformance check:

```bash
PATH="$HOME/.local/bin:$PATH" \
  bash .plugins/go-bootstrap/skills/otel/scripts/weaver_check.sh \
  -c 'env -u GOROOT -u GOTOOLCHAIN /usr/local/go/bin/go run ./otel' -o /tmp/otel-report
```

Exit code `2` means weaver found violations and the report exists — that is the
normal first result, not a failure.

The metrics provider always registers a Prometheus reader in addition to the
configured exporter. This example does not expose `/metrics`; a real service
should serve it with `promhttp.Handler()` or knowingly ignore it.

## `taskpool` — what the `/go-bootstrap:taskpool` skill produces

`taskpool/main.go` runs two demos:

1. **Fan-out.** Eight tasks, three workers. Results come back in submission
   order, and the example tracks the in-flight count to show the pool never
   exceeds its worker limit.
2. **Cancellation.** `Run` receives a context with a deadline. Results keep
   their length; tasks the workers did not reach stay at `T`'s zero value.
   `Run` returns no error, so the caller checks `ctx.Err()` and the zero values.

The pool does no panic recovery and does not copy the task list: submit all
tasks before calling `Run`.
