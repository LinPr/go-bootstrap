# Migrating the service's own instrumentation

Installing a bridge is not the integration. A service that keeps logging through
logrus, zap or a package-level `slog.Info` still produces records with **no trace
id**, and that is the whole point of the exercise. This file covers the two
migrations that actually change the service's code: log call sites and metrics.

Read it in Phase 4 (logs) and Phase 5 (metrics). Both are usually the largest
diff in an integration and both need a count in the Phase 2 plan.

## Migrating log calls to `slog.XxxContext`

The transformation is mechanical:

```go
// before
log.Printf("order %s failed: %v", id, err)
logger.WithField("order", id).Error(err)          // logrus
log.Infof("order %s created", id)

// after — ctx is the request context, always the first argument
slog.ErrorContext(ctx, "order failed", "order", id, "error", err)
slog.InfoContext(ctx, "order created", "order", id)
```

Rules for the sweep:

- **every record gets the request `ctx`.** Use the `Context` variants —
  `DebugContext`, `InfoContext`, `WarnContext`, `ErrorContext`. A call with
  `context.Background()` in a request path defeats the migration: it compiles, and
  the record carries trace id zero.
- **keep structured fields, change only the shape.** `WithField("k", v)` becomes an
  attribute pair `"k", v`; do not flatten it into the message string.
- **preserve levels.** `logrus.Warn` → `slog.Warn`, `Error` → `slog.Error`.
  `Log.Level` filters on the OTel severity of the record, so a level that moved
  changes what appears.
- **error values pass as a value**, `"error", err`, not `err.Error()`.
- **do not touch unrelated logging.** If a package genuinely has no request context
  (startup, background workers), keep `slog.Info` there; the gate is about request
  paths, not every call.
- **keep the diff verifiable.** Replace package by package, and run the gate after
  each one. A single sweep across the repo produces a diff nobody reviews.

`scripts/detect.sh` reports which loggers the service imports; that list, minus
slog, is the migration scope. A repo that mixes logrus and slog needs one pass per
logger.

### Gate

1. `go build ./...` — the shapes changed, so this catches call-site mistakes.
2. Capture one real request and assert the record carries a trace id:

   ```bash
   go run ./cmd/api > /tmp/otel-run.log 2>&1     # trigger one request, then stop it
   python3 scripts/verify_trace.py /tmp/otel-run.log --require-log
   ```

   Do not delete `/tmp/otel-run.log` here: Phase 5 re-runs the service into the same path
   and re-reads it with more requirements, so the capture is still needed. The cleanup
   block at the end of the run removes it. Deleting it now would not break Phase 5 — it
   overwrites the file — but a failing Phase 4 capture is the only record of what the
   service actually emitted, and it is worth keeping until the gates are green.

3. Count what is left:

   ```bash
   grep -rn 'log\.\(Printf\|Println\|Print\)\|logrus\.\|zap\.L()' --include='*.go' .
   ```

   Every remaining hit must be outside a request path. Report the count in the
   hand-off.

## Request headers in logs

`slogbaggage` exists for one purpose: copying selected **baggage members** onto
every log record, so a log line carries the request id the request arrived with.
It is not about OpenTelemetry internals.

**Do not choose the keys for the user.** Which headers are worth logging depends
entirely on the service's gateway: one team has `X-Ucloud-Request-Uuid`, another
`x-request-id`, another a tenant id. Ask in Phase 2:

> Which request headers should appear on every log record? (e.g. a request id, a
> tenant id, a correlation id). Leave it empty and no request headers are added.

Then:

- **write the answer as a literal in the code**, at the one `WithBaggageMembers`
  call site. Do not add a `baggage_members` config key, and do not add a field to
  the service's settings struct: which request ids belong on a log record is fixed
  per service, decided once when the gateway's header names are known, and it does
  not vary by environment. A configurable list would let staging and production log
  different identifiers with nothing to catch the drift, and it would invent schema
  `bsotel.Config` does not have. If the service later needs it per environment,
  that is a Phase 9 suggestion for the user to accept, not something to add silently
