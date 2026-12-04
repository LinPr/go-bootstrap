package gin

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
)

// WithOtelBaggageFromHeader extracts OpenTelemetry baggage from HTTP headers and
// creates baggage members from the named header values.
//
// It parses baggage only, never traceparent. The global propagator's Extract is
// trace.ContextWithRemoteSpanContext: it replaces whatever span is already in the
// context. Registered after otelgin — the only place a SERVER span is created — it
// would replace that span with the inbound remote one, and every span the handler
// creates afterwards would become a sibling of the SERVER span instead of its
// child. Nothing would fail: the spans still export and still share a trace id.
// Baggage is the only thing this middleware is about, so it is the only thing it
// parses, and the registration order stops mattering.
//
// Inject still uses the global propagator. It reads the context and never writes to
// it, so it cannot disturb the span; downstream headers carry the current trace and
// the full baggage set as a result.
func WithOtelBaggageFromHeader(headers ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := propagation.Baggage{}.Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header))
		members := baggage.FromContext(ctx).Members()

		for _, h := range headers {
			if v := c.Request.Header.Get(h); v != "" {
				m, err := baggage.NewMember(h, v)
				if err != nil {
					slog.ErrorContext(ctx, "failed to create baggage member", "error", err, "key", h)
					c.Next()
					return
				}
				members = append(members, m)
			}
		}

		newBaggage, err := baggage.New(members...)
		if err != nil {
			slog.ErrorContext(ctx, "failed to create baggage", "error", err)
			c.Next()
			return
		}

		ctx = baggage.ContextWithBaggage(ctx, newBaggage)
		otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(c.Request.Header))
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
