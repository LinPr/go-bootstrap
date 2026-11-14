---
name: otel
description: Integrate OpenTelemetry into an existing Go service using the github.com/LinPr/go-bootstrap modules (logs, traces, metrics, plus net/http, gin, gRPC and resty instrumentation). Use when the user asks to add tracing, structured logging or metrics, to correlate logs with traces, or says 埋点, 链路追踪, 接入 OpenTelemetry, 日志接入, otel 接入.
when_to_use: The repo imports or should import github.com/LinPr/go-bootstrap/otel, or the user asks for one consistent OpenTelemetry setup across Go services.
---

# Integrate OpenTelemetry with go-bootstrap

You are wiring an **existing Go service** to `github.com/LinPr/go-bootstrap`. Work in
phases. Each phase has a gate; do not start the next phase until the gate passes.
After Phase 2, do not write code until the user confirms the plan.

## Hard rules

1. **Detect before you download.** Run `scripts/detect.sh` first. Never add a
   dependency before you know the service's Go version, framework, and logging library.
2. **Never write `@latest`.** Tags can lag `main`. Pick a ref from `references/versions.md`
   and then pin the exact pseudo-version Go resolves.
3. **Never start from `Config{}`.** A zero-value `Config` has `Enable: false` on every
   signal and silently disables all telemetry. Always start from `DefaultConfig()`.
4. **Never trust remembered signatures.** Before generating code, confirm the API in
   the version actually installed:
   ```bash
   go doc github.com/LinPr/go-bootstrap/otel
   go doc github.com/LinPr/go-bootstrap/otel/filelog
   ```
   If that disagrees with `references/api-surface.md`, the installed code wins; say so
   in the final report so the skill can be updated.
5. **Alias every import.** These package names collide with upstream packages, so an
   unaliased import will fight `go.opentelemetry.io/otel`, `net/http`,
   `google.golang.org/grpc`, `gin` and `resty`:
   ```go
   bsotel  "github.com/LinPr/go-bootstrap/otel"
   bshttp  "github.com/LinPr/go-bootstrap/http"
   bsgrpc  "github.com/LinPr/go-bootstrap/grpc"
   bsgin   "github.com/LinPr/go-bootstrap/gin"
   bsresty "github.com/LinPr/go-bootstrap/resty"
   ```
6. **Do not touch unrelated code.** No renames, no formatting sweeps, no dependency
   upgrades beyond what the plan lists.

## Phase 0 — Detect (read only)

Run:

```bash
bash scripts/detect.sh .
```

It prints `key=value` lines. Read `go_version`, `framework`, `logger`, `otel_existing`
and `entrypoints`. Also open:

- `go.mod` — the `go` directive is the authority on the toolchain
- the `main` package — where `NewOtelProviders` will be called
- existing config loading — where the new exporter settings belong

Gate: if `go_version` is below 1.23, stop and report that the modules do not support
it. Do not attempt a workaround.

## Phase 1 — Pick a ref and resolve it

Read `references/versions.md`. In short:

| service `go` directive | ref |
| --- | --- |
| `>= 1.26.10` | `@main` |
| `1.23` – `1.25` | `@go-1.23` |
| `< 1.23` | unsupported |

Resolve before editing `go.mod`, so nothing changes if the module does not fit:

```bash
go mod download -json github.com/LinPr/go-bootstrap/otel@<ref> | grep -E '"(Version|Dir|Error)"'
```

Gate: this prints a `Dir` and no `Error`. Record the resolved `Version`; that is the
pseudo-version to pin. If it reports `requires go >= ...`, you picked the wrong ref —
go back to the table. Do not answer by raising the service's Go version.

Also pin the upstream instrumentation the recipes use, because their newest releases
require Go 1.26:

| Service ref | `otelgin`, `otelgrpc`, `otelhttp` |
| --- | --- |
| `@main` | `v0.72.0` |
| `@go-1.23` | `v0.63.0` |

See `references/versions.md` for the exact `go get` lines.

## Phase 2 — Write the plan, then stop

