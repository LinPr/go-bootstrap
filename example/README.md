# Examples

A runnable end state for the `otel` skill. This branch pins older dependencies
than `main` so the module builds on Go 1.23:

| Dependency | `main` | this branch (`go-1.23`) |
| ---------- | ------ | ----------------------- |
| `go` directive | 1.26.10 | 1.23.0 |
| `go.opentelemetry.io/otel` | v1.47.0 | v1.38.0 |
| `otelgrpc` / `otelhttp` / `otelmongo` | v0.72.0 | v0.63.0 |
| `google.golang.org/grpc` | v1.85.0 | v1.75.0 |
| `redis/go-redis/v9` | v9.23.0 | v9.18.0 |
| `twmb/franz-go` / `kotel` | v1.22.3 / v1.7.1 | v1.18.1 / v1.6.0 |
| `gorm.io/plugin/opentelemetry` / `gorm` | v0.1.16 / v1.31.2 | v0.1.14 / v1.25.12 |

The code is the same on both branches; only the pins differ. `main` is the
source of truth for behaviour.

```bash
cd example
go run ./server      # HTTP + gRPC server, instrumented
go run ./client      # paired client: HTTP call, gRPC unary, gRPC stream
go test -tags e2e ./e2e/   # asserts the traces and logs connect
```

`server` prints the two addresses it bound to, and `client` takes them as flags.
Both read `config.yaml` from this directory, and both take `-config` to point at
a different file. Nothing comes from the environment: the file is the only
input, so what the binaries do is always visible in a file you can read.

## Layout

```
example/
├── config.yaml              # shared configuration; `observability` and `data` are top-level
├── otelconf/                # the observability schema and its mapping (shared)
│   ├── config.go            #   tagged struct, Load, Validate
│   └── otel.go              #   mapping onto bsotel.Config, Init, baggage wrapper
├── server/
│   ├── main.go              # wiring: one Init, stores, both servers, graceful shutdown
│   ├── selector.go          # the `data` section -> data.Selector, driver choice
│   ├── api/                 # generated OrderService protobuf/gRPC code
│   └── internal/
│       ├── order/           # domain model, Repository interface, memory store, metrics
│       ├── data/            # instrumented stores: gorm, redis, kafka, mongo
│       ├── httpapi/         # HTTP handlers, which call the gRPC API
│       └── grpcapi/         # gRPC handlers, which use the repository and the stores
├── client/main.go           # paired client for the server above
└── e2e/e2e_test.go          # end-to-end trace/log assertions
```

Each layer exists to show one thing:

| Layer | What it demonstrates |
| --- | --- |
| `otelconf` | the library does not deserialize; the service owns the schema and maps it |
| `server/main.go` | one initialization before serving, shutdown deferred first |
| `server/internal/httpapi` | server span from `NewHttpServerOtelHandler`; `r.Context()` flows down |
| `server/internal/grpcapi` | `otelgrpc` spans plus `bsgrpc` baggage and logging |
| `server/internal/order` | the `Repository` boundary; application instruments; `slog.InfoContext` in a request path |
| `server/internal/data` | the four instrumented clients, each installed on a client the service already owns |
| `client/main.go` | client spans from the OTel transports; traceparent reaches the server |

## The data stores

`server/internal/data` holds the four clients a service of this shape usually
has. Each is instrumented where it is created, so the call sites stay unchanged —
what they must do is pass the request context:

