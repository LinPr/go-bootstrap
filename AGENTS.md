# AGENTS.md

Guidance for AI coding agents (and humans) working in this repository.

## Repository shape

This is a Go workspace: `go.work` lists independent modules (`gin`, `grpc`,
`http`, `otel`, `resty`, `task`, `test`). The `test` module is an integration
consumer of the others, so package patterns like `./...` do not work from the
repository root — use `github.com/LinPr/go-bootstrap/...` or a Taskfile task.

`main` carries every module. `go-1.23` carries the same set except `gin`,
which is never in its `go.work`; `resty` and `task` are present there and build
on Go 1.23.

## Branches target different Go versions

Two long-lived branches are maintained, each pinned to a different Go release.
Always resolve the toolchain from the checked-out branch, never from memory.

| Branch | Go version | Notes |
| ------ | ---------- | ----- |
| `main` | 1.27.x | development branch; `go.work` includes every module |
| `go-1.23` | 1.23.0 | maintenance branch; `gin` is not in `go.work` |

The authoritative value is the `go` directive in `go.work` — read it rather
than hard-coding a version.

## Use Taskfile tasks, not raw go commands

`Taskfile.yml` reads that directive and runs every command with the matching
toolchain, so the branch decides the Go version automatically. Tasks work on a
machine with no Go version manager: when no local binary matches, they fall
back to `GOTOOLCHAIN=go<version>`, which downloads the release.

```bash
task env        # branch, required Go version, actual toolchain
task build      # build every workspace module
task vet        # vet every workspace module
task test       # all tests, including the integration module
task test:unit  # library modules only
task tidy       # go mod tidy in each module, with the branch toolchain
task ci         # vet + test
```

Rules for agents:

1. Prefer the Taskfile over hand-written `go` invocations: `task build`,
   `task vet`, and `task test:unit` need no environment setup.
2. If you must run `go` directly, confirm `task env` first. A version mismatch
   is a hard error, not a warning.
3. Only run `task tidy` when the dependency graph actually changed; it rewrites
   `go.mod`/`go.sum` and the result differs per Go release.
4. Do not hard-code a Go version in commands or docs — read `go.work`.

## Known pitfalls

- Code shared with `go-1.23` must not use APIs added in **Go 1.24**, notably
  `t.Context()`, `t.Chdir()`, and `t.Output()`. They do not compile there, so
  `task vet` and `task test` fail with `t.Context undefined`. Use
  `context.Background()` in test files that must build on both branches; do not
  bump the branch's Go version to work around it.
- Likewise avoid **Go 1.25** APIs such as `sync.WaitGroup.Go`. Use
  `wg.Add(1)` plus `go func() { defer wg.Done(); ... }()` instead.
- `task tidy` only visits modules listed in `go.work`, so it skips `gin` on
  `go-1.23`. Tidy `gin` by hand if it changes.
- `go.work.sum` is not gitignored; commit it whenever the toolchain generates or
  updates it. It is tracked on both branches and its contents differ between
  them, so never copy it across a branch switch.
- `otel/go.mod` on `go-1.23` pins `github.com/prometheus/otlptranslator` to
  `v0.0.2`, the version matching `go.opentelemetry.io/otel/exporters/prometheus`
  `v0.60.0`.
- The Prometheus exporter is created with `otlptranslator.NoTranslation`, so
  metric names are exported verbatim. Do not remove that option; it is not the
  default and exported names change silently without it.
