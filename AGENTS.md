# AGENTS.md

Guidance for AI coding agents (and humans) working in this repository.

## Repository shape

A Go workspace: `go.work` lists independent modules. The `test` module is an
integration consumer of the others, so `./...` does not work from the
repository root — use `github.com/LinPr/go-bootstrap/...` or a Taskfile task.

| Module | `main` | `go-1.23` | Notes |
| ------ | ------ | --------- | ----- |
| `example` | yes | yes | runnable otel example; `go run ./server` |
| `gin` | yes | **no** | never in `go-1.23`'s `go.work`, but the directory exists |
| `grpc` `http` `otel` `resty` `task` | yes | yes | identical package layout |
| `test` | yes | yes | integration consumer; not library code |
| `taskpool` (under `example/`) | yes | **no** | not ported to `go-1.23` |

## Branches target different Go versions

Two long-lived branches, each pinned to a different Go release. Resolve the
toolchain from the checked-out branch, never from memory.

| Branch | Go version | Notes |
| ------ | ---------- | ----- |
| `main` | 1.27.x | development branch; source of truth for behaviour |
| `go-1.23` | 1.23.0 | maintenance branch; no `gin` in `go.work` |

The authoritative value is the `go` directive in `go.work` — read it rather than
hard-coding a version.

## Use Taskfile tasks, not raw go commands

`Taskfile.yml` reads that directive and runs every command with the matching
toolchain, so the branch decides the Go version. When no local binary matches it
falls back to `GOTOOLCHAIN=go<version>`, which downloads the release.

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

1. Prefer `task build`, `task vet`, `task test:unit` — no environment setup.
2. If you must run `go` directly, confirm `task env` first. A version mismatch
   is a hard error, not a warning.
3. Only run `task tidy` when the dependency graph actually changed; it rewrites
   `go.mod`/`go.sum` and the result differs per Go release.
4. Do not hard-code a Go version in commands or docs — read `go.work`.

## Known pitfalls

- Code shared with `go-1.23` must not use **Go 1.24** APIs — `t.Context()`,
  `t.Chdir()`, `t.Output()` — or **Go 1.25** ones such as `sync.WaitGroup.Go`.
  They do not compile there. Use `context.Background()` and
  `wg.Add(1)` + `go func() { defer wg.Done(); ... }()`; do not bump the branch's
  Go version to work around it.
- `task tidy` only visits modules in `go.work`, so it skips `gin` on `go-1.23`.
  Tidy `gin` by hand if it changes.
- `go.work.sum` is tracked and its contents differ between branches; commit
  updates but never copy it across a branch switch. Each branch's copy is
  committed **complete**, so a clean build does not modify it. Complete means it
  already holds every `/go.mod` hash and every `h1:` hash the module graph can
  reach — including modules only an integration or e2e build loads, such as
  `go.yaml.in/yaml/v3`, which arrives indirectly through `grpc-gateway/v2`. If a
  build adds a line the file was incomplete: keep the line and commit it. Do not
  revert it, and do not reach for `-mod=readonly`, which does not prevent the
  write.
- **Do not run `go work sync`**: it rewrites every module's `go.mod` and
  silently upgrades dependencies.
- The Prometheus exporter is created with `otlptranslator.NoTranslation`, so
  metric names are exported verbatim. Do not remove that option; it is not the
  default and exported names change silently without it.
- `otel/config.go`'s `Rotate` struct carries **no** `json`/`yaml` tags on either
  branch. The library never serializes config — callers wrap it themselves — so
  tags would invent vocabulary the repo does not own. Do not add them.
- `example` reads **no environment variable**. Exporter endpoints and every other
  setting come from the file named by `-config`; the e2e test writes a throwaway
  file and passes `-config` too. Do not reintroduce an `os.Getenv` override — a
  second config channel that production inherits silently is exactly what the
  skill's hard rule 9 forbids.