- wire nothing when the list is empty — skip the handler entirely rather than
  wrapping with zero members
- remember the prerequisite: the keys must already be **baggage**. `gin` and gRPC
  get that from `WithOtelBaggageFromHeader` / `UnaryServerBaggageInterceptor`;
  `net/http` has no such middleware, so the service has to promote the header
  itself
- the handler wraps the slog handler **after** `NewOtelProviders`, which calls
  `slog.SetDefault`; wrapping first is silently replaced
- the members become **log record attributes** (`record.AddAttrs`), never resource
  attributes. They are per-request values, so on the resource they would make it
  unique per export batch and a backend that indexes resources would create one entry
  per request. Do not reach for `ResourceAttributes` when a member is missing from the
  output — that is a producer-side bug

```go
// The keys this service's gateway sets. Fixed, reviewed with the code, not config.
var logBaggageMembers = []string{"x-request-id"}

func initLogging() {
    if len(logBaggageMembers) == 0 {
        return
    }
    slog.SetDefault(slog.New(
        slogbaggage.NewBaggageHandler(
            slog.Default().Handler(),
            slogbaggage.WithBaggageMembers(logBaggageMembers...),
        ),
    ))
}
```

Call it after `bsotel.NewOtelProviders`, which calls `slog.SetDefault`; wrapping before
that is silently replaced. `templates/otel_config.go.tmpl` shows the same shape with
the slice as a package-level var.

Gate: the `verify_trace.py --require-log` step above, plus one record showing a
configured member. If members were set but none appears, the header never reached
baggage — fix the producer side, not the handler.

## The service's own metrics

Two cases, decided once in Phase 2. OTel metrics are **pushed** in both: the provider
hands them to the configured exporter, and no HTTP route is involved.

**The service has no Prometheus instruments.** This is the default path and there is
nothing to ask. Install the meters and the exporter, keep `metric.enable: true`, and do
not add a `/metrics` handler — the values leave through OTLP like every other signal.

**The service already has Prometheus instruments.** Ask one question: migrate them to
OTel under their existing names?

| Answer | What happens |
| --- | --- |
| **迁移** | each instrument becomes the matching `otel.Meter` call under the same name; `metric.enable: true`; values push to the collector. The existing `/metrics` handler is not part of the migration — if the service keeps serving it, say what it serves afterwards (moved instruments no longer appear in the `client_golang` registry) |
| **维持现状** (recommended when dashboards and alerts are live) | the Prometheus instruments, their registration and their `/metrics` handler stay exactly as they are, and `metric.enable: false` so `NewOtelProviders` builds no second reader and the exporter ships no duplicate series |

`metric.enable: false` in the second row is a deliberate choice, not a declined signal:
the metrics still arrive, through the route that was already scraped. Say so in the plan
and the report, or the next reader will take it for an untouched default.

Do not rename anything in either case. OTel names are dotted and namespaced
(`http.server.request.duration`); Prometheus names are underscored
(`http_server_request_duration_seconds`), and the exporter already converts between
them. Keeping the old names means the weaver check reports those metrics as custom
metrics — that is the measurement being correct, not a defect. A rename is a dashboard,
alert and recording-rule change on its own schedule; raise it separately, with the old
and new names listed, and never inside this integration.

Two practical notes when adding OTel instruments:

- the Prometheus reader is registered by `NewOtelProviders` only when
  `Metric.Enable` is true — `Enable: false` returns before any reader is built.
  With metrics on the reader exists even if nothing serves it; that is the normal
  state for a pushed deployment and costs only the registry it fills.
- a metric created through `otel.Meter` appears both in that reader and through the
  OTLP exporter, so a service that keeps its `/metrics` can scrape a migrated
  instrument from the OTel registry if it points the handler there.
