package data

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.opentelemetry.io/contrib/instrumentation/go.mongodb.org/mongo-driver/mongo/otelmongo"
)

// MongoStore is a MongoDB collection instrumented with otelmongo.
//
// otelmongo returns an event.CommandMonitor, and putting it in ClientOptions is
// the whole integration: the driver calls it for every command, so each command
// becomes a span. That includes the handshake, which is why connection setup
// shows up in the trace as well.
type MongoStore struct {
	client *mongo.Client
	coll   *mongo.Collection
}

// openMongo connects with the tracing monitor installed.
func openMongo(ctx context.Context, uri, database, collection string) (*MongoStore, error) {
	if database == "" {
		database = "example"
	}
	if collection == "" {
		collection = "orders"
	}

	client, err := mongo.Connect(ctx, options.Client().
		ApplyURI(uri).
		// A short selection timeout keeps startup honest: an unreachable host
		// reports a failure instead of hanging for the default 30s.
		SetServerSelectionTimeout(5*time.Second).
		SetMonitor(otelmongo.NewMonitor()),
	)
	if err != nil {
		return nil, fmt.Errorf("data: connect mongo: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx, nil); err != nil {
		_ = client.Disconnect(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("data: ping mongo: %w", err)
	}

	slog.InfoContext(ctx, "mongo connected", "database", database, "collection", collection)
	return &MongoStore{client: client, coll: client.Database(database).Collection(collection)}, nil
}

// Save writes one document. The operation's ctx is what parents the span;
// client.Connect's context only covers the handshake.
func (m *MongoStore) Save(ctx context.Context, doc any) error {
	if _, err := m.coll.InsertOne(ctx, doc); err != nil {
		return fmt.Errorf("data: mongo insert: %w", err)
	}
	return nil
}

// FindOne returns one document matching filter into out.
func (m *MongoStore) FindOne(ctx context.Context, filter map[string]any, out any) error {
	if err := m.coll.FindOne(ctx, filter).Decode(out); err != nil {
		return fmt.Errorf("data: mongo find: %w", err)
	}
	return nil
}

// Close disconnects. The context must not be the cancelled run context, or the
// disconnect fails silently and the process lingers.
func (m *MongoStore) Close(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = m.client.Disconnect(ctx)
}
