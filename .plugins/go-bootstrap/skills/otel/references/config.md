# Configuration reference

`bsotel.DefaultConfig()` returns a fully populated `*Config`. Start from it and
override fields. Never construct `Config{}`: every `Enable` field and every `bool`
field is assigned directly rather than defaulted, so a zero value turns telemetry off.

## Merge semantics

`NewOtelProviders` merges the caller's config over a fresh `DefaultConfig()`:

| Kind | Behaviour |
| --- | --- |
| `bool` fields (`Enable`, `Pretty`, `LocalTime`, `Compress`, `EnableRuntimeMetrics`) | assigned directly, so `false` always wins |
| `string`, `int`, `Exporter`, `Logger`, `SamplingRatio`, `IntervalSeconds`, `CardinalityLimit` | `cmp.Or` — an empty/zero value keeps the default |
| `Headers` | merged key-wise into the defaults |
| `ResourceAttributes` | replaced wholesale by the caller's slice (`slices.Clone`) |

Three consequences that bite silently:

1. **To disable a signal, set `Enable: false` explicitly.** Leaving it at the zero
   value of a `Config{}` disables it by accident; leaving the default enables it.
2. **Zero cannot mean "off" for the `cmp.Or` fields.** Setting `IntervalSeconds: 0` or
   `SamplingRatio: 0` keeps the default (30s, 1.0) instead of taking effect. There is
   no way to express "export every 0 seconds" through this config.
3. **`ServiceName` and `ServiceVersion` fall back to `"go-bootstrap"` / `"0.0.0"`
   when empty**, with no error. A service that forgot to load its own name starts fine
   and reports every signal under `service.name=go-bootstrap`, where it looks like the
   SDK's own telemetry rather than the service's. The settings' `Validate()` rejects
   an empty name for this reason.

### Resource attributes and precedence

`ResourceAttributes` is cloned, not merged: whatever the caller passes is the complete
list. It is not combined with `DefaultConfig()`'s (empty) list or with
`OTEL_RESOURCE_ATTRIBUTES`.

Precedence inside `createResource`, highest first:

1. `Config.ServiceName` / `Config.ServiceVersion` (applied last, so they win)
2. `Config.ResourceAttributes` — duplicates within the slice: **last one wins**
3. `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_SERVICE_NAME` and the other `OTEL_*` resource
   variables read by `resource.WithFromEnv()`

Verified: with `OTEL_SERVICE_NAME=svc-from-env` and `cfg.ServiceName =
"svc-from-config"`, the exported resource carries `service.name=svc-from-config`; with
`OTEL_RESOURCE_ATTRIBUTES=team=from-env` and a config entry for `team`, the config
value wins.

Note that `OTEL_RESOURCE_ATTRIBUTES` **does** work, even though the OTLP exporter
settings do not read `OTEL_EXPORTER_OTLP_*` — the resource path uses the SDK's
`WithFromEnv`, while the exporter addresses come only from `RemoteAddr`.

## Defaults

```go
ServiceName:        "go-bootstrap"
ServiceVersion:     "0.0.0"
ResourceAttributes: []AttributekeyValue{}
Log:    Enable true, Exporter stdout, Logger slog, Level "info", Pretty true,
        AttributeCountLimit 128, Rotate{Filename "", MaxMB 1024, MaxDay 1,
        MaxBackups 7, LocalTime true, Compress true}
Trace:  Enable true, Exporter stdout, Pretty true, SamplingRatio 1.0
Metric: Enable true, Exporter stdout, Pretty true, IntervalSeconds 30,
        EnableRuntimeMetrics true, CardinalityLimit 2000
```

## Exporter types

| Constant | Value | Valid for | Writes |
| --- | --- | --- | --- |
| `ExporterTypeStdout` | `stdout` | log, trace, metric | human-readable stdout |
| `ExporterTypeFile` | `file` | log only | OTLP JSON envelope |
| `ExporterTypeFileOtlpJson` | `file_otlp_json` | log only | same as `file` |
| `ExporterTypeFileJson` | `file_json` | log only | one flat JSON object per line |
| `ExporterTypeHTTP` | `http` | log, trace, metric | OTLP/HTTP |
| `ExporterTypeGRPC` | `grpc` | log, trace, metric | OTLP/gRPC |

File exporters for metrics are rejected. Trace has no file exporter at all.

## Address formats

| Exporter | `RemoteAddr` form | Example |
| --- | --- | --- |
| `http` | full URL including path | `http://collector:4318/v1/logs` |
| `grpc` | `host:port` | `collector:4317` |
| `stdout`, `file*` | unused | — |

Every OTLP exporter is created with `WithInsecure()`. An `https://` address is still
plaintext. Terminate TLS in a collector or sidecar.

## Log settings

