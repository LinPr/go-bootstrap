# Recipe: gRPC

The `grpc` module supplies baggage, logging and message-size instrumentation. It does
**not** create spans — use `otelgrpc` for that.

## Server

```go
import (
    bsgrpc "github.com/LinPr/go-bootstrap/grpc"
    "go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
)

server := grpc.NewServer(
    grpc.StatsHandler(otelgrpc.NewServerHandler()),                 // spans
    grpc.StatsHandler(bsgrpc.NewServerMessageSizeStatsHandler()),   // payload size metrics
    grpc.ChainUnaryInterceptor(
        bsgrpc.UnaryServerBaggageInterceptor(logBaggageMembers...), // the Phase 2 answer, a literal
        bsgrpc.UnaryServerLoggingInterceptor(),
    ),
    grpc.ChainStreamInterceptor(
        bsgrpc.StreamServerBaggageInterceptor(logBaggageMembers...),
        bsgrpc.StreamServerLoggingInterceptor(),
    ),
)
```

`grpc.StatsHandler` can be passed more than once — handlers chain. Put the tracing
handler first so the span exists before size metrics are recorded.

`otelgrpc` comes from upstream contrib, not from this repository. Keep the service's
version if it has one; otherwise pick it against the service's dependencies with
`bash scripts/pick_version.sh go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc google.golang.org/grpc`. Fallback pins (v0.72.0 `@main`,
v0.63.0 `@go-1.23`) are in `references/versions.md`.

Interceptor order: baggage before logging. The baggage interceptor enriches the
context, so the logging interceptor logs the enriched trace.

**Here the interceptor order cannot fix the trace.** `grpc-go` runs
`StatsHandler.TagRPC` before the unary interceptor chain, so `otelgrpc` always
creates the SERVER span first; `UnaryServerBaggageInterceptor`'s `Extract` then
replaces it with the inbound remote span, and every span the handler creates
becomes a **sibling** of the SERVER span. Reordering the interceptors does not
help — the stats handler is not in that chain. Unlike `bsgin`, this library's
interceptor extracts with the *global composite* propagator, so the fix is either
`extractBaggageOnly` (below) or save-and-restore. Both are in
`references/context.md` "One Extract per process".

## Client

```go
conn, err := grpc.NewClient(addr,
    grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
    grpc.WithStatsHandler(bsgrpc.NewClientMessageSizeStatsHandler()),
    grpc.WithChainUnaryInterceptor(bsgrpc.UnaryClientLoggingInterceptor()),
    grpc.WithChainStreamInterceptor(bsgrpc.StreamClientLoggingInterceptor()),
)
```

The OTel global propagator handles `traceparent` in metadata; you do not need a
separate injection interceptor.

## Baggage from metadata

`UnaryServerBaggageInterceptor(mdKeys...)` extracts the propagator from incoming
metadata, then appends a baggage member for each named metadata key (first value
only). A malformed member logs an error and is skipped. If rebuilding baggage fails,
the request proceeds with the original context.

`MetadataCarrier` implements `propagation.TextMapCarrier` over `metadata.MD`, so you
can also inject or extract manually:

```go
ctx = bsgrpc.Inject(ctx, otel.GetTextMapPropagator())
ctx = bsgrpc.Extract(ctx, otel.GetTextMapPropagator())
```

## Message-size metrics

`NewServerMessageSizeStatsHandler` records two histograms, both in bytes:

- `rpc.server.inpayload.size`
- `rpc.server.outpayload.size`

The client counterpart records the same two names. They come from the go-bootstrap
meter, so they appear under that scope's instrumentation library. Zero-length payloads
are skipped.

## Verifying

Call one unary RPC from a traced client. Expect a server span in the same trace as the
client span, plus `rpc.server.inpayload.size` visible in the stdout metric exporter
after one export interval (30s by default; lower `Metric.IntervalSeconds` while
testing).
