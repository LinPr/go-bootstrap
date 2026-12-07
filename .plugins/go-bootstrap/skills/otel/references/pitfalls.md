# Pitfalls — the pre-hand-off checklist

Each line is a failure that produces a wrong result **without an error**. Walk the
list before the hand-off; the detail lives where the link points, so this file only
has to be read once per integration.

## Configuration and startup

- [ ] **Started from `DefaultConfig()`, not `Config{}`** — a zero `Config` has every
  `Enable: false` and exports nothing. → `config.md` "Merge semantics"
- [ ] **`service_name` is validated non-empty** — empty silently becomes
  `go-bootstrap`. → `config.md` "Merge semantics"
- [ ] **Zero numerics are not "off"** — `sampling_ratio: 0` keeps 1.0. → `config.md`
- [ ] **No new env read anywhere** — a harness gets a throwaway config file instead.
  → SKILL.md hard rule 9
- [ ] **Imports are aliased** (`bsotel`, `bshttp`, ...). → SKILL.md hard rule 5
- [ ] **Shutdown has a deadline**, and the fatal-error path after it writes to
  `os.Stderr` — slog writes nowhere after shutdown. → SKILL.md Phase 3

## Versions

- [ ] **No `@latest`, no branch name in `go.mod`** — pseudo-versions only. → `versions.md`
- [ ] **The ref matches the `go` directive**, and `go get` did not raise it. → `versions.md`
- [ ] **Instrumentation versions came from the service first** — `pick_version.sh`
  reported `service` or `compatible`, or the fallback pin's upgrade is in the plan's
  risks; the client library's version in `go.mod` did not move. → `versions.md`
- [ ] **No `bsresty.NewSlogLogger` on `@go-1.23`** — it does not exist there.
  → `capability-matrix.md`
- [ ] **`GOSUMDB=off` blocks toolchain downloads** with `checksum database disabled`.
  Prefer a local Go that matches; if a download is unavoidable, set
  `GOSUMDB=sum.golang.org` for that one command only.

## Logs

- [ ] **Logger is `slog`** — `logrus`/`logr` are accepted and install nothing.
  → `recipes/logging.md`
- [ ] **Request paths use `slog.XxxContext(ctx, ...)`** — `slog.Info` carries no trace
  id. → `migration.md`
- [ ] **`InitLogging()` runs after `NewOtelProviders`** — wrapping first is replaced by
  the bridge's own `SetDefault`. → `migration.md` "Request headers in logs"
- [ ] **Baggage members actually reach baggage** — `net/http` has no promoting
  middleware; the service does it. → `migration.md`
- [ ] **`file` vs `file_json`** — `file`/`file_otlp_json` write an OTLP envelope,
  `file_json` one flat object per line. Pipelines built for one break on the other;
  ask what the downstream consumer parses. → `config.md` "Exporter types"

## Traces and context

- [ ] **No `context.Background()`/`TODO()` below `main`** except shutdown paths.
  → `context.md` "The grep"
- [ ] **gorm gets `WithContext(ctx)` per call**, never a stored `Session{Context}`.
  → `context.md` "gorm"
- [ ] **gorm's plugin has `WithoutMetrics()`** unless the user wants the
  `go.sql.connections_*` gauges, and did not raise gorm (v0.1.15+ does on gorm 1.25).
  → `recipes/gorm.md`
- [ ] **No third-party wrapper was chosen** where the library publishes its own
  instrumentation or OTel contrib has one. → SKILL.md Phase 0
- [ ] **Kafka per-record work uses `record.Context`**, and the consumer has
  `ConsumeTopics` — otherwise no spans and no producer link. → `recipes/kafka-franz-go.md`
- [ ] **mongo-driver is v1** — `otelmongo` does not compile against v2. → `versions.md`
- [ ] **`redisotel` matches the `go-redis` version exactly.** → `versions.md`
- [ ] **No boundary instrumented twice** on a re-run — double `otelhttp` double-counts,
  a second database plugin doubles callbacks. → SKILL.md Phase 0 "Plan the delta"

## Metrics and export

- [ ] **No client plugin emits metrics the user declined** — check what each
  instrumentation registers on the global meter. → SKILL.md Phase 2 risks
- [ ] **No metric renamed without written approval.** → `migration.md`
- [ ] **The Prometheus reader is accounted for** — registered iff `metric.enable`
  is true; it has no switch of its own; no `/metrics` route was added for a service
  that had none; one owner of `/metrics` where one exists; the `Unregister` calls
  and `NoTranslation` stay. → `config.md` "Metric settings"
- [ ] **HTTP exporter got a full URL, gRPC got `host:port`**, and nobody was told it is
  encrypted. → `config.md` "Address formats"
- [ ] **The service does not ship on stdout** — a production block was written.
  → SKILL.md Phase 6
- [ ] **The Phase 4/5 gates were re-run after the exporter switch.** → SKILL.md Phase 6

## Conformance

- [ ] **weaver exit `2` was treated as data, exit `1` as "not measured".**
  → `conformance.md`
- [ ] **Findings on metrics a third-party library owns are recorded as accepted**,
  not "fixed" by renaming instruments the service does not own. → `conformance.md`
- [ ] **No conformance result was written that was not measured.** → `conformance.md`