| Field | Type | Notes |
| --- | --- | --- |
| `Enable` | bool | direct assignment |
| `Exporter` | `ExporterType` | see table above |
| `Logger` | `LoggerType` | only `slog` and `zap` do anything |
| `Level` | string | `debug`, `info`, `warn`, `error`; anything else is an error |
| `RemoteAddr` | string | see address formats |
| `Headers` | map | merged into defaults |
| `Pretty` | bool | pretty stdout output, and JSON-encodes composite slog attributes |
| `Rotate` | `Rotate` | file exporter only |
| `AttributeCountLimit` | int | max attributes per record; default 128 |

`LoggerTypeLogrus` and `LoggerTypeLogr` are accepted but install nothing. A value
outside the four constants fails with `unsupported logger type`.

## Rotate (file exporter)

| Field | Meaning |
| --- | --- |
| `Filename` | target path. Empty, `stdout`, or `/dev/stdout` writes to stdout |
| `MaxMB` | size before rotation |
| `MaxDay` | retention in days |
| `MaxBackups` | number of rotated files kept |
| `LocalTime` | timestamps in rotated filenames use local time |
| `Compress` | gzip rotated files |

Rotation is done by lumberjack. `Pretty` does not indent file output.

## Trace settings

| Field | Type | Notes |
| --- | --- | --- |
| `Enable` | bool | direct assignment |
| `Exporter` | `ExporterType` | `stdout`, `http`, `grpc` |
| `SamplingRatio` | float64 | 0.0–1.0, parent-based |
| `Pretty` | bool | stdout only |

## Metric settings

| Field | Type | Notes |
| --- | --- | --- |
| `Enable` | bool | direct assignment |
| `Exporter` | `ExporterType` | `stdout`, `http`, `grpc` |
| `IntervalSeconds` | int | periodic reader interval |
| `EnableRuntimeMetrics` | bool | Go runtime metrics |
| `CardinalityLimit` | int | max label combinations per instrument |

A Prometheus reader is registered in addition to the configured exporter **whenever
`Enable` is true**. It has no switch of its own: `Enable: false` is the only way to
avoid registering it, and no `Exporter` value removes it. It is built with
`otlptranslator.NoTranslation` so metric names are exported verbatim.

That reader is **not** a requirement to serve `/metrics`. Metrics are delivered by
the configured exporter, so a service with no scrape endpoint simply never reads the
registry, and registering it changes nothing visible. Only a service that already
serves Prometheus metrics has a handler to point at it.

Instrument names stay verbatim (`go.memory.used`) inside the registry; they are only
escaped to underscores at scrape time unless the client negotiates UTF-8, which
Prometheus 3.x does by default. `promhttp.HandlerOpts` cannot change that per handler
— it is driven by the `escaping=` parameter of the request's `Accept` / `Content-Type`.

Initialization also calls `client_prometheus.Unregister` on
`collectors.NewGoCollector()` and `collectors.NewProcessCollector(...)` — inside the
same `Enable`-gated function, so it runs only when metrics are on. `client_golang`
registers those lazily on the first gather, so without the unregistration `/metrics`
would expose `go_memstats_*` and `process_*` beside the OTel runtime metrics
(`go.memory.used`, `go.goroutine.count`, …). Do not remove those calls — the duplicate
metrics come back silently.

## Resource attributes

Merged after `resource.WithFromEnv()` and `service.name`/`service.version`, so values
configured here win. Values pass through `kv.FromNameValue`, which maps `bool`, integer
and float types to typed attributes, `uint`/`uint64` to decimal strings, and everything
else through `fmt.Sprint`.

**Resource attributes must be constant and low-cardinality.** The resource describes the
process — service name, version, deployment environment, region — and is emitted once
per export batch, so backends routinely index it as an entity. Anything that varies per
request (request id, user id, tenant id, trace id, baggage members) belongs on the
**log record**, not here: as a resource attribute it would make the resource unique per
batch, and an indexing backend would grow one entity per request. `slogbaggage` already
puts its members where they belong via `record.AddAttrs`; do not relocate them.

```go
cfg := bsotel.DefaultConfig()
cfg.ServiceName = "orders-api"
cfg.ServiceVersion = buildinfo.Version
cfg.ResourceAttributes = []bsotel.AttributekeyValue{
    {Key: "deployment.environment", Value: os.Getenv("ENV")},
}
cfg.Log.Exporter = bsotel.ExporterTypeHTTP
cfg.Log.RemoteAddr = "http://collector:4318/v1/logs"
cfg.Log.Logger = bsotel.LoggerTypeSlog
```

## Shutdown

`Shutdown` force-flushes and shuts down logs, traces, then metrics, joining errors.
Pass a context with a deadline; in-flight batch exports need time to finish.

```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
_ = bsotel.ShutdownOtelProvider(ctx)
```
