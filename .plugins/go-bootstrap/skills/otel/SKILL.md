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

**A second run is incremental.** `detect.sh` reports `instrumented=` for exactly this
reason: if it lists `otelhttp` or `go-bootstrap`, part of the work is already done.
Read that list before planning and do not re-install what is there — a second
`otelhttp.NewHandler` on the same route double-counts every request, and a second
`slog.SetDefault` replaces the first bridge. The plan's file list must therefore be
"what is missing", not "everything the recipes say".

The same applies to the log migration: `logger=` shows what is still in use. A repo
already on slog has no migration step; a repo on logrus has one. Do not convert call
sites that already use `slog.XxxContext`.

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

**Do not continue to Phase 2 until this gate passes.** Hard rule 4 depends on it:
every API check for the rest of the integration runs `go doc` against the module that
`go get` installed, so skipping this step turns "verify, do not remember" into
"remember". The only alternative is reading the source at the `Dir` from the first
gate, which the rule also allows — but then say so in the hand-off.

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
the plan and make the mapping reflect it (`Log.Enable`, `Trace.Enable`,
`Metric.Enable`), so the disabled signals are off on purpose rather than zero-valued.
The conformance report must then state which signals were out of scope — otherwise
every missing metric looks like a defect.

Also ask, because each answer changes the size of the diff:

- **Which request headers should appear on every log record?** (a request id, a tenant
  id, a correlation id). Do not guess — the name depends on the service's gateway.
  Empty is a valid answer: no request headers are written into logs.
- **Is the service's logging already `slog`?** If it uses logrus, zap or a package
  level logger, the call sites have to be converted to `slog.XxxContext(ctx, ...)` or
  the records never carry a trace id. Count the call sites and put that in the plan;
  it is usually the largest part of the work.
- **Does the service already export Prometheus metrics?** If yes, ask whether the
  existing metric names may change. Renaming to conformant OTel names breaks
  dashboards and alerts, so it needs an explicit yes. When `Metric.Enable` is false,
  touch nothing at all.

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
- **the logging migration**: logger in use, number of call sites to convert, and the
  baggage members chosen above
- **the metrics decision**: which existing instruments stay as Prometheus, which move
  to the meter, and whether any rename was approved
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

### The library does not deserialize: the service does

`bsotel.Config`, `LogConfig`, `TraceConfig` and `MetricConfig` carry **no struct
tags** — by design. The library is not a config loader, so it never sees a file, and
decoding a file into these structs would leave `service_name`, `sampling_ratio`,
`interval_seconds` and every other multi-word field at its zero value with no error.
Measured: a YAML file decoded into `bsotel.Config` kept
`service.name = "go-bootstrap"` and `sampling_ratio = 0`.

So the service owns the schema, decodes the file with **whatever it already uses**,
and maps the result onto `bsotel.Config` field by field.

**Do not prescribe a config library.** Which loader a service uses — viper,
yaml.v3, toml, envconfig, a hand-rolled `flag` + struct, a remote config centre —
is an existing decision of that codebase, and this integration must not change it.
Find the loader already in the repo in Phase 0 and extend that schema, or hand the
values across as parameters when the service has no config file at all. Concretely:

- if `LoadConfig` / `InitConf` / a `conf` package already exists, add an
  `Observability` block to it and map from there
- if the service reads env vars only, map from those; do not add a file
- if there is no configuration layer, take the values as function parameters and
  skip the file entirely
- never add a config dependency to `go.mod` for this integration alone

`example/otelconf` uses `gopkg.in/yaml.v3` only because the example has no other
loader; it is one possible shape, not the required one. Reuse its structure — a
tagged struct of the service's own, a `validate`, then a mechanical mapping — and
nothing else.

**Template and example are two views of the same shape, not two designs.** Use the
template when the service has no `conf` package yet, and the example when it does:

| | `templates/otel_config.go.tmpl` | `example/otelconf` |
| --- | --- | --- |
| purpose | copy into a service that has no config layer | read it to see the whole thing wired |
| input | a `Settings` struct the caller fills | a `config.yaml` + `Load` |
| API | `Validate()`, `ToOtel()`, `InitLogging()` | same names, plus the file loading |
| tags | none — no format assumed | `yaml` tags, because it parses a file |

They deliberately share the method names (`Validate`, `ToOtel`, `InitLogging`) so
code generated from one reads the same as the other. When they disagree, the
template wins for generated code and the example wins for anything file-shaped; say
which one you followed in the hand-off.

Keep the mapping mechanical — one line per field, no defaults invented in it. Every
default belongs in `DefaultConfig()`; a second set of defaults here is how the two
drift apart.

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
    logger: slog                            # slog only — see the rule below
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
- **`logger` is `slog`.** Recommend slog to every service and generate it as the
  default. `zap` compiles and works, but do not offer it as an equal option: a
  service on zap gets `slog` bridging only when its call sites are converted, and
  the two bridges have different caller-attribute behaviour. `logrus` and `logr` are
  accepted by the SDK and install nothing — refuse them outright (Phase 4).

### Wire it into `main`

