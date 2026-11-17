---
name: otel
description: Integrate OpenTelemetry into an existing Go service using the github.com/LinPr/go-bootstrap modules (logs, traces, metrics, plus net/http, gin, gRPC, resty, gorm, redis, Kafka and MongoDB instrumentation), then validate the emitted telemetry against the OpenTelemetry semantic conventions with weaver and write a conformance report. Use when the user asks to add tracing, structured logging or metrics, to correlate logs with traces, or says 埋点, 链路追踪, 接入 OpenTelemetry, 日志接入, otel 接入, otel 改造.
when_to_use: The repo imports or should import github.com/LinPr/go-bootstrap/otel, or the user asks for one consistent OpenTelemetry setup across Go services, or asks to check whether emitted telemetry follows the OTel semantic conventions.
---

# Integrate OpenTelemetry with go-bootstrap

You are wiring an **existing Go service** to `github.com/LinPr/go-bootstrap`. Work in
phases. Each phase has a gate; do not start the next phase until the gate passes.
After Phase 2, do not write code until the user confirms the plan.

The integration has two halves and both are mandatory:

1. **Instrument** (Phases 3–7) — emit logs, traces and metrics.
2. **Conform** (Phase 8) — measure the telemetry against the OpenTelemetry semantic
   conventions and hand the user a written report.

A finished integration that was never measured is not finished. The report is a
deliverable even when the service has violations, and it usually will: the point is
to tell the user what to fix next, not to claim the work is clean.

## Hard rules

1. **Detect before you download.** Run `scripts/detect.sh` first. Never add a
   dependency before you know the service's Go version, framework, logging library and
   which third-party clients it uses.
2. **Never write `@latest`.** Tags can lag `main`. Pick a ref from `references/versions.md`
   and then pin the exact pseudo-version Go resolves.
3. **Never start from `Config{}`.** A zero-value `Config` has `Enable: false` on every
   signal and silently disables all telemetry. Always start from `DefaultConfig()`.
4. **Never trust remembered signatures.** Before generating code, confirm the API in
   the version actually installed. `go doc` only answers for a module already in
   `go.mod`, so this runs after the Phase 1 `go get`:
   ```bash
   go doc github.com/LinPr/go-bootstrap/otel
   go doc github.com/LinPr/go-bootstrap/otel/filelog
   ```
   Before that point, read the source instead — the path is the `Dir` that
   `go mod download -json` printed:
   ```bash
   sed -n '1,90p' "$DIR/provider.go"
   ```
   If either disagrees with `references/api-surface.md`, the installed code wins; say
   so in the final report so the skill can be updated.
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
6. **`ctx` is the trace.** Every span and every trace-linked log comes from the
   context passed in. Passing `context.Background()` inside a request path silently
   produces orphan telemetry that looks correct in isolation. See
   "Context propagation" below; this is the rule most integrations get wrong.
7. **Never instrument a library the user has not approved.** If a client library has
   no recipe, stop at Phase 2 and ask. Do not silently swap in a lookalike package.
8. **Do not touch unrelated code.** No renames, no formatting sweeps, no dependency
   upgrades beyond what the plan lists.

## Context propagation

OpenTelemetry has no ambient state: a span is only parented if the *caller's*
`context.Context` reaches the instrumentation. **Read `references/context.md` before
writing Phase 5 code.** The three rules that break traces when ignored:

- every I/O function takes `ctx context.Context` first, and passes the received one
  down (derive only to add a deadline);
- no `context.Background()` / `context.TODO()` below `main` — a shutdown path uses
  `context.WithoutCancel(ctx)` plus a timeout;
- never store a context in a struct field, including a `*gorm.DB` built with
  `Session{Context: ...}`.

Gate: before Phase 5 code is written, grep the diff for `context.Background` /
`context.TODO` inside non-`main` packages and confirm each remaining one is a
shutdown path.

## Phase 0 — Detect (read only)

Run:

```bash
bash scripts/detect.sh .
```

It prints `key=value` lines. Read:

- `go_version` — the `go` directive, the authority on the toolchain
- `framework`, `logger`, `otel_existing`, `entrypoints`
- `dep_<library>=<version> imported|unused` for each third-party client it knows
  (`gorm`, `redis`, `mongo`, `mongo2`, `kafka`, `sqlx`, `pgx`, `mysql`, `kafka-sarama`,
  `amqp`, `elastic`)
