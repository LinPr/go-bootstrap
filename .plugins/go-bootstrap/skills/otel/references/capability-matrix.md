# Capability matrix by branch

Read this before planning for a service on Go 1.23–1.26.9 (`@go-1.23`). Verified
with `git ls-tree` on both branches.

**The package layout is identical on both branches.** Every module (`otel`, `http`,
`grpc`, `gin`, `resty`, `task`) exists on both, every module declares `go 1.26.10` on
`main` and `go 1.23.0` on `go-1.23`, and every `otel` subpackage has the same import
path — `otel/handler/slogbaggage`, `otel/handler/slogcallerdepth`,
`otel/handler/slogcallerstack`, `otel/handler/slogjson`, `otel/processor/severity`,
`otel/filelog`, `otel/kv`, `otel/propagation`, `otel/zapsugar`. Generated imports do
not change by branch.

`gin` is missing from `go-1.23`'s `go.work`. That only affects development inside
this repository; the module resolves normally with `go get`.

## The one API that does not exist on `go-1.23`

`resty/custom_logger.go` is `main` only: `NewSlogLogger`, `CustomLogFormatter`,
`WithLogBlackList`, `WithoutRequestHeader`. Generating any of them for a `@go-1.23`
service does not compile. Use the upstream resty logger instead.
`WithOtelPropagationInjection` exists on both.

## Behaviour that differs but compiles the same

| Area | `main` | `go-1.23` | Matters when |
| --- | --- | --- | --- |
| severity processor `Enabled` | delegates to the wrapped processor too | applies only its own floor | never in normal use — `OnEmit` is the real filter |
| filelog error after `Shutdown` | `log.ErrExporterShutdown` (sdk/log) | `filelog.ErrExporterShutdown` | only if the service compares the error; do not generate that |
| Prometheus `escaping=` negotiation | documented | not supported by client_golang v1.23.0 | only when promising dotted names to a scraper |

## Upstream versions differ

Anything the service adds next to these modules must match the branch. The service
pins the instrumentation itself — see `versions.md` for the exact `go get` lines.

| Dependency | `main` | `go-1.23` |
| --- | --- | --- |
| `go.opentelemetry.io/otel` | v1.47.0 | v1.38.0 |
| `otelhttp` / `otelgin` / `otelgrpc` / `otelmongo` | v0.72.0 | v0.63.0 |
| `google.golang.org/grpc` | v1.85.0 | v1.75.0 |
| `resty.dev/v3` | v3.0.0-rc.4 | v3.0.0-rc.3 |
| `gin-gonic/gin` | v1.12.0 | v1.11.0 |