`templates/otel_config.go.tmpl` is the reference shape: a `Settings` struct the
service fills from its own loader, `Settings.Validate()`, `Settings.ToOtel()` and
`Settings.InitLogging()`. `example/otelconf` is the same flow with the config
file wired in. Use one of them, do not invent a third shape.

```go
settings := loadSettings(path)      // the service's own loader + validation
if err := settings.Validate(); err != nil {
    return fmt.Errorf("config: %w", err)
}
if _, err := bsotel.NewOtelProviders(settings.ToOtel()); err != nil {
    return fmt.Errorf("initialize otel: %w", err)
}
settings.InitLogging()              // the baggage wrapper, after SetDefault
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

**`slog` is the supported bridge.** Generate it for every service, and recommend it
without offering an equivalent alternative. `zap` exists in the library but do not
propose it unless the service already uses zap everywhere and converting the call
sites is out of scope — say so explicitly in the plan when that happens, and note
that its caller attributes differ from the slog bridge.

- `slog` → `Log.Logger = bsotel.LoggerTypeSlog`. This sets `slog.SetDefault`.
- `zap` → `Log.Logger = bsotel.LoggerTypeZap`. `zap.ReplaceGlobals`. Only when the
  service is already on zap.
- `logrus` / `logr` → **refuse**. They are accepted by the config without error but
  install nothing, so logs silently never reach OTel. Offer the team either a bridge
  they own, or migration of the call sites to slog.

Regardless of the bridge, `Log.Level` accepts only `debug`, `info`, `warn`, `error`;
anything else fails initialization.

For trace correlation, use `slog.InfoContext(ctx, ...)`. The `ctx` variant is what
lets the handler pick up the span context; `slog.Info(...)` cannot, no matter how the
handler is configured.

### The call sites are the bulk of the work

Installing the bridge is not enough: a service that keeps logging through
logrus, zap or a package-level `slog.Info` still emits records with **no trace
id**. Converting those call sites to `slog.XxxContext(ctx, ...)` is part of
Phase 4, not an optional extra, and it is usually the largest diff in the
integration. Count it in the Phase 2 plan.

Read `references/migration.md` for the transformation rules, the sweep order, the
`verify_trace.py` gate and the request-header (`slogbaggage`) setup. In one line:
every record gets the request `ctx`, and which headers reach the logs is the
user's answer to the Phase 2 question, not a literal in the code.

Gate: `go build ./...`, then

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
python3 scripts/verify_trace.py /tmp/otel-run.log --require-log
```

It exits non-zero when no record carries a non-zero trace id.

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

### The service's own metrics

Decide per metric what happens, and get the user's approval before renaming
anything: a rename breaks every dashboard and alert that references the old name.
When `Metric.Enable` is false, change nothing at all — the existing Prometheus
instruments, registration and `/metrics` handler stay exactly as they are.

Read `references/migration.md` for the four options (leave as Prometheus, dual
export, move keeping the name, move and rename), the approval checklist, and the
two notes about the always-registered Prometheus reader.

Finally, make one real request end to end and let the verifier assert the path:

```bash
go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
python3 scripts/verify_trace.py /tmp/otel-run.log \
  --require-log --require-server-span --require-client-span
```

Exit 0 means a server span and a client span share one trace, the spans are
linked to a parent, and a log record carries that trace id.
`shared_server_client_traces=0` is the signature of an outbound call that dropped
the context.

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
  and apply them before mapping onto `bsotel.Config`. Neither the template nor
  `example/otelconf` maps them; the example adds a `BS_OTEL_ENDPOINT` override only
  so `scripts/weaver_check.sh` can point it at its OTLP listener. Copying that
  override into a real service is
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
capture taken with the stdout exporter, which is the shape it parses:

```bash
python3 scripts/verify_trace.py /tmp/otel-run.log \
  --require-log --require-server-span --require-client-span
```

**It parses the stdout exporters' JSON, not OTLP.** It looks for the stdouttrace
shape (`SpanContext`, `Parent`, `SpanKind`) and the stdout log record (`TraceID`);
a collector's OTLP/JSON export nests everything under `resourceSpans` →
`scopeSpans` → `spans` with `traceId` in hex, and this script will report
`spans=0`. So when the exporter has moved to the collector, either keep one
throwaway run on the stdout exporter to drive this gate, or read the collector's
own query UI and say in the hand-off that the gate was checked by eye there. Do
not point it at a collector dump and treat the exit code as meaningful.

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

`weaver` is OpenTelemetry's semantic-convention toolchain: it listens as an OTLP
receiver and compares every span, metric and log against the conventions registry.
This is the measurement phase — run it, then write the report.

Read `references/conformance.md` for the install steps (the musl `.tar.xz`, not
the glibc build), the harness invocation, the exit-code meanings, the report
skeleton, and — importantly — what to do when weaver cannot run at all. A
measurement that did not happen must be reported as not run, with the reason.
Never write a clean conformance result you did not measure.

Gate: `./otel-report/otel-conformance-report.md` exists, states honestly whether
weaver ran, and the user has read the finding groups.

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
| `example/server` + `example/client` | the reference end state: a paired HTTP+gRPC server and client, the shared `example/otelconf` schema, and `example/e2e` asserting the traces connect |
