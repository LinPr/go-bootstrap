# Recipe: net/http

Two directions: instrument the server, and instrument the client so outbound calls
continue the trace.

## Server

```go
import (
    bshttp "github.com/LinPr/go-bootstrap/http"
)

handler := bshttp.Chain(mux,
    bshttp.OtelMiddleware("orders-api"), // outermost: creates the server span
    bshttp.WithServerDebugLog,           // optional: logs method/status/body at Debug
)
http.ListenAndServe(addr, handler)
```

`Chain` applies middleware in onion order — the first listed is outermost.
`OtelMiddleware(op)` is a thin wrapper over `NewHttpServerOtelHandler(handler, op)`,
which calls `otelhttp.NewHandler`. The `operation` string becomes the span name, so
use a stable, low-cardinality value (a service or route-group name), not the raw path.

Drop `WithServerDebugLog` in production: it reads the whole request and response body
into memory and logs them at `Debug`.

## Client

Two equivalent forms:

```go
// Direct transport
client := &http.Client{
    Transport: bshttp.NewHttpClientOtelTransport(nil),
}

// Builder with functional options
client := bshttp.NewHttpClient(
    bshttp.WithOtelHttpTransport(nil),
    bshttp.WithClientDebugLog(), // optional: logs an equivalent curl command
)
```

Pass a non-nil base `http.RoundTripper` when you need custom timeouts, proxies, or
connection pooling. `nil` means `http.DefaultTransport`.

Both forms pull the tracer provider and propagator from the OTel globals, which
`NewOtelProviders` already set. They create a client span per request and inject
`traceparent` into the outgoing headers.

## Propagating through an inbound request

The server span lives on `r.Context()`. To get it downstream, pass that context:

```go
func handle(w http.ResponseWriter, r *http.Request) {
    req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream, nil)
    resp, err := client.Do(req) // joins the same trace
    ...
}
```

Using `r.Context()` matters more than any exporter setting. If you create the outbound
request with `http.NewRequest` and no context, the child span starts a new trace.

## Manual span

```go
ctx, span := otel.Tracer("orders-api").Start(r.Context(), "reserve-stock")
defer span.End()
```

## Verifying

With a stdout trace exporter, one request should print a span whose `Parent` is the
inbound server span and whose `Name` matches what you passed to `OtelMiddleware`.
If the client span appears with no parent, check that the outbound request carries
`r.Context()`.
