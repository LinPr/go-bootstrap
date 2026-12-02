# Pitfalls

Each of these produces a wrong result without an obvious error. Check them before
declaring an integration done.

## 1. Zero-value `Config` disables everything

```go
// Wrong: Enable is false for every signal, so nothing is exported.
cfg := &bsotel.Config{ServiceName: "api"}

// Right
cfg := bsotel.DefaultConfig()
cfg.ServiceName = "api"
```

`NewOtelProviders` copies `bool` fields directly instead of defaulting them. There is
no error and no warning; the service simply emits nothing.

## 2. `logrus` and `logr` are silent no-ops

`LoggerTypeLogrus` and `LoggerTypeLogr` are accepted by `setupLoggerBridge` and install
nothing. Logs keep going to the original destination and never reach OTel. If the
service uses logrus or logr, refuse the shortcut and say why.

## 3. `@latest` is not the newest code

Tags lag the branch. Resolve a branch ref and pin the pseudo-version. See
`versions.md`.

## 4. Picking `@main` for a pre-1.26.10 service

Either the build fails with `requires go >= 1.26.10`, or with `GOTOOLCHAIN=auto` Go
downloads a newer toolchain and rewrites the service's `go` directive. Use `@go-1.23`
for 1.23–1.26.9 instead.

## 5. TLS is off on every OTLP exporter

`WithInsecure()` is hard-coded. An `https://` endpoint still sends plaintext on the
wire. Do not describe the setup as encrypted. Terminate TLS in a collector or sidecar.

## 6. HTTP vs gRPC address formats

- `ExporterTypeHTTP` needs a full URL with the signal path:
  `http://host:4318/v1/logs`, `/v1/traces`, `/v1/metrics`.
- `ExporterTypeGRPC` needs `host:port`: `host:4317`.

Mixing them yields connection errors that look like collector problems.

## 7. Metrics always register a Prometheus reader

Even when `Metric.Exporter` is `stdout` or `grpc`, a Prometheus reader is added. Either
serve `/metrics` with `promhttp.Handler()` or tell the operator it is unused. Metric
names are exported verbatim because the exporter is built with
`otlptranslator.NoTranslation`.

Scraped names still look underscore-escaped unless the client negotiates UTF-8:
escaping is chosen per request from the `escaping=` parameter of `Accept` /
`Content-Type`. Prometheus 3.x sends `allow-utf-8` and gets `go.memory.used`; 2.x gets
`go_memory_used`. There is no `promhttp.HandlerOpts` knob for it, so do not promise
dotted names to an operator on a 2.x scrape path.

Initialization unregisters `collectors.NewGoCollector()` and
`collectors.NewProcessCollector(...)` from the default registry, because
`client_golang` otherwise adds `go_memstats_*` / `process_*` on the first gather and
`/metrics` shows them next to the OTel runtime metrics. Those two `Unregister` calls
are load-bearing; deleting them silently reintroduces the duplicate series.

## 8. `GOSUMDB=off` blocks toolchain downloads

On machines with `GOSUMDB=off`, an automatic toolchain download fails:

```
verifying module: checksum database disabled by GOSUMDB=off
```

Prefer a locally installed Go matching the module. If a download is unavoidable, pass
`GOSUMDB=sum.golang.org` for that command only.

## 9. Package names collide with upstream

`otel`, `http`, `grpc`, `gin` and `resty` are all upstream package names. Import them
unaliased and the compiler picks the wrong one, or the file needs a rename later.
Always use the `bs*` aliases.

## 10. `file_json` vs `file`

`ExporterTypeFile` and `ExporterTypeFileOtlpJson` both write an OTLP JSON envelope.
`ExporterTypeFileJson` writes one flat JSON object per line with attributes inlined.
Log pipelines built for one break on the other. Ask which the downstream consumer
expects.

## 11. Shutdown needs a real deadline

`Shutdown` force-flushes batched logs, traces and metrics. `context.Background()`
works but can block indefinitely against an unreachable collector. Use a timeout.

## 12. Don't upgrade the service's Go version to make the module fit

The branch split exists precisely to avoid that. If `@go-1.23` does not cover the
service, report the gap instead of moving the service forward.

## 13. Upstream instrumentation versions also need pinning

`otelgin`, `otelgrpc` and `otelhttp` are not part of this repository. Their current
releases require Go 1.26, so on a 1.23–1.26.9 service a bare `go get` fails with
`requires go >= 1.26.0`. Pin them to the versions this repository tests against
(v0.63.0 for `@go-1.23`, v0.72.0 for `@main`). Do not accept the toolchain upgrade
that `go get` offers.

## 14. `resty.NewSlogLogger` does not exist on `go-1.23`

`resty/custom_logger.go` is on `main` only. Generating `bsresty.NewSlogLogger()` for a
service pinned to `@go-1.23` produces code that will not compile. Check
`references/capability-matrix.md`.

## 15. `context.Background()` inside a request breaks the trace silently