- `instrumented` — what is already wired, so a second run is incremental

Also open `go.mod`, the `main` package, and the existing config loading.

Gate: if `go_version` is below **1.23**, stop. OpenTelemetry's Go semantic
conventions and the modules in this repository do not support anything older, so the
correct recommendation is to upgrade the module's `go` directive, not to work around
it. Say so explicitly and let the user decide — do not edit `go.mod` to a version
the service's own build cannot produce.

Gate: present the third-party library table from `detect.sh` to the user in Phase 2,
with a `recipe available` column. For every `imported` row with **no** recipe, the
user has to explicitly approve the integration before you proceed; otherwise that
client stays uninstrumented and the report says so.

The recipes and the libraries they cover, so the table can be filled in exactly:

| `detect.sh` key | Library | Recipe |
| --- | --- | --- |
| `dep_gorm` | `gorm.io/gorm` | `recipes/gorm.md` |
| `dep_redis` | `redis/go-redis/v9` | `recipes/redis.md` |
| `dep_kafka` | `twmb/franz-go` | `recipes/kafka-franz-go.md` |
| `dep_mongo` | `go.mongodb.org/mongo-driver` v1 | `recipes/mongo.md` |
| `dep_mongo2` | `go.mongodb.org/mongo-driver/v2` | **none — the v1 monitor does not compile; ask the user** |
| `dep_sqlx`, `dep_pgx`, `dep_mysql`, `dep_kafka-sarama`, `dep_amqp`, `dep_elastic` | — | **none — ask the user** |

## Phase 1 — Pick a ref and resolve it

Read `references/versions.md`. In short:

| service `go` directive | ref |
| --- | --- |
| `>= 1.26.10` | `@main` |
| `1.23` – `1.26.9` | `@go-1.23` |
| `< 1.23` | unsupported — recommend upgrading the `go` directive |

Resolve before editing `go.mod`, so nothing changes if the module does not fit:

```bash
go mod download -json github.com/LinPr/go-bootstrap/otel@<ref> | grep -E '"(Version|Dir|Error)"'
```

Gate: this prints a `Dir` and no `Error`. Record the resolved `Version`; that is the
pseudo-version to pin. If it reports `requires go >= ...`, you picked the wrong ref —
go back to the table. Do not answer by raising the service's Go version.

Then add the modules to `go.mod` and confirm their real API. `go mod download` above
only populated the module cache; nothing in the service can import the package until
it is required, and `go doc` fails on an unrequired module:

```bash
go get github.com/LinPr/go-bootstrap/otel@<resolved pseudo-version>
go get github.com/LinPr/go-bootstrap/http@<resolved pseudo-version>   # only if Phase 2 will use it
go mod tidy
go doc github.com/LinPr/go-bootstrap/otel          # now it answers
```

Gate: `go doc` prints the package. If it still says
`no required module provides package`, the `go get` used a ref instead of the pinned
pseudo-version, or ran in the wrong module.

Also pin the upstream instrumentation the recipes use, because their newest releases
require Go 1.26:

| Service ref | `otelgin`, `otelgrpc`, `otelhttp` | `otelmongo` |
| --- | --- | --- |
| `@main` | `v0.72.0` | `v0.72.0` |
| `@go-1.23` | `v0.63.0` | `v0.63.0` |

The third-party client instrumentation has its own versions; take them from
`references/versions.md`, and always confirm with `go doc` after `go get`.

## Phase 2 — Signals, libraries, plan, then stop

Ask the user which signals they want. Do not assume "all three":

- **logs** — the cheapest win, and the one that makes a trace useful. Default yes.
- **traces** — needs a collector or backend. Default yes if they have one.
- **metrics** — needs a scrape endpoint or push target. Default yes only if asked for.

A service that only wants logs is a valid, finished integration. Record the answer in
the plan and make the wrapper reflect it (`Log.Enable`, `Trace.Enable`,
`Metric.Enable`), so the disabled signals are off on purpose rather than zero-valued.
The conformance report must then state which signals were out of scope — otherwise
every missing metric looks like a defect.

Then write the plan to **`otel-report/integration-plan.md`** and wait for
confirmation. Writing it to a file rather than leaving it in the conversation is what
makes Phase 8 cheap: the report's scope and library table are already decided here, so
they are copied instead of reconstructed from memory. It must state:

