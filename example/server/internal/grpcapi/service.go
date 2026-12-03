// Package grpcapi implements the OrderService gRPC handlers.
package grpcapi

import (
	"context"
	"log/slog"
	"time"

	"github.com/LinPr/go-bootstrap/example/server/api"
	"github.com/LinPr/go-bootstrap/example/server/internal/data"
	"github.com/LinPr/go-bootstrap/example/server/internal/order"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
)

// Service implements api.OrderServiceServer.
type Service struct {
	api.UnimplementedOrderServiceServer
	store   order.Repository
	metrics *order.Metrics
	// The optional stores; nil when the server did not configure them.
	cache  *data.Cache
	events *data.EventBus
	docs   *data.MongoStore
}

// New returns a Service backed by store. The optional stores may be nil.
func New(store order.Repository, metrics *order.Metrics, stores *data.Stores) *Service {
	s := &Service{store: store, metrics: metrics}
	if stores != nil {
		s.cache = stores.Cache
		s.events = stores.Events
		s.docs = stores.Docs
	}
	return s
}

// GetOrder implements the unary call.
func (s *Service) GetOrder(ctx context.Context, req *api.GetOrderRequest) (*api.GetOrderResponse, error) {
	start := time.Now()
	ctx, span := order.StartSpan(ctx, "order.GetOrder",
		attribute.String("order.id", req.GetId()))
	defer span.End()

	o, err := s.store.Get(ctx, req.GetId())
	if err != nil {
		s.metrics.RecordRequest(ctx, "grpc", "error", start)
		slog.ErrorContext(ctx, "grpc GetOrder failed", "order", req.GetId(), "error", err)
		return nil, err
	}

	// The optional stores show the other instrumented clients on the same
	// request: the cache hook, the event producer and the document writer all
	// parent under this span because they receive this ctx.
	s.pollCacheAndPublish(ctx, o)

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

// pollCacheAndPublish exercises whichever optional stores the server opened. It
// is best-effort: a cache or broker failure is logged, never returned, because
// the order itself was read successfully.
func (s *Service) pollCacheAndPublish(ctx context.Context, o order.Order) {
	if s.cache != nil {
		if _, err := s.cache.Bump(ctx, "example:order:views"); err != nil {
			slog.WarnContext(ctx, "cache bump failed", "error", err)
		}
	}
	if s.events != nil {
		if err := s.events.Publish(ctx, []byte(o.ID), []byte(o.Number)); err != nil {
			slog.WarnContext(ctx, "event publish failed", "error", err)
		}
	}
	if s.docs != nil {
		if err := s.docs.Save(ctx, o); err != nil {
			slog.WarnContext(ctx, "document write failed", "error", err)
		}
	}
	// The span is the one the handler already opened; nothing to close here.
}

// WatchOrders implements the server-streaming call.
func (s *Service) WatchOrders(req *api.WatchOrdersRequest, stream api.OrderService_WatchOrdersServer) error {
	ctx := stream.Context()
	ctx, span := order.StartSpan(ctx, "order.WatchOrders", attribute.String("order.id", req.GetId()))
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
