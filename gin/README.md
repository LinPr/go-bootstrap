# go-bootstrap/gin

Gin middleware for OpenTelemetry context propagation.

## Installation

```bash
go get github.com/LinPr/go-bootstrap/gin
```

## Usage

`WithOtelBaggageFromHeader` extracts OpenTelemetry baggage from the request headers
and turns the given header values into baggage members on the request context. It
does not create spans and does not parse `traceparent`.

```go
r := gin.New()
r.Use(otelgin.Middleware("my-service"))
r.Use(bsgin.WithOtelBaggageFromHeader("X-Request-Id", "X-User-Id"))
```

The two can be registered in either order: the helper extracts baggage only, so it
cannot replace the SERVER span `otelgin` created. Keep it before any handler or
middleware that logs, because that is what promotes the headers into the baggage the
logging bridge reads.

## Test

```bash
cd gin && go test ./...
```