- which signals are enabled, and which exporter each uses
- which modules will be added, with the exact pseudo-versions
- **the third-party library table**: library, version, recipe available yes/no, and
  the decision (instrument / skip / ask again later)
- whether the service has a collector endpoint
- every file that will change, and every config key that will be added
- the ctx-propagation changes this will require (which functions gain a `ctx` first
  parameter, and which `context.Background()` call sites disappear)
- what the operator must supply (endpoint, headers, `/metrics` exposure)
- what is explicitly out of scope

Gate: `otel-report/integration-plan.md` exists and the user has approved it. Creating
the file is part of the plan; do not start Phase 3 before the approval.

For a first integration, prefer `stdout` exporters for everything. Switching to
`http`/`grpc` is Phase 6, after the wiring is proven.

## Phase 3 — Configure and initialize, without a wrapper

**Do not generate an `internal/observability` package with `func Init(ctx) (func() error, error)`.**
That layer is a wrapper this skill used to recommend and it is not what a service
should have: it hides the mapping from the service's configuration to the SDK struct,
and it gives the service a second config schema to keep in sync. The service calls
`bsotel.NewOtelProviders` directly, once, from `main`.

Before writing the mapping, read `references/config.md`'s "Merge semantics". Three
behaviours there silently produce wrong code: `bool` fields such as `Enable` are
assigned directly, the numeric fields treat zero as "keep the default", and an empty
`ServiceName` falls back to `go-bootstrap` instead of failing.

### Parse straight into `bsotel.Config` does not work

`Config`, `LogConfig`, `TraceConfig` and `MetricConfig` carry **no yaml or json
tags**, so decoding a file into the SDK struct leaves `service_name`,
`sampling_ratio`, `interval_seconds` and every other multi-word field at its zero
value, with no error. Verified: a YAML file decoded into `bsotel.Config` kept
`service.name = "go-bootstrap"` and `sampling_ratio = 0`.

So the service owns a small config struct with explicit tags, and maps it across.
`example/otel/config.go` is the reference implementation; copy its shape rather than
inventing another one:

```go
type Config struct {
    Observability ObservabilityConfig `yaml:"observability"`
}

func (c *Config) toOtel() *bsotel.Config {
    cfg := bsotel.DefaultConfig()          // never bsotel.Config{}
    cfg.ServiceName = c.Observability.ServiceName
    cfg.Trace.Enable = c.Observability.Trace.Enable
    ...
    return cfg
}
```

The YAML/TOML library is the service's choice — match whatever it already uses
(`gopkg.in/yaml.v3`, `BurntSushi/toml`, viper). The structure is what matters.

### Config lives at the top level

The observability block is a **sibling** of the service's other sections, not nested
inside one of them:

```yaml
observability:
  service_name: vnet-bff
  service_version: 1.0.0
  trace:
    enable: true
    exporter: http                          # stdout | http | grpc
    remote_addr: http://127.0.0.1:4318/v1/traces
    headers:
      Authorization: Basic <token>
    pretty: true
    sampling_ratio: 1.0
  metric:
    enable: true
    exporter: http                          # stdout | http | grpc
    remote_addr: http://127.0.0.1:4318/v1/metrics
    interval_seconds: 30
    enable_runtime_metrics: true
    cardinality_limit: 2000
  log:
    enable: true
    logger: slog                            # slog | zap
    exporter: http                          # stdout | http | grpc | file | file_json | file_otlp_json
    level: debug
    pretty: false
    attribute_count_limit: 128
    rotate:                                 # file exporters only
      filename: ./logs/vnet-bff.log
      max_mb: 1024
      max_day: 1
      max_backups: 1
      local_time: true
      compress: true
```

Rules for the schema:

- top-level `observability:`; do not bury it under `server:` or `app:`
- one `enable` per signal, so a declined signal is off on purpose (Phase 2)
- `exporter` is validated at load time against the values in `references/config.md`;
  an unknown string otherwise fails with a generic unsupported-exporter message from
  deep inside initialization
- `service_name` is validated as non-empty, because an empty one becomes
  `go-bootstrap` silently
- HTTP exporters take a full signal URL, gRPC ones take `host:port`; both are
  insecure
