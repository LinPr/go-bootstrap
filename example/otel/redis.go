package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
)

// runRedisDemo instruments the official redis client with redisotel.
//
// redisotel installs two independent pieces on a client that already exists:
// InstrumentTracing adds a hook that opens a span per command, InstrumentMetrics
// adds one that records command counters and latency. Neither touches the call
// sites, so a service only adds two calls where it already builds the client.
//
// The instrumented client must be the one the service keeps: the hooks live on
// that client, not on the package, so a second client built elsewhere stays
// uninstrumented.
func runRedisDemo(ctx context.Context) error {
	// miniredis is an in-process server, so the demo needs no Docker. A real
	// service passes its own address from configuration instead.
	server, err := miniredis.Run()
	if err != nil {
		return fmt.Errorf("start fake redis: %w", err)
	}
	defer server.Close()

	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close() //nolint:errcheck // best effort on shutdown

	if err := redisotel.InstrumentTracing(client,
		// Statement capture records the full command including values, which is
		// what a debugging session wants and what a privacy review rejects.
		redisotel.WithDBStatement(false),
	); err != nil {
		return fmt.Errorf("instrument redis tracing: %w", err)
	}
	if err := redisotel.InstrumentMetrics(client); err != nil {
		return fmt.Errorf("instrument redis metrics: %w", err)
	}

	// Ping first, so a wrong address fails with a clear message instead of a
	// confusing span carrying only an error status.
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		return fmt.Errorf("redis ping: %w", err)
	}

	// The context must come from the caller: the hook reads it to parent the
	// span. context.Background() here would produce an orphan trace.
	key := "demo:counter"
	if err := client.Incr(ctx, key).Err(); err != nil {
		return fmt.Errorf("redis incr: %w", err)
	}
	value, err := client.Get(ctx, key).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("redis get: %w", err)
	}

	slog.InfoContext(ctx, "redis demo finished", "key", key, "value", value)
	return nil
}
