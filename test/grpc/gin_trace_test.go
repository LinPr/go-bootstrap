package test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	bsgin "github.com/LinPr/go-bootstrap/gin"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// zeroTraceID is what a span carries when no span context was propagated at all.
const zeroTraceID = "00000000000000000000000000000000"

// newRecordingProvider installs a tracer provider whose spans are kept in memory
// and returns the recorder. otelgin reads the global provider when Middleware is
// called, so this must run before the router is built.
func newRecordingProvider(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})
	return rec
}

// spansByID indexes the ended spans by span id.
func spansByID(rec *tracetest.SpanRecorder) map[trace.SpanID]sdktrace.ReadOnlySpan {
	byID := map[trace.SpanID]sdktrace.ReadOnlySpan{}
	for _, s := range rec.Ended() {
		byID[s.SpanContext().SpanID()] = s
	}
	return byID
}

// ginHandlerSpan returns the one span the test route creates.
func ginHandlerSpan(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.Name() == "gin-handler" {
			return s
		}
	}
	t.Fatalf("the route's handler span was not exported; no span of that name among %d", len(rec.Ended()))
	return nil
}

// TestGinBaggageMiddlewareDoesNotForkTrace pins the one property the middleware
// exists for: it must not touch the span.
//
// The regression it guards is silent. Before the fix the middleware called the
// global propagator's Extract, which is trace.ContextWithRemoteSpanContext: it
// replaces the span in the context with the inbound remote one. In the order
// below otelgin has already created the SERVER span and stored it there, so the
// handler's span was reparented to the caller's remote span — a sibling of the
// SERVER span rather than its child. Every test still passed: the baggage
// arrived, the spans exported, the trace ids matched. Only the topology was
// wrong, so only an assertion on the parent can see it.
//
// The reverse order is checked too, because the fix also removed the reason the
// registration order mattered.
func TestGinBaggageMiddlewareDoesNotForkTrace(t *testing.T) {
	for _, order := range []struct {
		name string
		// baggageFirst registers the baggage middleware before otelgin: the order
		// that always worked, kept so the test fails if the fix breaks it.
		baggageFirst bool
	}{
		{name: "baggage-before-otelgin", baggageFirst: true},
		{name: "baggage-after-otelgin", baggageFirst: false},
	} {
		t.Run(order.name, func(t *testing.T) {
			rec := newRecordingProvider(t)

			gin.SetMode(gin.TestMode)
			r := gin.New()
			baggage := bsgin.WithOtelBaggageFromHeader("BaggageKey")
			if order.baggageFirst {
				r.Use(baggage, otelgin.Middleware("gin-trace-test"))
			} else {
				r.Use(otelgin.Middleware("gin-trace-test"), baggage)
			}
			r.GET("/span", func(c *gin.Context) {
				_, span := otel.Tracer("gin-trace-test").Start(c.Request.Context(), "gin-handler")
				span.End()
				c.Status(http.StatusOK)
			})

			ts := httptest.NewServer(r)
			t.Cleanup(ts.Close)

			req, err := http.NewRequest(http.MethodGet, ts.URL+"/span", nil)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			// A real inbound trace: without a remote parent there is nothing for a
			// second Extract to replace the SERVER span with, and the bug would not
			// show up.
			req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
			req.Header.Set("BaggageKey", "test-baggage-value")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("http request failed: %v", err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("unexpected status %d", resp.StatusCode)
			}

			byID := spansByID(rec)
			server := serverSpan(t, rec)
			handler := ginHandlerSpan(t, rec)

			// The SERVER span is the remote span's child, so the trace on the wire is
			// continued rather than restarted.
			if got := server.Parent().SpanID().String(); got != "00f067aa0ba902b7" {
				t.Errorf("SERVER span parent = %s, want the inbound traceparent's span id 00f067aa0ba902b7", got)
			}
			if got := server.SpanContext().TraceID().String(); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
				t.Errorf("SERVER span trace id = %s, want the inbound traceparent's 4bf92f3577b34da6a3ce929d0e0e4736", got)
			}

			// The property under test: the handler hangs off the SERVER span, so it is
			// that span's child rather than a sibling of it.
			if got, want := handler.Parent().SpanID(), server.SpanContext().SpanID(); got != want {
				t.Fatalf("handler span parent = %s, want the SERVER span %s: a second Extract replaced it (forked trace)\nended spans:\n%s",
					got, want, dumpSpans(byID))
			}
		})
	}
}

// serverSpan returns the SERVER span otelgin created.
func serverSpan(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.SpanKind() == trace.SpanKindServer {
			return s
		}
	}
	t.Fatalf("otelgin exported no SERVER span among %d spans; is its middleware registered?", len(rec.Ended()))
	return nil
}

// dumpSpans renders the recorded spans, for failure output.
func dumpSpans(byID map[trace.SpanID]sdktrace.ReadOnlySpan) string {
	type row struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		SpanID string `json:"span_id"`
		Parent string `json:"parent_id"`
		Trace  string `json:"trace_id"`
	}
	rows := make([]row, 0, len(byID))
	for _, s := range byID {
		rows = append(rows, row{
			Name:   s.Name(),
			Kind:   s.SpanKind().String(),
			SpanID: s.SpanContext().SpanID().String(),
			Parent: s.Parent().SpanID().String(),
			Trace:  s.SpanContext().TraceID().String(),
		})
	}
	out, _ := json.MarshalIndent(rows, "", "  ")
	return string(out)
}
