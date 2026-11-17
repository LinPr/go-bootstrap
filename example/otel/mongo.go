package main

import (
	"context"
	"os"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo"
)

// runMongoDemo instruments the official MongoDB driver with otelmongo.
//
// otelmongo returns an event.CommandMonitor. Putting it in ClientOptions is the
// entire integration: the driver calls it for every command it sends, so each
// command becomes a span. This includes the handshake commands, which is why
// connection setup appears in the trace as well.
//
// The demo uses the standard connection string, so a real deployment changes
// nothing but the URI.
func runMongoDemo(ctx context.Context) error {
	uri := os.Getenv("MONGO_URI")
	if uri == "" {
		return errSkipped
	}

	// A short server-selection timeout keeps the demo honest: with an
	// unreachable host it reports a failure instead of hanging for 30s.
	client, err := mongo.Connect(ctx, options.Client().
		ApplyURI(uri).
		SetServerSelectionTimeout(5*time.Second).
		SetMonitor(otelmongo.NewMonitor()),
	)
	if err != nil {
		return err
	}
	defer client.Disconnect(context.WithoutCancel(ctx)) //nolint:errcheck // best effort on shutdown

	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	coll := client.Database("demo").Collection("orders")
	if _, err := coll.InsertOne(opCtx, map[string]any{"number": "SO-1", "total": 42}); err != nil {
		return err
	}
	return coll.FindOne(opCtx, map[string]any{"number": "SO-1"}).Err()
}
