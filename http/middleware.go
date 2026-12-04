package http

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
)

type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       *bytes.Buffer
}

func newResponseRecorder(w http.ResponseWriter) *responseRecorder {
	return &responseRecorder{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
		body:           &bytes.Buffer{},
	}
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func buildCurlCommand(r *http.Request, body []byte) string {
	var curl strings.Builder
	curl.WriteString("curl -X ")
	curl.WriteString(r.Method)

	for key, values := range r.Header {
		for _, value := range values {
			fmt.Fprintf(&curl, " -H '%s: %s'", key, value)
		}
	}

	if len(body) > 0 {
		fmt.Fprintf(&curl, " -d '%s'", string(body))
	}

	curl.WriteString(" '")
	curl.WriteString(r.URL.String())
	curl.WriteString("'")

	return curl.String()
}

// Middleware defines a function that wraps an http.Handler
type Middleware func(http.Handler) http.Handler

// HandlerChain wraps a base handler with middleware chain
type HandlerChain struct {
	handler     http.Handler
	middlewares []Middleware
}

// NewHandlerChain creates a new handler chain with the base handler
func NewHandlerChain(handler http.Handler) *HandlerChain {
	return &HandlerChain{
		handler:     handler,
		middlewares: make([]Middleware, 0),
	}
}

// Use adds middlewares to the chain (executed in order: first added = outermost layer)
func (c *HandlerChain) Use(middlewares ...Middleware) *HandlerChain {
	c.middlewares = append(c.middlewares, middlewares...)
	return c
}

// Build builds the final handler by applying all middlewares
func (c *HandlerChain) Build() http.Handler {
	handler := c.handler
	for _, mw := range slices.Backward(c.middlewares) {
		handler = mw(handler)
	}
	return handler
}

// Chain builds a handler by chaining middlewares (onion model: first = outermost)
func Chain(handler http.Handler, middlewares ...Middleware) http.Handler {
	return NewHandlerChain(handler).Use(middlewares...).Build()
}

// OtelMiddleware wraps handler with OpenTelemetry instrumentation
func OtelMiddleware(operation string) Middleware {
	return func(next http.Handler) http.Handler {
		return NewHttpServerOtelHandler(next, operation)
	}
}

// WithBaggage extracts the named headers as baggage members and adds them to the
// request context. It is a Middleware, so it composes with Chain and
// OtelMiddleware and hands the request to next rather than to a global mux.
//
// The incoming "baggage" header is extracted first so members a caller propagated
// survive. A named header then overwrites a member with the same key — last one
// wins, which is what a gateway-set header should do.
//
// Extraction uses propagation.Baggage{}, not the global propagator: the global one
// also parses traceparent and replaces the current span with the inbound remote
// one. Run before OtelMiddleware it would hand otelhttp a non-recording span whose
// TracerProvider is the noop one — otelhttp prefers the tracer from the request
// context — and the server span would never be created, silently. Baggage is the
// only thing this middleware is about, so it is the only thing it parses.
func WithBaggage(headerKeys ...string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := propagation.Baggage{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))

			members := baggage.FromContext(ctx).Members()
			for _, key := range headerKeys {
				if v := r.Header.Get(key); v != "" {
					// NewMemberRaw, not NewMember: a header carries the literal
					// value. NewMember treats its input as already percent-encoded
					// and unescapes it, so "acme corp" is rejected and "a%20b"
					// silently becomes "a b".
					m, err := baggage.NewMemberRaw(key, v)
					if err != nil {
						slog.ErrorContext(ctx, "failed to create baggage member", "error", err, "key", key)
						continue
					}
					members = append(members, m)
				}
			}

			newBaggage, err := baggage.New(members...)
			if err != nil {
				slog.ErrorContext(ctx, "failed to create baggage", "error", err)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			next.ServeHTTP(w, r.WithContext(baggage.ContextWithBaggage(ctx, newBaggage)))
		})
	}
}

// WithServerDebugLog logs HTTP request and response details for server
func WithServerDebugLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		var reqBody []byte
		if r.Body != nil {
			reqBody, _ = io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewBuffer(reqBody))
		}

		recorder := newResponseRecorder(w)
		next.ServeHTTP(recorder, r)

		msg := fmt.Sprintf("%s %s", r.Method, r.URL.Path)
		if r.URL.RawQuery != "" {
			msg += "?" + r.URL.RawQuery
		}

		slog.DebugContext(ctx, msg,
			"status", recorder.statusCode,
			"request_header", r.Header,
			"request_body", string(reqBody),
			"response_header", recorder.Header(),
			"response_body", recorder.body.String(),
		)
	})
}

type loggingRoundTripper struct {
	next http.RoundTripper
}

func (t *loggingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()

	var reqBody []byte
	if req.Body != nil {
		reqBody, _ = io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewBuffer(reqBody))
	}

	curlCmd := buildCurlCommand(req, reqBody)

	resp, err := t.next.RoundTrip(req)

	if err != nil {
		msg := fmt.Sprintf("%s %s", req.Method, req.URL.String())
		slog.ErrorContext(ctx, msg,
			"request_header", req.Header,
			"request_body", string(reqBody),
			"curl_cmd", curlCmd,
			"error", err,
		)
		return nil, err
	}

	var respBody []byte
	if resp.Body != nil {
		respBody, _ = io.ReadAll(resp.Body)
		resp.Body = io.NopCloser(bytes.NewBuffer(respBody))
	}

	msg := fmt.Sprintf("%s %s", req.Method, req.URL.String())
	slog.DebugContext(ctx, msg,
		"status", resp.StatusCode,
		"request_header", req.Header,
		"request_body", string(reqBody),
		"response_header", resp.Header,
		"response_body", string(respBody),
		"curl_cmd", curlCmd,
	)

	return resp, nil
}

// ClientOption configures an HTTP client
type ClientOption func(*http.Client)

// WithOtelHttpTransport enables OpenTelemetry instrumentation for HTTP client
func WithOtelHttpTransport(base http.RoundTripper) ClientOption {
	return func(c *http.Client) {
		c.Transport = NewHttpClientOtelTransport(base)
	}
}

// WithClientDebugLog enables debug logging for HTTP client requests and responses
func WithClientDebugLog() ClientOption {
	return func(c *http.Client) {
		c.Transport = &loggingRoundTripper{next: cmp.Or(c.Transport, http.DefaultTransport)}
	}
}

// NewHttpClient creates an HTTP client with the given options
func NewHttpClient(opts ...ClientOption) *http.Client {
	client := &http.Client{
		Transport: http.DefaultTransport,
	}
	for _, opt := range opts {
		opt(client)
	}
	return client
}
