// Package grpcapi implements the OrderService gRPC handlers.
package grpcapi

import (
	"context"
	"log/slog"

	"github.com/LinPr/go-bootstrap/example/server/api"
	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	"go.opentelemetry.io/otel/baggage"
)

// Service implements api.OrderServiceServer.
type Service struct {
	api.UnimplementedOrderServiceServer
	store   *order.Store
	metrics *order.Metrics
}

// New returns a Service backed by store.
func New(store *order.Store, metrics *order.Metrics) *Service {
	return &Service{store: store, metrics: metrics}
}

// GetOrder implements the unary call.
func (s *Service) GetOrder(ctx context.Context, req *api.GetOrderRequest) (*api.GetOrderResponse, error) {
	start := now()
	ctx, span := order.StartSpan(ctx, "order.GetOrder",
		attrString("order.id", req.GetId()))
	defer span.End()

	o, err := s.store.Get(ctx, req.GetId())
	if err != nil {
		s.metrics.RecordRequest(ctx, "grpc", "error", start)
		slog.ErrorContext(ctx, "grpc GetOrder failed", "order", req.GetId(), "error", err)
		return nil, err
	}

	// The log line is the proof the migration worked: InfoContext plus the
	// request ctx means this record carries the trace id, and the baggage
	// handler adds the request id the client sent.
	slog.InfoContext(ctx, "grpc GetOrder served",
		"order", o.ID,
		"request_id", requestIDFromBaggage(ctx),
	)
	s.metrics.RecordRequest(ctx, "grpc", "ok", start)

	return &api.GetOrderResponse{Id: o.ID, Number: o.Number, Total: o.Total}, nil
}

// WatchOrders implements the server-streaming call.
func (s *Service) WatchOrders(req *api.WatchOrdersRequest, stream api.OrderService_WatchOrdersServer) error {
	ctx := stream.Context()
	ctx, span := order.StartSpan(ctx, "order.WatchOrders", attrString("order.id", req.GetId()))
	defer span.End()

	count := int(req.GetCount())
	if count <= 0 {
		count = 3
	}
	events, err := s.store.Stream(ctx, req.GetId(), count)
	if err != nil {
		slog.ErrorContext(ctx, "grpc WatchOrders failed", "order", req.GetId(), "error", err)
		return err
	}

	var sent int32
	for o := range events {
		if err := stream.Send(&api.OrderEvent{Id: o.ID, Number: o.Number, Index: sent}); err != nil {
			slog.ErrorContext(ctx, "grpc WatchOrders send failed", "error", err)
			return err
		}
		sent++
	}

	slog.InfoContext(ctx, "grpc WatchOrders done",
		"order", req.GetId(), "sent", sent,
		"request_id", requestIDFromBaggage(ctx),
	)
	return nil
}

// requestIDFromBaggage reads the member the baggage interceptor promoted from
// gRPC metadata. The key is configured per service; this demo uses the same
// x-request-id the client sends.
func requestIDFromBaggage(ctx context.Context) string {
	return baggage.FromContext(ctx).Member("x-request-id").Value()
}
