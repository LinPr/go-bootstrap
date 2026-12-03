// Command client is the client half of the paired example.
//
// It exercises the server end to end and is what the e2e test drives:
//
//   - one HTTP request, which the server handler turns into a gRPC call;
//   - one direct gRPC unary call;
//   - one gRPC server-streaming call.
//
// Every outbound call carries traceparent, so all three traces appear as a
// single trace each, spanning client and server. Run it after the server prints
// its addresses, or pass them explicitly:
//
//	cd example && go run ./client -http 127.0.0.1:8080 -grpc 127.0.0.1:9090
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/LinPr/go-bootstrap/example/otelconf"
	"github.com/LinPr/go-bootstrap/example/server/api"
	bsgrpc "github.com/LinPr/go-bootstrap/grpc"
	bshttp "github.com/LinPr/go-bootstrap/http"
	bsotel "github.com/LinPr/go-bootstrap/otel"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/codes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "client: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		httpAddr = flag.String("http", "127.0.0.1:8080", "server HTTP address")
		grpcAddr = flag.String("grpc", "127.0.0.1:9090", "server gRPC address")
		confPath = flag.String("config", "config.yaml", "path to config.yaml")
		orderID  = flag.String("order", "1", "order id to look up")
	)
	flag.Parse()

	cfg, err := otelconf.Load(*confPath)
	if err != nil {
		return err
	}
	providers, err := bsotel.NewOtelProviders(cfg.ToOtel())
	if err != nil {
		return fmt.Errorf("initialize otel: %w", err)
	}
	// After NewOtelProviders, which calls slog.SetDefault: wrapping first is
	// replaced by the bare bridge.
	cfg.InitLogging()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := providers.Shutdown(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "client: otel shutdown: %v\n", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := callHTTP(ctx, *httpAddr, *orderID); err != nil {
		return fmt.Errorf("http call: %w", err)
	}
	if err := callGRPC(ctx, *grpcAddr, *orderID); err != nil {
		return fmt.Errorf("grpc call: %w", err)
	}
	if err := watchOrders(ctx, *grpcAddr, *orderID); err != nil {
		return fmt.Errorf("grpc stream: %w", err)
	}

	// No sleep before exiting: the deferred providers.Shutdown force-flushes and
	// closes every provider, so records produced above are exported by the time
	// the process ends. A service that adds a sleep here is compensating for
	// shutdown it forgot to defer.
	fmt.Println("client=done")
	return nil
}

// callHTTP performs the HTTP round trip. bshttp's client transport creates the
// span and injects traceparent plus baggage into the headers.
func callHTTP(ctx context.Context, addr, orderID string) error {
	ctx, span := otel.Tracer("example-client").Start(ctx, "client.http")
	defer span.End()

	// Baggage set here reaches the server as the `baggage` header, which the
	// server's propagator turns back into baggage. This is what the slogbaggage
	// handler reads when the service logged which headers it wants.
	ctx = withBaggage(ctx, "x-request-id", "client-http-1")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/orders/"+orderID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-request-id", "client-http-1")

	client := bshttp.NewHttpClient(bshttp.WithOtelHttpTransport(nil))
	resp, err := client.Do(req)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		span.SetStatus(codes.Error, resp.Status)
		return fmt.Errorf("status %s: %s", resp.Status, body)
	}

	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return err
	}
	slog.InfoContext(ctx, "http call ok", "order", out["id"], "number", out["number"],
		"request_id", out["request_id"])
	return nil
}

// callGRPC performs the unary call directly, without the HTTP hop.
func callGRPC(ctx context.Context, addr, orderID string) error {
	conn, client, err := dial(addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	ctx, span := otel.Tracer("example-client").Start(ctx, "client.grpc")
	defer span.End()
	span.SetAttributes(attribute.String("order.id", orderID))

	// The baggage interceptor on the server promotes this metadata key, so the
	// server's log lines carry it.
	ctx = metadata.AppendToOutgoingContext(ctx, "x-request-id", "client-grpc-1")

	resp, err := client.GetOrder(ctx, &api.GetOrderRequest{Id: orderID})
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	slog.InfoContext(ctx, "grpc call ok", "order", resp.GetId(), "number", resp.GetNumber())
	return nil
}

// watchOrders consumes the server-streaming call.
func watchOrders(ctx context.Context, addr, orderID string) error {
	conn, client, err := dial(addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	ctx, span := otel.Tracer("example-client").Start(ctx, "client.stream")
	defer span.End()

	ctx = metadata.AppendToOutgoingContext(ctx, "x-request-id", "client-stream-1")
	stream, err := client.WatchOrders(ctx, &api.WatchOrdersRequest{Id: orderID, Count: 3})
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	var got int
	for {
		ev, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
			return err
		}
		got++
		slog.InfoContext(ctx, "stream event", "order", ev.GetId(), "index", ev.GetIndex())
	}
	slog.InfoContext(ctx, "stream done", "events", got)
	return nil
}

func dial(addr string) (*grpc.ClientConn, api.OrderServiceClient, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithStatsHandler(bsgrpc.NewClientMessageSizeStatsHandler()),
		grpc.WithChainUnaryInterceptor(bsgrpc.UnaryClientLoggingInterceptor()),
		grpc.WithChainStreamInterceptor(bsgrpc.StreamClientLoggingInterceptor()),
	)
	if err != nil {
		return nil, nil, err
	}
	return conn, api.NewOrderServiceClient(conn), nil
}

// withBaggage adds one member to the context's baggage. The member is built
// first because baggage.New validates the key: an invalid one is skipped rather
// than silently producing an empty member.
func withBaggage(ctx context.Context, key, value string) context.Context {
	member, err := baggage.NewMember(key, value)
	if err != nil {
		return ctx
	}
	bag, err := baggage.New(append(baggage.FromContext(ctx).Members(), member)...)
	if err != nil {
		return ctx
	}
	return baggage.ContextWithBaggage(ctx, bag)
}
