// Package httpapi implements the HTTP handlers.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/LinPr/go-bootstrap/example/server/api"
	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	"go.opentelemetry.io/otel/baggage"
	"google.golang.org/grpc/metadata"
)

// Handler serves the HTTP surface of the demo service.
//
// It does not hold the repository on purpose: this example's HTTP layer owns no
// data, it calls the gRPC API, so one request exercises both transports and the
// trace spans both. A service whose HTTP handlers read the database directly
// would hold the repository here and call it with r.Context().
type Handler struct {
	metrics *order.Metrics
	// orders is the gRPC client. The HTTP handler calls it so one request
	// exercises both transports and the trace spans both.
	orders api.OrderServiceClient
	// services are the optional data-store clients, reported by /healthz so a
	// reader can see which ones the server actually opened.
	services []string
}

// New returns a Handler. orders must not be nil: the HTTP surface has no other
// way to read an order.
func New(metrics *order.Metrics, orders api.OrderServiceClient, services []string) *Handler {
	return &Handler{metrics: metrics, orders: orders, services: services}
}

// Register mounts the routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /orders/{id}", h.getOrder)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		// A health line still belongs to a request; r.Context() is what makes
		// the record carry a trace id.
		slog.InfoContext(r.Context(), "healthz", "data_stores", h.services)
		w.WriteHeader(http.StatusOK)
	})
}

func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()
	id := r.PathValue("id")

	// The request id reaches this handler as baggage. bshttp.WithBaggage, wrapped
	// around the mux in main, promotes the named header on the server side — the
	// HTTP counterpart of the gRPC baggage interceptor. Reading the propagated
	// member is enough, and it also covers a caller that sent only the `baggage`
	// header, which has no x-request-id header to fall back on.
	requestID := baggage.FromContext(ctx).Member("x-request-id").Value()

	slog.InfoContext(ctx, "http get order", "order", id, "request_id", requestID)

	// The demo's point: the HTTP server span parents the gRPC client span,
	// which parents the gRPC server span. Same trace id on all three.
	resp, err := h.orders.GetOrder(forwardRequestID(ctx, requestID), &api.GetOrderRequest{Id: id})
	if err != nil {
		h.metrics.RecordRequest(ctx, "http", "error", start)
		slog.ErrorContext(ctx, "http get order failed", "order", id, "error", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	h.metrics.RecordRequest(ctx, "http", "ok", start)
	slog.InfoContext(ctx, "http get order served",
		"order", resp.GetId(), "number", resp.GetNumber(), "request_id", requestID)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":         resp.GetId(),
		"number":     resp.GetNumber(),
		"total":      resp.GetTotal(),
		"request_id": requestID,
	})
}

// forwardRequestID puts the id on the outgoing gRPC call so the interceptor on
// the other side can promote it to baggage. When there is no id, the context is
// passed through unchanged rather than with an empty metadata value.
func forwardRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, "x-request-id", id)
}
