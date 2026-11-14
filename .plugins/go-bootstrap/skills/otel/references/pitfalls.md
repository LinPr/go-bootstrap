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

## 4. Picking `@main` for a pre-1.26 service

Either the build fails with `requires go >= 1.26.10`, or with `GOTOOLCHAIN=auto` Go
downloads a newer toolchain and rewrites the service's `go` directive. Use `@go-1.23`
for 1.23–1.25 instead.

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
releases require Go 1.26, so on a 1.23–1.25 service a bare `go get` fails with
`requires go >= 1.26.0`. Pin them to the versions this repository tests against
(v0.63.0 for `@go-1.23`, v0.72.0 for `@main`). Do not accept the toolchain upgrade
that `go get` offers.

## 14. `resty.NewSlogLogger` does not exist on `go-1.23`

`resty/custom_logger.go` is on `main` only. Generating `bsresty.NewSlogLogger()` for a
service pinned to `@go-1.23` produces code that will not compile. Check
`references/capability-matrix.md`.