- A few call sites must stay different from `main` because a pinned dependency
  or the Go version forbids `main`'s form. See
  [Version-forced differences from `main`](#version-forced-differences-from-main):
  do not "fix" them and do not bump a version to make the copy easier.

## Version-forced differences from `main`

`main` is the source of truth for behaviour and package layout. When porting a
feature to `go-1.23`, copy the behaviour, not the call shape: the branch keeps a
different form only where a pinned dependency or the Go version makes `main`'s
form uncompilable. Never change any item below back, and never raise the
branch's Go version or bump a dependency to make the copy easier.

Pins that cause the divergence:

| Dependency | `main` | `go-1.23` |
| ---------- | ------ | --------- |
| `go` directive in `go.work` | 1.27.1 | 1.23.0 |
| `go` directive in `otel/go.mod` / `example/go.mod` | 1.26.10 | 1.23.0 |
| `go.opentelemetry.io/otel` | v1.47.0 | v1.38.0 |
| `go.opentelemetry.io/otel/log` + `sdk/log` | v1.47.0 | v0.14.0 |
| `otel/exporters/prometheus` | v0.69.0 | v0.60.0 |
| `prometheus/otlptranslator` | v1.0.0 | v0.0.2 |
| `prometheus/client_golang` | v1.25.0 | v1.23.0 |
| `otelgrpc` / `otelhttp` / `otelmongo` | v0.72.0 | v0.63.0 |
| `google.golang.org/grpc` | v1.85.0 | v1.75.0 |
| `redis/go-redis/v9` | v9.23.0 | v9.18.0 |
| `twmb/franz-go` / `kotel` | v1.22.3 / v1.7.1 | v1.18.1 / v1.6.0 |
| `gorm.io/plugin/opentelemetry` / `gorm` | v0.1.16 / v1.31.2 | v0.1.14 / v1.25.12 |

What those pins force:

| Path | `go-1.23` form | `main` form | Boundary |
| ---- | -------------- | ----------- | -------- |
| `otel/processor/severity/severity_processor.go` | `return param.Severity >= p.minSeverity` | `... && p.Processor.Enabled(ctx, param)` | `Processor.Enabled` added in sdk/log **v0.21.0** |
| `otel/provider.go` | `global.SetLoggerProvider(...)` | `otel.SetLoggerProvider(...)` | `otel.SetLoggerProvider` added in otel **v1.47.0** |
| `otel/handler/slogcallerstack/compose_test.go`, `otel/init_otel_test.go` | `runtime.CallersFrames([]uintptr{r.PC}).Next()` | `r.Source()` | `slog.Record.Source` is **Go 1.25** |
| `otel/filelog/transform/record_json.go` | `WalkAttributes(func(kv api.KeyValue, ...)` + local `logValueToAny` | `WalkAttributes(func(kv attribute.KeyValue, ...)` + `kv.Value.AsInterface()` | signature changed in sdk/log **v0.21.0** |
| `otel/filelog/exporter.go` | local `ErrExporterShutdown` | `log.ErrExporterShutdown` | unexported until **v1.47.0** |
| `otel/README.md` | no `escaping=` paragraph | documents `promhttp`'s `escaping` | unsupported by client_golang **v1.23.0** |
| `go.work` | `replace github.com/ugorji/go => github.com/ugorji/go v1.2.14` | no replace | `gorm.io/plugin/opentelemetry` **v0.1.14** reaches `ugorji/go v1.1.4`; v0.1.15+ would raise gorm to v1.30.0 |

Why each is acceptable:

- **Severity `Enabled`**: the floor in `OnEmit` is the real filter; `Enabled`
  only lets the bridge skip building records early.
- **Logger provider**: `otel/log/global` is the v1.38.0 home of the same call.
- **Caller resolution**: production logging is identical; only the test's way of
  reading the PC differs.
- **Attribute walk**: `log.Value` has no `AsInterface()`, hence `logValueToAny`.
- **Shutdown sentinel**: kept under the local name so callers compile unchanged.
- **`escaping=`**: a doc-only difference.
- **`ugorji/go` replace**: `ugorji/go v1.1.4` still contains the `codec` package
  that gin imports from the split-out `ugorji/go/codec` module, so the workspace
  build fails with an ambiguous import. It cannot live in `example/go.mod`:
  `go mod tidy` drops it, because the example imports no `codec`. Remove it only
  together with moving the example off plugin v0.1.13/v0.1.14.

`example/go.mod` follows the same pattern: the code is byte-identical to `main`
except `go.mod`, `go.sum` and `README.md` (a dependency table), and
`example/taskpool/` is absent. Do not add Go 1.24+ syntax to make it match.

## Never cherry-pick between the two branches

Port a change to the other branch by hand. Do not use `git cherry-pick`, and do
not use `git merge` either, for the same reasons:

- The commits do not contain the same files. `main` carries `.plugins/`,
  `.claude-plugin/`, `gin/` and `example/taskpool/`; `go-1.23` has none of
  them, so a pick drags in content that has no place on that branch.
- A pick applies the recorded patch, not the intent. Where a dependency pin
  forces a different call shape (see
  [Version-forced differences from `main`](#version-forced-differences-from-main)),
  the patch either fails to apply or, worse, applies and does not compile.
- It bypasses review of what actually lands, which is the only thing that keeps
  the two branches behaviourally identical while their call shapes differ.

What to do instead: read the commit (`git show <sha> -- path`), decide which
hunks belong on the target branch, and re-apply them by hand with the target
branch's own conventions — behaviour is copied, call shape is not. If a hunk
does not belong, say so rather than silently porting it. Commit on the target
branch with its own message.

`AGENTS.md` itself is the exception that proves the rule: it must stay
byte-identical on both branches, so an edit to it is made twice, verbatim, and
`git diff origin/main:AGENTS.md AGENTS.md` must be empty afterwards.

## Commits

Conventional Commits with a module scope: `fix(otel): ...`, `docs(gin): ...`.
Keep independent modules' changes in separate commits.
