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

- put the answer in the config as a list (`log.baggage_members`), not as a literal
  in the code, so it can change per environment
- wire nothing when the list is empty — skip the handler entirely rather than
  wrapping with zero members
- remember the prerequisite: the keys must already be **baggage**. `gin` and gRPC
  get that from `WithOtelBaggageFromHeader` / `UnaryServerBaggageInterceptor`;
  `net/http` has no such middleware, so the service has to promote the header
  itself
- the handler wraps the slog handler **after** `NewOtelProviders`, which calls
  `slog.SetDefault`; wrapping first is silently replaced

```go
if len(settings.Log.BaggageMembers) > 0 {
    slog.SetDefault(slog.New(
        slogbaggage.NewBaggageHandler(
            slog.Default().Handler(),
            slogbaggage.WithBaggageMembers(settings.Log.BaggageMembers...),
        ),
    ))
}
```

`templates/otel_config.go.tmpl` takes this one step further and exposes it as
`Settings.InitLogging()`, so the wrapper is part of the generated code instead of
something to remember. Call it after `bsotel.NewOtelProviders`.

Gate: the `verify_trace.py --require-log` step above, plus one record showing a
configured member. If members were set but none appears, the header never reached
baggage — fix the producer side, not the handler.

## Replacing the service's own metrics

The Prometheus client (`prometheus/client_golang`) and OTel meters can coexist in
one process, and usually should during a migration. How much to move depends on
what the service already has, so ask in Phase 2 and record the answer.

**If `Metric.Enable` is false, change nothing.** The service keeps its existing
Prometheus instruments, its existing registration, and its existing `/metrics`
handler exactly as they are. Do not rename anything, do not re-register anything,
and do not add an OTel meter "for later". A disabled signal means the metrics work
is out of scope, and the report says so.

**If `Metric.Enable` is true**, decide per metric:

| Existing instrument | Option | Effect |
| --- | --- | --- |
| already fine where it is | leave as Prometheus | name and dashboard unchanged; OTel adds its own signals |
| should also go to OTLP | create the same metric through `otel.Meter` | one definition, two exporters, only if the names line up |
| should move to OTel | replace the instrument, keep the name | dashboard keeps working while the pipeline changes |
| should move and be conformant | replace the instrument **and** rename | needs the user's approval, see below |

**Renaming is a dashboard change, and that is the user's decision.** OTel names are
dotted and namespaced (`http.server.request.duration`, `orders.created.total`);
Prometheus names are underscored (`http_server_request_duration_seconds`), and the
exporter already handles the conversion without a rename. A rename therefore buys
conformance and costs every dashboard, alert and recording rule that references
the old name. Never rename silently:

1. list the metrics that would be renamed, with old and new names
2. say which dashboards, alerts or SLOs reference them, if the repo or the user
   can tell you
3. get explicit approval, then keep the old instrument registered for one release
   if the team wants a transition period
4. record the decision in the conformance report

If the user declines the rename, that is a legitimate outcome: keep the Prometheus
names, and note in the report that the metric findings are expected and
intentional. The weaver check will report them as custom metrics — that is the
measurement being correct, not a defect to fix.

Two practical notes when adding OTel instruments:

- the Prometheus reader is registered by `NewOtelProviders` even when
  `Metric.Enable` is false and even when the exporter is stdout. If the service
  also runs `client_golang`, only one of them should own `/metrics`; decide which
  and say so.
- a metric created through `otel.Meter` appears in both the Prometheus endpoint and
  the OTLP exporter, so a half-migrated service can ship both names for one value
  during the transition.