| Store | Instrumentation | Where it hooks |
| --- | --- | --- |
| SQL (gorm) | `tracing.NewPlugin` (`gorm.io/plugin/opentelemetry`, gorm's own) on the `*gorm.DB` | callback chain: every query and transaction |
| Redis | `redisotel.InstrumentTracing` / `InstrumentMetrics` | hooks on the existing client |
| Kafka | `kotel` hook set via `kgo.WithHooks` | produce and fetch |
| MongoDB | `otelmongo.NewMonitor()` in `ClientOptions` | command monitor |

Selection is per store, through `enable` flags in the `data` section of
`config.yaml`. SQL is on by default with in-memory sqlite; Redis, Kafka and
MongoDB are off because they need a reachable server. A store that fails to open
is logged and skipped — the server still serves from the in-memory repository,
so `go run ./server` works on a machine with nothing else installed.

The `data` section is the server's own, not part of observability: the library
knows nothing about databases. `server/selector.go` is where the two meet — it
turns addresses into a `data.Selector` and picks the dialector. The `data`
package takes a `gorm.Dialector`, not a driver name, so it never has to import a
driver the service may not use; the example links sqlite only.

With all four enabled, one `GetOrder` call shows the full picture in one trace:

```
gRPC server span
  ├─ select orders       (gorm tracing plugin, reading the order)
  ├─ incr                (redisotel, cache bump)
  ├─ <topic> publish     (kotel, event)
  └─ orders.insert       (otelmongo, document write)
```

## The trace the example produces

One HTTP request from the client becomes one trace spanning both processes:

```
client:  client.http
           └─ HTTP GET ─────────────► server: GET /orders/{id}
                                                └─ server: order.GetOrder
                                                     └─ gRPC client span ──► gRPC server span
```

The direct gRPC call and the streaming call each produce their own trace, also
spanning client and server.

Both directions propagate with the library's global propagator, and neither
transport needs per-service wiring for it:

- HTTP: `http.NewHttpServerOtelHandler` wraps the handler with
  `otelhttp.NewHandler`, which extracts the incoming `traceparent` and
  `baggage` headers using the global propagator. `bshttp`'s client transport
  injects them.
- gRPC: `grpc.NewServerOtelHandler` and the client interceptor from `bsgrpc` do
  the same through `otelgrpc`.

Promoting a plain header into baggage is the one thing each transport does need
a helper for, and both helpers come from this repository rather than being
written per service:

- gRPC: `bsgrpc.UnaryServerBaggageInterceptor` and its stream counterpart read
the named metadata keys.
- HTTP: `bshttp.WithBaggage` reads the named request headers. `startHTTP` chains
it in front of `bshttp.OtelMiddleware`, so the members are on the context before
the server span is created and every log record in the request carries them.

That is why the client can set `x-request-id` as request baggage and the server
logs it on either path: the header becomes baggage in the server's context, and
`slogbaggage` copies `otelconf.LogBaggageMembers` onto every record — as record
attributes, not resource attributes, since the value changes per request.

What the example deliberately does **not** do:

- it does not start from `bsotel.Config{}`; `Init` starts from `DefaultConfig()`
- it reads no environment variable at all, `OTEL_EXPORTER_OTLP_*` included.
  Exporter endpoints live in `config.yaml`; a conformance check or an e2e test
  points the binaries at its own file with `-config` instead
- it does not read which request headers reach the logs from configuration: the set
  is a literal in `otelconf.LogBaggageMembers`, because it is fixed for the service
  and must not drift between staging and production. Those members land on each log
  **record**, not on the resource — they vary per request, and a resource attribute
  that changes per request would make every export batch its own entity in backends
  that index resources
- it does not rename metrics for conformance; the OTel names are used because this
  is a new service. A service with dashboards keeps its Prometheus names

## The end-to-end test

`e2e/e2e_test.go` is the executable form of the skill's Phase 4 and Phase 5 gates.
It starts both binaries, drives one HTTP request, one unary gRPC call and one
streaming call, and then asserts on the captured output:

| Assertion | Catches |
| --- | --- |
| a span carries a non-zero trace id, in each process | instrumentation not installed, or spans not exported |
| a log record carries a non-zero trace id, in each process | `slog.InfoContext` missing, or the call site used a background context |
| client and server share a trace id | traceparent not crossing the wire |
| a log record carries `x-request-id` | baggage promotion or the `slogbaggage` wrapper missing |

The suite runs the server twice: once on the in-memory repository, and once with
`data.sql` enabled. The second case exists because the shipped `config.yaml`
turns sqlite on, and a store that opens successfully but answers the first
request with `record not found` passes every assertion above while still being
broken for the reader who copies `config.yaml`. `OpenSQL` seeds the rows the
README's `curl` reads, so opening the store is enough to serve.

It is guarded by the `e2e` build tag, so `go test ./...` stays fast.