The span is still created, still exported, and looks fine on its own — it just starts a
new trace, so the request cannot be followed across hops. `slog.Info` instead of
`slog.InfoContext` has the same effect on logs: no `trace_id` field, no error.

Grep for `context.Background` and `context.TODO` in every package below `main` before
finishing. Legitimate uses are shutdown paths only, and those should be
`context.WithoutCancel(ctx)` plus a timeout.

## 16. gorm spans need `WithContext(ctx)` per call

`otelgorm` reads the context off `tx.Statement.Context`. A query issued as
`db.First(&o, id)` without `WithContext` produces an unparented span. Adding the context
at handle construction (`gorm.Open(..., &gorm.Config{Context: ...})` or a
`Session(&gorm.Session{Context: ctx})` kept in a struct) is worse: every request then
inherits one request's context, and traces attach to the wrong caller.

## 17. A gorm `Session{}` or a stored handle hides the context

Same failure as above from the other direction. Store the plain `*gorm.DB` and attach
`WithContext(ctx)` at each call site.

## 18. Kafka consumers need a subscription, not just hooks

`PollFetches` blocking until its deadline with no spans looks like broken
instrumentation. It is client configuration: the client needs
`kgo.ConsumeTopics(...)` (or `ConsumePartitions`) and, for a group with no committed
offset, `kgo.ConsumeResetOffset(...)`. The instrumented client is fine; it just has no
partition assigned.

## 19. Per-record Kafka work must use `record.Context`

`PollFetches(ctx)` takes the consumer loop context. Using that context for the handler
starts a new trace per message and loses the producer→consumer link — which is the only
reason to instrument Kafka at all. `record.Context` carries the extracted parent.

## 20. `otelmongo` is mongo-driver v1 only

The v1 event API was replaced in driver v2 and the monitor does not compile against it.
`detect.sh` reports the module path; a `/v2` suffix means stop and ask, not swap in an
older driver.

## 21. `redisotel` must track the client's version

The instrumentation module carries the client's major version (`redisotel/v9`). Pin it
to whatever `go-redis` the service already uses; picking a different release train
mismatches the internal hook interface.

## 22. `otelgorm` emits metrics even when metrics were declined

It pulls in `otelsql` and registers `db.client.connections.*` instruments through the
global meter provider. A traces-only or logs-only service must pass
`otelgorm.WithoutMetrics()`, or it emits telemetry the user explicitly did not ask for.

## 23. Fatal errors after shutdown go nowhere

`shutdown()` stops the slog handler. An `slog.Error` printed after it — typically the
"service failed" message in `main` — is dropped, so the process exits with a status and
no output. Write that one path to `os.Stderr` with `fmt.Fprintf`, or shut down last.

## 24. Weaver needs a warm registry and a real wait

Two failure modes cost time:

- First run clones the semantic-conventions registry from GitHub (~30–40 s). A slow
  start is not a hang, but killing it early produces no report at all.
- Installing weaver into `/tmp` and leaving it there loses the binary when `/tmp` is
  cleaned. Install to `~/.local/bin`.
- The glibc release build requires GLIBC 2.39 and fails on most workstations. Use the
  `x86_64-unknown-linux-musl` asset.

## 25. A non-zero weaver exit is not a broken tool

`weaver registry live-check` exits non-zero when any finding is a `violation`. That is
the normal outcome for a first integration. Use `--fail-on none` (or the exit-code
handling in `scripts/weaver_check.sh`) so the report is written regardless, and treat
exit `2` as "report produced, findings exist".

## 26. Do not add an env-var config channel just to make a harness work

A config-driven service must stay config-driven. Adding `os.Getenv` reads to business
code so `weaver_check.sh` or an e2e test can redirect exporters creates a second,
undocumented way to configure telemetry — and production inherits it silently, which
is exactly the kind of hidden switch an on-call engineer cannot find. Point the tool
at a throwaway config file instead (`-config /tmp/otel-weaver.toml`). The only
legitimate env override is one the **user** asked for, wired in their settings layer
and documented. `example/otelconf` and `scripts/weaver_check.sh` both work this way.

## 27. stdout is a debug exporter, not a deployment

The wiring gates parse stdout, so the first pass uses it. That does not mean the
integration is done: a production service pushes to a collector over `http` or `grpc`.
Finish by writing the production exporter config (per-signal URLs for `http`, one
`host:port` for `grpc`) and showing it in the hand-off, keeping the stdout block as a
commented local-development variant. A hand-off that leaves the service exporting to
stdout has shipped a debug build.

## 28. Otelgorm's emitted metric names are not the stable DB conventions

`otelgorm`/`otelsql` emit `go.sql.connections_*`, while the stable conventions use
`db.client.connections.*`. Weaver reports them as `missing_metric` by design. That is
the measurement being correct, not a defect; do not "fix" it by renaming instruments
the library owns. Record it as an accepted finding tied to the library version.
