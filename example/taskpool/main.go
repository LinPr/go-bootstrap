// Command taskpool is the expected end state of the /go-bootstrap:taskpool
// skill: bounded parallel fan-out with results returned in submission order.
//
// Run it from the example module:
//
//	cd example && go run ./taskpool
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/LinPr/go-bootstrap/task"
)

// fetchResult is the caller-defined result type. The pool is generic, so each
// task can return whatever the call site needs.
type fetchResult struct {
	ID    int
	Value string
	Err   error
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))

	fanOut()
	withCancellation()
}

// fanOut shows the normal shape: submit every task, call Run once, and read
// the results by submission index. Workers cap the concurrency; the pool does
// not start any goroutine until Run is called.
func fanOut() {
	const (
		workers = 3
		tasks   = 8
	)

	var inFlight atomic.Int32
	var peak atomic.Int32

	pool := task.NewTaskPool[fetchResult](workers)

	for i := range tasks {
		pool.Submit(func(ctx context.Context) fetchResult {
			current := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				observed := peak.Load()
				if current <= observed || peak.CompareAndSwap(observed, current) {
					break
				}
			}

			// Stand-in for an HTTP, gRPC or database call. The context is the
			// one passed to Run, so cancellation reaches every task.
			select {
			case <-time.After(time.Duration(20+i*5) * time.Millisecond):
				return fetchResult{ID: i, Value: fmt.Sprintf("result-%d", i)}
			case <-ctx.Done():
				return fetchResult{ID: i, Err: ctx.Err()}
			}
		})
	}

	results := pool.Run(context.Background())

	slog.Info("fan-out finished",
		"workers", workers,
		"tasks", len(results),
		"peak_concurrency", peak.Load(),
	)
	for _, r := range results {
		slog.Info("task result", "id", r.ID, "value", r.Value, "err", r.Err)
	}
	if got := peak.Load(); got > workers {
		slog.Error("pool exceeded its worker limit", "peak", got, "workers", workers)
		os.Exit(1)
	}
}

// withCancellation shows what a canceled Run returns: results keeps its length,
// and every task the workers did not reach stays at T's zero value. The caller
// must check ctx.Err() and/or the zero values; Run does not report an error.
func withCancellation() {
	pool := task.NewTaskPool[string](2)

	for i := range 6 {
		pool.Submit(func(ctx context.Context) string {
			select {
			case <-time.After(100 * time.Millisecond):
				return fmt.Sprintf("done-%d", i)
			case <-ctx.Done():
				return ""
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	results := pool.Run(ctx)

	completed := 0
	for _, r := range results {
		if r != "" {
			completed++
		}
	}

	slog.Info("run with timeout",
		"ctx_err", ctx.Err(),
		"completed", completed,
		"zero_values", len(results)-completed,
	)
}