- A few call sites must stay different from `main` because a pinned dependency
  or the Go version forbids `main`'s form. They are listed in
  [Version-forced differences from `main`](#version-forced-differences-from-main)
  — do not "fix" them and do not bump a version to make the copy easier.

## Version-forced differences from `main`

`main` is the source of truth for behaviour and package layout. When porting a
feature to `go-1.23`, copy the behaviour, not the call shape: the branch keeps a
different form only where a pinned dependency or the Go version makes `main`'s
form uncompilable. Never change any item below back to `main`'s form, and never
raise the branch's Go version or bump a dependency to make the copy easier.

Pinned versions that cause the divergence:

| Dependency | `main` | `go-1.23` |
| ---------- | ------ | --------- |
| `go` directive in `go.work` | 1.27.1 | 1.23.0 |
| `go` directive in `otel/go.mod` | 1.26.10 | 1.23.0 |
| `go.opentelemetry.io/otel` | v1.47.0 | v1.38.0 |
| `go.opentelemetry.io/otel/log` | v1.47.0 | v0.14.0 |
| `go.opentelemetry.io/otel/sdk/log` | v1.47.0 | v0.14.0 |
| `go.opentelemetry.io/otel/exporters/prometheus` | v0.69.0 | v0.60.0 |
| `github.com/prometheus/otlptranslator` | v1.0.0 | v0.0.2 |
| `github.com/prometheus/client_golang` | v1.25.0 | v1.23.0 |

What those pins force:

1. **`otel/processor/severity/severity_processor.go` — `Enabled`**
   - `main`: `return param.Severity >= p.minSeverity && p.Processor.Enabled(ctx, param)`
   - `go-1.23`: `return param.Severity >= p.minSeverity`
   - Cause: `log.Processor` has no `Enabled` method in sdk/log v0.14.0; it was
     added in v0.21.0, so the delegation does not compile on the pinned version.
     The severity floor in `OnEmit` remains the real filter; `Enabled` only lets
     the bridge skip building records early.

2. **`otel/provider.go` — registering the logger provider**
   - `main`: `otel.SetLoggerProvider(p.logProvider)`, importing
     `go.opentelemetry.io/otel`.
   - `go-1.23`: `global.SetLoggerProvider(p.logProvider)`, importing
     `go.opentelemetry.io/otel/log/global`.
   - Cause: `otel.SetLoggerProvider`/`otel.GetLoggerProvider` were added in
     otel v1.47.0. On v1.38.0 the equivalent lives in `otel/log/global`.

3. **Tests that resolve a record's caller**
   - `main`: `r.Source()`.
   - `go-1.23`: `f, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()` and
     compare `f.File`.
   - Cause: `slog.Record.Source()` was added in **Go 1.25**; the branch's
     Go 1.23 stdlib has no such method. Production logging is identical on both
     branches; only the test's way of reading the PC differs.

4. **`otel/filelog/transform/record_json.go` — attribute value type**
   - `main`: `r.WalkAttributes(func(kv attribute.KeyValue) bool { ... kv.Value.AsInterface() })`.
   - `go-1.23`: `r.WalkAttributes(func(kv api.KeyValue) bool { ... logValueToAny(kv.Value) })`
     with `api "go.opentelemetry.io/otel/log"`.
   - Cause: sdk/log v0.14.0 declares `Record.WalkAttributes` over `log.KeyValue`;
     the signature moved to `attribute.KeyValue` in sdk/log v0.21.0. `log.Value`
     also has no `AsInterface()`, hence the local `logValueToAny` helper.

5. **`otel/filelog/exporter.go` — shutdown sentinel**
   - `main`: return `log.ErrExporterShutdown`.
   - `go-1.23`: return the package's own
     `var ErrExporterShutdown = errors.New("exporter is shutdown")`.
   - Cause: sdk/log v0.14.0 keeps that sentinel unexported; it is exported in
     v1.47.0. Keep the local name so callers compile unchanged on both branches.

6. **`otel/README.md` — no `escaping=` paragraph**
   - `main` documents the `promhttp` `escaping` query parameter.
   - `go-1.23` cannot: `client_golang` v1.23.0 does not support it.

Not version-forced but deliberate: `otel/config.go`'s `Rotate` struct carries
**no** `json`/`yaml` tags on either branch. The config is never serialized
directly — callers wrap it themselves — so tags would invent vocabulary the
repo does not own. Do not restore them.

## Commits

Conventional Commits with a module scope: `fix(otel): ...`, `docs(gin): ...`.
Keep independent modules' changes in separate commits.
