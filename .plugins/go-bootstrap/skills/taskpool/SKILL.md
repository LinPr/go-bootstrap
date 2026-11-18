---
name: taskpool
description: Use the generic worker pool from github.com/LinPr/go-bootstrap/task to run closures concurrently with a bounded number of workers, optionally with a bounded queue, task groups, subpools and OpenTelemetry metrics. Use when the user wants bounded concurrency for a fan-out, asks for a worker pool, or wants to replace ad-hoc goroutine+WaitGroup fan-out code.
when_to_use: The service has independent jobs to run concurrently and needs bounded parallelism, per-task error and value reporting, or a group whose pending tasks are cancelled as soon as one fails.
---

# Adopt the go-bootstrap task pool

`github.com/LinPr/go-bootstrap/task` is an in-memory worker pool. It is not a
scheduler, not a durable queue: tasks live in memory, and `Stop` drains the
accepted ones before the pool goes away.

## The two pool kinds

```go
pool := task.NewPool(5)              // tasks that report only an error
pool := task.NewResultPool[T](5)     // tasks that also return a T
```

A concurrency of `0` means "unbounded"; a negative value panics. Both kinds are
ready to use on creation: there is no `Run` step, and `Stop`/`StopAndWait`
release the workers.

## Submitting

```go
handle := pool.Submit(func() { doWork() })          // Task
err := handle.Wait()

handle := resultPool.SubmitErr(func() (T, error) {  // ResultTask
    return fetch(ctx)
})
value, err := handle.Wait()
```

- `Submit`/`SubmitErr` wait for room in the queue when it is bounded.
- `TrySubmit`/`TrySubmitErr` never wait: they report `false` and resolve the
  handle with `ErrQueueFull` when the task was not accepted.
- `Go` submits and drops the handle; use it when only execution matters.

Every rejected submission still returns a usable handle whose `Wait` reports why,
so the caller never has to special-case a nil handle.

## Bounded queues and backpressure

The queue is unbounded by default. Two options tighten it:

```go
pool := task.NewPool(4,
    task.WithQueueSize(100),    // at most 100 waiting tasks
    task.WithNonBlocking(true), // reject instead of blocking the caller
)
```

`WithQueueSize(0)` removes the queue entirely, so a submission only succeeds when
a worker is free at that instant. Use `WithNonBlocking` when the producer is a
request handler that must not block on the pool.

## Task groups

A group is a batch waited on as a unit. The first failing task cancels the group:
queued tasks are skipped, running ones are allowed to finish.

```go
group := pool.NewGroup()
for _, url := range urls {
    url := url
    group.SubmitErr(func() error { return fetch(url) })
}
if err := group.Wait(); err != nil {
    return fmt.Errorf("fetch: %w", err)
}
```

`NewGroupContext(ctx)` binds the group to the caller's context instead of the
pool's. `ResultPool.NewGroup` keeps results indexed by submission order, and a
task skipped by the cancellation leaves the zero value in its slot.

`Wait` always waits for the tasks that already started, so it never returns while
work is still mutating shared state. `Done` closes as soon as the group is
canceled or every task settled, which makes it the right signal for "stop
producing more work".

## Subpools

A subpool runs its tasks on the parent's workers with its own, lower limit:

```go
reports := pool.NewSubpool(4)
```

It inherits the parent's context, queue settings and meter provider. Use it to
carve a fair share of the parent's capacity for one kind of work without creating
a second pool.

## Contexts and cancellation

`WithContext(ctx)` ties the pool to a context. Once it is canceled:

- queued tasks are skipped instead of executed and their handles report
  `ErrContextCanceled`;
- the pool stops accepting submissions (`ErrPoolStopped`);
- tasks already running keep running, so they must honour `ctx` themselves.

Pass a request-scoped context when the work belongs to a request, so a canceled
request does not keep a worker busy. Do not pass `context.Background()` when the
tasks should be part of a request trace or cancellation.

## Panics and errors

| Error | Meaning |
| ----- | ------- |
| `ErrQueueFull` | the queue was full and the pool is non-blocking |
| `ErrPoolStopped` | the pool had stopped or was stopping |
| `ErrContextCanceled` | the task was skipped because the context was canceled |
| `ErrGroupStopped` | the group was stopped through `Stop` |
| `ErrPanic` | the task panicked; check with `errors.Is(err, task.ErrPanic)` |

A panicking task is recovered and reported through its handle as `ErrPanic`
joined with the panic value, so one bad task cannot take the process down or
strand the rest of the batch. `WithoutPanicRecovery()` opts out when the process
should crash instead.

## Metrics

Pools report through the global OpenTelemetry meter provider by default, so
metrics appear as soon as the service configures one:

| Instrument | Type |
| ---------- | ---- |
| `task.submitted`, `task.successful`, `task.failed`, `task.canceled`, `task.dropped` | counters |
| `task.workers.running`, `task.queued` | observable gauges |

Pass `WithMeterProvider(p)` for a specific provider and
`WithMetricAttributes(attribute.String("pool", "reports"))` to tell pools apart in
dashboards. Metrics are free when no provider is configured: the instruments are
created from the no-op provider.

## Stopping

```go
defer pool.StopAndWait()
```

`Stop` rejects further submissions and returns a `Task` that completes once the
accepted tasks drained; `StopAndWait` is the shorthand when the caller does not
need the handle. Stopping is safe from any goroutine, including from inside a
task, which makes `defer pool.StopAndWait()` in `main` a valid shape.

Do not call `StopAndWait` from a task: the pool waits for the running task to
finish, so that task would wait for itself.

## Inspecting a pool

`SubmittedTasks`, `SuccessfulTasks`, `FailedTasks`, `CanceledTasks`,
`DroppedTasks`, `CompletedTasks`, `RunningWorkers` and `WaitingTasks` expose the
counters directly, which is convenient in tests and health checks. `Resize`
changes the concurrency limit at runtime, and `0` removes it.

## Package-level helpers

`task.Submit`, `task.Go`, `task.NewGroup` and `task.NewSubpool` run on a shared
unbounded pool. They are convenient in `main` and one-off scripts; a service
should own its pool so the concurrency limit and metrics attributes are explicit.

## Runnable example

`example/taskpool` in the repository shows a bounded fan-out with per-task
handles, a run whose context expires (the skipped tasks report the context's own
`context.Canceled` / `context.DeadlineExceeded`, never `ErrContextCanceled`),
and a group whose results come back in submission order:

```bash
cd example && go run ./taskpool
```

## Go version note

The module declares `go 1.26.10`. Generic methods require Go 1.27, so the pool
passes type parameters through free functions internally rather than on methods;
this is invisible at the call site.