Produce one page and wait for confirmation. It must state:

- which modules will be added, with the exact pseudo-versions
- which exporter each signal uses, and whether the service has a collector endpoint
- every file that will change, and every config key that will be added
- what the operator must supply (endpoint, headers, `/metrics` exposure)
- what is explicitly out of scope

For a first integration, prefer `stdout` exporters for everything. Switching to
`http`/`grpc` is Phase 6, after the wiring is proven.

## Phase 3 — Generate the bootstrap wrapper

Copy `templates/otel_bootstrap.go.tmpl` into the service as
`internal/observability/otel.go` and adapt it. It must:

- start from `bsotel.DefaultConfig()`
- take service name/version from configuration or build info, never a literal
- return a shutdown function that honors a caller-supplied `context`
- be called exactly once, from `main`, before the server starts

Then wire it into `main`:

```go
shutdown, err := observability.Init(ctx, observability.Config{ /* ... */ })
if err != nil {
    log.Fatalf("observability: %v", err)
}
defer shutdown(context.Background()) // in a real service, use a timeout
```

Gate: `go build ./...` passes.

## Phase 4 — Route logs into OTel

Only `slog` and `zap` are implemented. Read `recipes/logging.md`.

- `slog` → `Log.Logger = bsotel.LoggerTypeSlog`. This sets `slog.SetDefault`.
- `zap` → `Log.Logger = bsotel.LoggerTypeZap`. This calls `zap.ReplaceGlobals`.
- `logrus` / `logr` → **refuse**. They are accepted by the config without error but
  install nothing, so logs silently never reach OTel. Tell the user and offer either
  a bridge written by the team, or migrating the call sites.

Regardless of the bridge, `Log.Level` accepts only `debug`, `info`, `warn`, `error`;
anything else fails initialization.

Gate: run the service and confirm one log record carrying a non-zero `trace_id` in
the stdout exporter output.

## Phase 5 — Instrument the boundary

Load exactly the recipe that matches Phase 0:

| Detected | Recipe |
| --- | --- |
| `net/http` server or client | `recipes/net-http.md` |
| gin | `recipes/gin.md` |
| gRPC | `recipes/grpc.md` |
| resty v3 client | `recipes/resty.md` |

A service usually needs more than one. Do not invent glue between modules: they are
independent, and each only does its own job.

Gate: make one real request end to end and show a server span and, if there is an
outbound call, a child client span in the same trace.

## Phase 6 — Switch to a collector

Only after Phase 5 is green:

- `ExporterTypeHTTP` needs a full URL (`http://host:4318/v1/logs`).
- `ExporterTypeGRPC` needs `host:port` (`host:4317`).
- Both are insecure: `https://` is still plaintext. Say this out loud rather than
  implying TLS works.
- Metrics always register a Prometheus reader as well, so either expose `/metrics`
  with `promhttp.Handler()` or tell the user they can ignore it.

Gate: telemetry shows up in the collector, and `/metrics` responds if exposed.

## Phase 7 — Verify and hand off

Run, in the service module:

```bash
go build ./...
go vet ./...
go test ./...          # if the service has tests
go test -race ./...    # for services with concurrent handlers
```

Then report:

- modules and exact versions added
- files changed
- config keys and environment variables added
- which signals are enabled, and with which exporter
- anything the collector or platform team must confirm
- any place where the installed API differed from this skill

## References

| File | Read it when |
| --- | --- |
| `references/versions.md` | choosing a ref, or the Go version check failed |
| `references/config.md` | choosing exporter/logger/rotate values, or a config field is unclear |
| `references/capability-matrix.md` | the service is on Go 1.23–1.25 |
| `references/pitfalls.md` | before finishing; these are failure modes seen in practice |
| `references/api-surface.md` | offline fallback when `go doc` is unavailable |
| `templates/otel_bootstrap.go.tmpl` | Phase 3 |
| `scripts/detect.sh` | Phase 0 |
| `example/otel` in the repository | you want the reference end state: init, net/http and gRPC wires in one runnable service |