- `logger` is constrained to `slog` or `zap`; `logrus` and `logr` are accepted by the
  SDK and install nothing

### Wire it into `main`

```go
cfg, err := loadConfig(path)        // the service's own loader, with validation
if err != nil {
    return fmt.Errorf("config: %w", err)
}
if _, err := bsotel.NewOtelProviders(cfg.toOtel()); err != nil {
    return fmt.Errorf("initialize otel: %w", err)
}
defer func() {
    ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()
    if err := bsotel.ShutdownOtelProvider(ctx); err != nil {
        fmt.Fprintf(os.Stderr, "observability shutdown: %v\n", err)  // slog is gone here
    }
}()
```

Call it exactly once, before the server starts, and defer the shutdown before
anything else so it runs last. Report startup and shutdown failures on `os.Stderr`: a
failure printed after the slog handler stopped goes nowhere.

Gate: `go build ./...` passes, and the service starts with values read from the file —
change `service_name` in the config and confirm the exported resource reflects it.

## Phase 4 — Route logs into OTel

Only `slog` and `zap` are implemented. Read `recipes/logging.md`.

- `slog` → `Log.Logger = bsotel.LoggerTypeSlog`. This sets `slog.SetDefault`.
- `zap` → `Log.Logger = bsotel.LoggerTypeZap`. This calls `zap.ReplaceGlobals`.
- `logrus` / `logr` → **refuse**. They are accepted by the config without error but
  install nothing, so logs silently never reach OTel. Tell the user and offer either
  a bridge written by the team, or migrating the call sites.

Regardless of the bridge, `Log.Level` accepts only `debug`, `info`, `warn`, `error`;
anything else fails initialization.

For trace correlation, use `slog.InfoContext(ctx, ...)`. The `ctx` variant is what
lets the handler pick up the span context; `slog.Info(...)` cannot, no matter how the
handler is configured.

Gate: capture one real run and let `scripts/verify_trace.py` assert it, rather than
reading the output by eye:

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
python3 scripts/verify_trace.py /tmp/otel-run.log --require-log
```

It exits non-zero when no record carries a non-zero trace id, which is exactly the
failure this gate is meant to catch.

## Phase 5 — Instrument the boundaries

Load exactly the recipes that match Phase 0 **and** the approved library table:

| Detected | Recipe |
| --- | --- |
| `net/http` server or client | `recipes/net-http.md` |
| gin | `recipes/gin.md` |
| gRPC | `recipes/grpc.md` |
| resty v3 client | `recipes/resty.md` |
| `dep_gorm` imported | `recipes/gorm.md` |
| `dep_redis` imported | `recipes/redis.md` |
| `dep_kafka` imported | `recipes/kafka-franz-go.md` |
| `dep_mongo` imported | `recipes/mongo.md` |

A service usually needs more than one. Do not invent glue between modules: they are
independent, and each only does its own job.

Anything else (`sqlx`, `pgx` raw, `sarama`, `amqp`, Elasticsearch) has no recipe here.
Ask before instrumenting: the honest options are a community contrib package, or a
thin `otel.Tracer` wrapper around the client the team already trusts. In both cases
the report must say the client is instrumented by team-written code, not by this
skill.

Gate: make one real request end to end and let the verifier assert the whole path:

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
python3 scripts/verify_trace.py /tmp/otel-run.log \
  --require-log --require-server-span --require-client-span
```

Exit 0 means a server span and a client span share one trace, the spans are linked to
a parent, and a log record carries that trace id. `shared_server_client_traces=0` is
the signature of an outbound call that dropped the context; the script prints the
hint for it.

## Phase 6 — Switch to a collector

Only after Phase 5 is green:

- `ExporterTypeHTTP` needs a full URL (`http://host:4318/v1/logs`).
- `ExporterTypeGRPC` needs `host:port` (`host:4317`).
- Both are insecure: `https://` is still plaintext. Say this out loud rather than
  implying TLS works.
- Metrics always register a Prometheus reader as well, so either expose `/metrics`
  with `promhttp.Handler()` or tell the user they can ignore it.
