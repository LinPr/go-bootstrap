package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
)

// Cache is a Redis cache instrumented with redisotel.
//
// redisotel attaches two independent hooks to a client that already exists:
// InstrumentTracing opens a span per command, InstrumentMetrics records command
// counters and latency. Neither changes a call site, so the integration is two
// calls where the client is built.
type Cache struct {
	client *redis.Client
}

// openRedis connects, instruments and pings the cache.
func openRedis(ctx context.Context, addr, password string, db int) (*Cache, error) {
	client := redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: db})

	// The hooks live on this client, not on the package, so this must be the
	// client the service keeps.
	if err := redisotel.InstrumentTracing(client,
		// Statement capture records the full command including values. That is
		// a debugging convenience and a privacy decision; keep it off by default.
		redisotel.WithDBStatement(false),
	); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("data: instrument redis tracing: %w", err)
	}
	if err := redisotel.InstrumentMetrics(client); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("data: instrument redis metrics: %w", err)
	}

	// Ping first, so an unreachable host fails with a clear message rather than
	// a span that carries only an error status.
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("data: redis ping %s: %w", addr, err)
	}

	slog.InfoContext(ctx, "redis cache connected", "addr", addr)
	return &Cache{client: client}, nil
}

// Bump increments a counter and returns the new value. The ctx comes from the
// caller; passing a background context here would start a new trace.
func (c *Cache) Bump(ctx context.Context, key string) (int64, error) {
	n, err := c.client.Incr(ctx, key).Result()
	if err != nil {
		return 0, fmt.Errorf("data: redis incr %s: %w", key, err)
	}
	return n, nil
}

// Get returns a cached value, reporting a miss as ("", false, nil).
func (c *Cache) Get(ctx context.Context, key string) (string, bool, error) {
	v, err := c.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("data: redis get %s: %w", key, err)
	}
	return v, true, nil
}

// Close closes the client.
func (c *Cache) Close() {
	_ = c.client.Close()
}
