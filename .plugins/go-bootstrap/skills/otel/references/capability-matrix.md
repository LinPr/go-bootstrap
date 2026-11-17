# Capability matrix by branch

Verified by comparing the two branches file by file. Check this before planning any
integration for a service on Go 1.23–1.26.9.

| Capability | `main` | `go-1.23` |
| --- | --- | --- |
| `otel` init, `Config`, `DefaultConfig`, shutdown | yes | yes |
| `otel/filelog` (otlp_json + json formats, rotation) | yes | yes |
| `otel/kv` | yes | yes |
| `otel/propagation` | yes | yes |
| baggage-as-slog-attributes handler | `otel/handler/slogbaggage` | `otel/slogbaggage` |
| severity floor processor | `otel/processor/severity` | `otel/severity_processor.go` |
| `otel/handler/slogcallerdepth` (caller PC fix) | yes | **no** |
| `otel/handler/slogcallerstack` (`stack` attr above a level) | yes | **no** |
| `otel/handler/slogjson` (JSON composite attrs) | yes | **no** |
| `otel/zapsugar` | yes | yes |
| `http`: `Chain`, `OtelMiddleware`, `NewHttpClient`, `WithOtelHttpTransport` | yes | yes |
| `grpc`: baggage + logging interceptors, message-size stats | yes | yes |
| `gin`: `WithOtelBaggageFromHeader` | yes | yes |
| `resty`: `WithOtelPropagationInjection` | yes | yes |
| `resty`: `NewSlogLogger`, `CustomLogFormatter`, `WithoutRequestHeader` | yes | **no** |
| `task`: generic worker pool | yes | yes |

## Differences that can break generated code

### resty logging helpers

`resty/custom_logger.go` does not exist on `go-1.23`. Do not generate
`bsresty.NewSlogLogger()` for a service on that branch; it will not compile. Use the
upstream resty logger or a local implementation instead.

### filelog shutdown error

After `Shutdown`, `Export` returns an error whose type differs by branch:

| Branch | Value |
| --- | --- |
| `main` | `log.ErrExporterShutdown` from `go.opentelemetry.io/otel/sdk/log` |
| `go-1.23` | `filelog.ErrExporterShutdown`, declared by this project |

Only matters if the service inspects the error. Generated code should not compare it
against a literal.

### Log severity filtering

`severity.NewSeverityProcessor(...)` returns a processor whose `Enabled` delegates to
the wrapped processor on `main` and only applies its own floor on `go-1.23`.
Observable behaviour is the same for normal usage; do not build logic on the
difference. The package lives at `otel/processor/severity` on `main` and is a single
`otel/severity_processor.go` file on `go-1.23`, so import paths in generated code
differ between branches.

## gin and `go.work`

`go-1.23`'s `go.work` omits `./gin`. That only means the module is not built when
developing this repository on that branch. The module itself is present, declares
`go 1.23.0`, and resolves normally with `go get`. Treat it as available.

## Upstream dependency versions differ

The two branches depend on different OTel releases, so anything the service adds
alongside them must be pinned accordingly:

| Dependency | `main` | `go-1.23` |
| --- | --- | --- |
| `go.opentelemetry.io/otel` | v1.47.0 | v1.38.0 |
| `otelhttp` | v0.72.0 | v0.63.0 |
| `otelgin` / `otelgrpc` (service-supplied) | v0.72.0 | v0.63.0 |
| `google.golang.org/grpc` | v1.85.0 | v1.75.0 |
| `resty.dev/v3` | v3.0.0-rc.4 | v3.0.0-rc.3 |

A bare `go get` of `otelgin` or `otelgrpc` on a 1.23 service resolves to a version
that requires Go 1.26 and fails. Pin as shown in `versions.md`.

`gin` and `test` declare `go 1.26.10` on `main`, the rest declare `go 1.26.10`.
`gin-contrib/sse` v1.2.0+ requires 1.26.10, so `gin` cannot stay lower while using
the current `gin-gonic/gin`. The workspace `go.work` is `1.27.1`, so this does not
change what toolchain builds the repository.

## Third-party client instrumentation is service-supplied

None of the data-store instrumentation lives in this repository; the service adds four
independent modules. They are not affected by the branch split, but each has its own
Go floor, so check it before adding on a 1.23 service:

| Client | Package added by the service | Go floor | Notes |
| --- | --- | --- | --- |
| gorm | `uptrace/opentelemetry-go-extra/otelgorm` | 1.23 | also pulls `otelsql` for DB metrics |
| go-redis v9 | `redis/go-redis/extra/redisotel/v9` | 1.23 | version must match `go-redis` |
| franz-go | `twmb/franz-go/plugin/kotel` | 1.23 | hooks are set at client construction |
| mongo-driver v1 | `.../mongo/otelmongo` | 1.23 | v2 driver is not supported |

These are all validated together in `example/server` on `main`. On `go-1.23`, verify each
`go get` does not request a toolchain upgrade before adding it to the plan — the
pattern from pitfall 13 applies to every one of them, not just `otelgin`/`otelgrpc`.

## Modules exist on both branches

All six — `otel`, `http`, `grpc`, `gin`, `resty`, `task` — exist on both branches.
There is no need to guard an import by branch except for `resty/custom_logger.go`.
