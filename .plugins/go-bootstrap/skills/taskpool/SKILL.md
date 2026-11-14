---
name: taskpool
description: Use the generic worker pool from github.com/LinPr/go-bootstrap/task to run a batch of closures concurrently with a fixed number of workers and results in submission order. Use when the user wants bounded concurrency for a fan-out, asks for a worker pool, or wants to replace ad-hoc goroutine+WaitGroup fan-out code.
when_to_use: The service has a slice of independent jobs, needs bounded parallelism, and wants ordered results without hand-rolled channel plumbing.
---

# Adopt the go-bootstrap task pool

`github.com/LinPr/go-bootstrap/task` is a small, generic, in-memory worker pool. It is
not a scheduler, not a queue, and not durable: `Run` starts workers, drains the
submitted tasks, waits, and returns.

## What it does

```go
pool := task.NewTaskPool[int](5) // 5 workers; <=0 is clamped to 1

for i := range 10 {
    v := i
    pool.Submit(func(ctx context.Context) int {
        return v * 2
    })
}

results := pool.Run(context.Background()) // []int, submission order
```

Guarantees:

- Results are written by index, so `results[i]` belongs to the `i`-th `Submit`.
- When the context is cancelled, workers stop and the remaining results stay at the
  zero value. There is no error return — check the context yourself if that matters.
- `Submit` is mutex-guarded, so it is safe to call from several goroutines.

Limits worth stating out loud before recommending it:

- Every task must already be submitted before `Run`. There is no way to add work while
  running, and no backpressure: the job channel is buffered to `len(tasks)` up front.
- `Run` is single-use in practice — it re-drains `p.tasks`, which is never cleared, so
  calling it twice repeats all the work.
- A panic in a task is not recovered; it takes down the process.

## When it fits

- a fixed batch known up front (rows to fetch, URLs to warm, files to hash)
- bounded parallelism over an external resource
- ordered output without building a channel and an index slice by hand

## When it does not

- long-lived consumers, queues, retries, or anything durable
- work discovered while running
- per-task error handling — the generic type is `T` only, so wrap it yourself:
  `func(ctx) result[T]{v, err}`

## With OpenTelemetry

The task receives the parent context, so spans created inside inherit the trace:

```go
results := pool.Run(ctx) // ctx carries the request's span
```

Do not pass `context.Background()` when the tasks should be part of a request trace.
If you use the go-bootstrap `otel` skill in the same service, this is the same `ctx`
that the HTTP or gRPC middleware put the span on.

## Runnable example

`example/taskpool` in the repository shows a bounded fan-out that tracks its peak
concurrency, plus a run whose context expires (ordered results, zero values for the
tasks the workers did not reach):

```bash
go run github.com/LinPr/go-bootstrap/example/taskpool
```

## Go version note

On the `go-1.23` branch the implementation uses `sync.WaitGroup.Add` + `defer Done`;
on `main` it uses `WaitGroup.Go`. This is internal. The exported API —
`NewTaskPool`, `Submit`, `Run` — is identical on both branches, so no branch-specific
code is needed at the call site.