- The canonical OTLP environment variables (`OTEL_EXPORTER_OTLP_ENDPOINT`,
  `OTEL_EXPORTER_OTLP_PROTOCOL`, `OTEL_EXPORTER_OTLP_INSECURE`) are what a platform
  team will set. **The modules do not read them**: `NewOtelProviders` takes explicit
  `RemoteAddr`/`Headers` fields, so honour these variables in the service's own
  settings layer if the platform team expects them — that is, read them in `Load`
  and apply them before `ToOtel`. Neither the template nor `example/otel` maps them;
  the example adds a `BS_OTEL_ENDPOINT` override only so `scripts/weaver_check.sh`
  can point it at its OTLP listener. Copying that override into a real service is
  fine; claiming the variables work without wiring them is not.

Gate: telemetry shows up in the collector, and `/metrics` responds if exposed.

**Then re-run the Phase 4 and Phase 5 gates.** Both were proven with the stdout
exporter, and switching the exporter is the one change that can silently break
them: a wrong address drops every record, a `host:port` given to the HTTP exporter
drops it with a connection error, and headers or TLS misconfiguration can return
success while the collector discards the batch. Nothing after this point measures
whether the wiring still works, so the checks have to happen now.

If the collector has no query UI, point the service at the weaver listener from
Phase 8 and read the spans from its JSON. Otherwise, re-run the verifier against a
capture taken with the collector exporter configured:

```bash
python3 scripts/verify_trace.py /tmp/otel-run-collector.log \
  --require-log --require-server-span --require-client-span
```

It reads the same JSON shapes either way, so the assertions are identical to Phase 4
and Phase 5. What changes is only where the records came from.

If the collector has a query UI, use it; if not, point the service at a temporary
`OTEL_EXPORTER_OTLP_*`-speaking receiver (the weaver listener from Phase 8 works)
and read the spans there.

Gate: the same assertions that passed in Phase 4 and Phase 5 still pass with the
collector exporter.

## Phase 7 — Build and vet

Run, in the service module:

```bash
go build ./...
go vet ./...
go test ./...          # if the service has tests
go test -race ./...    # for services with concurrent handlers
```

Gate: all green. Phase 8 measures behaviour, so it cannot substitute for this.

## Phase 8 — Conformance check with weaver

