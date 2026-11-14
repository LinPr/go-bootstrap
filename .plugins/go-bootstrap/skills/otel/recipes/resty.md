# Recipe: resty v3

```go
import (
    bsresty "github.com/LinPr/go-bootstrap/resty"
    restyv3 "resty.dev/v3"
)

client := restyv3.New()
client.AddRequestMiddleware(bsresty.WithOtelPropagationInjection())
```

`WithOtelPropagationInjection` reads the request's context and injects the current
trace context and baggage into the outgoing headers via the OTel global propagator.

The context must be on the request:

```go
req := client.R().
    SetContext(ctx). // this is what carries the span
    SetHeader("Accept", "application/json")

resp, err := req.Get(url)
```

Without `SetContext`, the propagator sees an empty context and sends no
`traceparent`. That is the single most common reason a resty call starts a new trace.

## Custom slog logger

Available on `main` only — `resty/custom_logger.go` does not exist on `go-1.23`.
Check `references/capability-matrix.md` before generating this.

```go
client.SetLogger(bsresty.NewSlogLogger(
    bsresty.WithLogBlackList(bsresty.LogBlackList{
        Message: []string{"some noisy debug message"},
    }),
    bsresty.WithoutRequestHeader(),
))
```

It parses resty's debug-log JSON, then emits a structured slog record:

```
http outgoing: GET https://api.internal/orders RESPONSE 200
```

with fields `action`, `method`, `url`, `status_code`, `request_header`,
`response_header`, `latency`, and the bodies when present. Header fields are emitted
as JSON strings, not nested objects.

`WithoutRequestHeader()` suppresses the request-header field. There is no equivalent
for response headers.

Use `bsresty.CustomLogFormatter` directly if you want the same formatting from your
own `resty.Logger` implementation.

## Verifying

With a stdout trace exporter and a traced inbound request, call an upstream through
resty using `SetContext(r.Context())`. The upstream should log a `traceparent` header,
and the client span should appear as a child of the inbound server span.
