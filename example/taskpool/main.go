// Command taskpool demonstrates the go-bootstrap task pool: bounded parallel
// fan-out where each result is reported through its own handle.
//
// Run it from the example module:
//
//	cd example && go run ./taskpool
package main

import (
	"context"
	"errors"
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
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))

	fanOut()
	withCancellation()
	withGroup()
}

// fanOut shows the normal shape: one handle per task, waited on for the result.
// The pool caps the concurrency and keeps the peak under that cap.
func fanOut() {
	const (
		workers = 3
		tasks   = 8
	)

	var inFlight, peak atomic.Int64

	pool := task.NewResultPool[fetchResult](workers)
	defer pool.StopAndWait()

	handles := make([]task.ResultTask[fetchResult], 0, tasks)
	for i := range tasks {
		handles = append(handles, pool.Submit(func() fetchResult {
			current := inFlight.Add(1)
			defer inFlight.Add(-1)

			for {
				observed := peak.Load()
				if current <= observed || peak.CompareAndSwap(observed, current) {
					break
				}
			}

			// Stand-in for an HTTP, gRPC or database call.
			time.Sleep(time.Duration(20+i*5) * time.Millisecond)

			return fetchResult{ID: i, Value: fmt.Sprintf("result-%d", i)}
		}))
	}

	for _, handle := range handles {
		result, err := handle.Wait()
		if err != nil {
			slog.Error("task failed", "err", err)
			os.Exit(1)
		}

		slog.Info("task result", "id", result.ID, "value", result.Value)
	}

	slog.Info("fan-out finished",
		"workers", workers,
		"submitted", tasks,
		"peak_concurrency", peak.Load(),
	)

	if got := peak.Load(); got > workers {
		slog.Error("pool exceeded its worker limit", "peak", got, "workers", workers)
		os.Exit(1)
	}
}

// withCancellation shows what a canceled pool does: queued tasks are skipped
// instead of executed, and their handles report ErrContextCanceled.
func withCancellation() {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	pool := task.NewResultPool[string](2, task.WithContext(ctx))
	defer pool.StopAndWait()

	handles := make([]task.ResultTask[string], 0, 6)
	for i := range 6 {
		handles = append(handles, pool.Submit(func() string {
			select {
			case <-time.After(100 * time.Millisecond):
				return fmt.Sprintf("done-%d", i)
			case <-ctx.Done():
				return ""
			}
		}))
	}

	var completed, canceled int
	for _, handle := range handles {
		value, err := handle.Wait()
		switch {
			// A skipped task reports the pool context's own cause, not a
			// pool-specific error.
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			canceled++
		case err != nil:
			slog.Error("task failed", "err", err)
		case value != "":
			completed++
		}
	}

	slog.Info("run with timeout",
		"ctx_err", ctx.Err(),
		"submitted", len(handles),
		"completed", completed,
		"canceled", canceled,
	)
}

// withGroup shows the group API: results come back in submission order, and the
// first failure stops the tasks that have not started yet.
func withGroup() {
	pool := task.NewResultPool[int](4)
	defer pool.StopAndWait()

	group := pool.NewGroup()
	for i := range 5 {
		group.Submit(func() int {
			time.Sleep(time.Duration(5*(5-i)) * time.Millisecond)

			return i * i
		})
	}

	values, err := group.Wait()
	if err != nil {
		slog.Error("group failed", "err", err)
		return
	}

	slog.Info("group finished", "results", values)
}
