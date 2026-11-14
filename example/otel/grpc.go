package main

import (
	"context"
	"log/slog"
	"net"

	bsgrpc "github.com/LinPr/go-bootstrap/grpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

// grpcBaggageKeys are the metadata keys the baggage interceptor promotes into
// OTel baggage, where slogbaggage picks them up for log records.
var grpcBaggageKeys = []string{"x-request-id", "x-tenant-id"}

// startGRPCServer wires the two independent layers this repository provides:
//
//   - otelgrpc creates server spans and extracts traceparent/baggage.
//   - bsgrpc adds baggage promotion, request logging and payload-size metrics.
//
// otelgrpc is upstream contrib, not part of go-bootstrap. Pin it to the version
// matching the branch: v0.72.0 for main, v0.63.0 for go-1.23.
func startGRPCServer(lis net.Listener) (*grpc.Server, error) {
	srv := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),               // spans
		grpc.StatsHandler(bsgrpc.NewServerMessageSizeStatsHandler()), // rpc.*.payload.size metrics
		grpc.ChainUnaryInterceptor(
			// Baggage first: it enriches the context the logging interceptor sees.
			bsgrpc.UnaryServerBaggageInterceptor(grpcBaggageKeys...),
			bsgrpc.UnaryServerLoggingInterceptor(),
		),
		grpc.ChainStreamInterceptor(
			bsgrpc.StreamServerBaggageInterceptor(grpcBaggageKeys...),
			bsgrpc.StreamServerLoggingInterceptor(),
		),
	)

	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthServer)
	healthServer.SetServingStatus("demo", healthpb.HealthCheckResponse_SERVING)

	go func() {
		if err := srv.Serve(lis); err != nil {
			slog.ErrorContext(context.Background(), "grpc server stopped", "error", err)
		}
	}()

	return srv, nil
}

// newGRPCClient returns a connection instrumented for outgoing calls. The
// otelgrpc client handler injects traceparent and baggage into metadata, so no
// separate propagation interceptor is needed.
func newGRPCClient(target string) (*grpc.ClientConn, healthpb.HealthClient, error) {
	conn, err := grpc.NewClient(
		target,
		// Demo only: loopback, no TLS. A real client uses credentials here.
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),               // client spans
		grpc.WithStatsHandler(bsgrpc.NewClientMessageSizeStatsHandler()), // metrics
		grpc.WithChainUnaryInterceptor(bsgrpc.UnaryClientLoggingInterceptor()),
		grpc.WithChainStreamInterceptor(bsgrpc.StreamClientLoggingInterceptor()),
	)
	if err != nil {
		return nil, nil, err
	}
	return conn, healthpb.NewHealthClient(conn), nil
}