`weaver` (OpenTelemetry's semantic-convention toolchain) listens as an OTLP receiver,
compares every span, metric and log it receives against the semantic conventions
registry, and reports each deviation. This is the measurement phase: run it, then
write the report.

### Install weaver

Use the musl static build. The glibc build needs a newer libc than most workstations
have and fails with `GLIBC_2.39 not found`.

```bash
VERSION=0.28.0
curl -fsSL -o /tmp/weaver.tar.xz \
  "https://github.com/open-telemetry/weaver/releases/download/v${VERSION}/weaver-x86_64-unknown-linux-musl.tar.xz"
tar -xJf /tmp/weaver.tar.xz -C /tmp
mkdir -p ~/.local/bin
install -m 0755 "/tmp/weaver-x86_64-unknown-linux-musl/weaver" ~/.local/bin/weaver
weaver --version
```

The archive is `.tar.xz`, not `.tar.gz`, and it unpacks into a directory named after
the target triple, so the binary is not at `/tmp/weaver`. Verified against the v0.28.0
release assets.

Do not install into `/tmp` and leave it there: `/tmp` is cleaned and the binary
disappears mid-run.

### Run the check

`scripts/weaver_check.sh` does the whole sequence — start weaver, wait for readiness,
run the service against it, stop, convert to Markdown:

```bash
bash scripts/weaver_check.sh -c '<command that starts the service>' -o ./otel-report
```

It exports `BS_OTEL_ENDPOINT`, `OTEL_EXPORTER_OTLP_ENDPOINT`,
`OTEL_EXPORTER_OTLP_PROTOCOL=grpc` and `OTEL_EXPORTER_OTLP_INSECURE=true` to the
service. The service has to read at least one of them — `example/otel` reads
`BS_OTEL_ENDPOINT` and switches all three signals to gRPC; a config-driven service
that reads none will keep the exporters from its file, export to stdout, and the
harness will (correctly) report that it measured nothing. Pass `-d` to change the
inactivity timeout, `-p` to move the OTLP port (the admin port follows at `-p + 3`).

Exit status: `0` report produced, `1` the harness failed **or the service exited
non-zero or emitted no telemetry**, `2` violations found and the report still exists.
Treat `2` as data, not as failure — a service that is not yet conformant still gets a
report. Treat `1` as "the measurement did not happen": weaver renders zero telemetry
as "No findings", which is why the script checks the entity count before trusting the
report.

If the script cannot be used (the service needs a database, several processes, or a
container), run the pieces by hand:

```bash
weaver registry live-check --otlp-grpc-port 14317 --admin-port 14320 \
  --inactivity-timeout 30 --format json --no-stream --output ./otel-report
# in another terminal, run the service with the OTLP endpoint pointing at 14317
curl -X POST http://127.0.0.1:14320/stop
python3 scripts/conformance_report.py ./otel-report/live_check.json \
  -o ./otel-report/otel-conformance-report.md
```

Notes that cost time if rediscovered:

- The default registry is cloned from GitHub on first use and takes ~30–40 s. A slow
  start is not a hang.
- `weaver` exits non-zero when any finding is a `violation`; `--fail-on none` makes it
  report-only. The script handles this so the report is always written.
- The raw `live_check.json` is large (hundreds of KB — 849 KB for the example service).
  Keep it next to the Markdown report so the findings can be re-grouped later.
- Most advisories hang off a metric's `data_points`, not off the entity. Any tool that
  walks the JSON has to descend into `data_points[].attributes` too, or it silently
  reports a fraction of the findings. `scripts/conformance_report.py` does this and its
  group totals match `statistics.total_advisories`.
- A metric the registry does not know is reported as `missing_metric` ("Metric does not
  exist in the registry"), not as "missing required metric". Custom metrics hit this by
  design; they are not defects.

### Write the report

Start from `templates/otel_conformance_report.md.tmpl`, then append the generated
findings. `scripts/conformance_report.py` produces the findings half from the JSON; the
template covers the scope, versions and triage that a script cannot know.

Fill in by hand:

- which signals and clients were **in scope** (from Phase 2), so an out-of-scope
  signal is not read as a defect
- the **library table**: every third-party client, its version, and whether it was
  instrumented by this skill, by team code, or left alone
- the exact module versions added, and the Go version the integration was built and
  validated on
- the ctx-propagation changes, including any `context.Background()` left on purpose
- for each finding group: fix now, defer, or accept with a reason

Do not delete findings you disagree with. If the team deliberately uses a name the
registry does not know, say "custom attribute, intentional" against it — the next
person needs to see the disagreement, not a clean-looking report.

Report location: `./otel-report/otel-conformance-report.md` in the service, so it
lives with the code and can be regenerated.

Gate: the report exists, and the user has read the finding groups. Because the
integration is unlikely to be fully conformant on the first pass, the final step is
always to hand over the list of deferred findings — the next phase is the user's
decision, not yours.

## Final hand-off

Report:

- modules and exact versions added, and the Go version validated against
- files changed
- config keys and environment variables added
- which signals are enabled, with which exporter, and which were declined in Phase 2
- third-party clients: version, instrumented or not, and why
- the ctx-propagation changes made, and any `context.Background()` left on purpose
- the conformance report path, plus the three or four finding groups that matter most
- anything the collector or platform team must confirm
- any place where the installed API differed from this skill

## References

| File | Read it when |
| --- | --- |
| `references/context.md` | before Phase 5 — ctx conventions per layer, and the greps that prove them |
| `references/versions.md` | choosing a ref, or the Go version check failed |
| `references/config.md` | before Phase 3 — merge semantics, defaults, exporter/rotate fields |
| `references/capability-matrix.md` | the service is on Go 1.23–1.26.9 |
| `references/pitfalls.md` | before finishing; these are failure modes seen in practice |
| `references/api-surface.md` | offline fallback when `go doc` is unavailable |
| `templates/otel_config.go.tmpl` | Phase 3 — the service-side config struct and its mapping |
| `templates/otel_config_test.go.tmpl` | Phase 3 — asserts the file values actually arrive |
| `templates/otel_conformance_report.md.tmpl` | Phase 8 — the report skeleton |
| `scripts/detect.sh` | Phase 0 |
| `scripts/weaver_check.sh` | Phase 8 — start weaver, run the service, produce the report |
| `scripts/conformance_report.py` | Phase 8 — regenerate the Markdown from `live_check.json` |
| `example/otel` in the repository | you want the reference end state: a `config.yaml`, net/http, gRPC and the four data-store clients in one runnable service |
