# go-bootstrap/task

A concurrent task pool for Go, with bounded queues, subpools, groups and
OpenTelemetry metrics.

## Installation

```bash
go get github.com/LinPr/go-bootstrap/task
```

## Features

- A fixed concurrency limit, adjustable at runtime with `Resize`
- Optional bounded queue: submitters wait for room, or fail fast with
  `ErrQueueFull`
- Values and errors reported per task through `Task` and `ResultTask` handles
- Subpools that borrow the parent's workers under a tighter limit
- Groups that cancel their pending tasks as soon as one fails
- Metrics through `go.opentelemetry.io/otel/metric`
- Panics are recovered and reported as `ErrPanic` instead of crashing the process

## Usage

Run tasks and wait for the outcome:

```go
pool := task.NewPool(4) // at most 4 tasks at once
defer pool.StopAndWait()

handle := pool.Submit(func() {
    doWork()
})

if err := handle.Wait(); err != nil {
    log.Println("task failed:", err)
}
```

Tasks that produce a value use `NewResultPool`:

```go
pool := task.NewResultPool[int](4)
defer pool.StopAndWait()

handle := pool.SubmitErr(func() (int, error) {
    return fetchCount()
})

count, err := handle.Wait()
```

## Bounded queues

By default the queue is unbounded and `Submit` only returns once the task is
accepted. `WithQueueSize` caps how many tasks may wait for a worker; `Submit`
then blocks until there is room, unless `WithNonBlocking` is set, in which case
it returns `ErrQueueFull` immediately.

```go
// At most 100 queued tasks; a full queue rejects instead of blocking.
pool := task.NewPool(4, task.WithQueueSize(100), task.WithNonBlocking(true))

if err := pool.Go(func() { doWork() }); errors.Is(err, task.ErrQueueFull) {
    // handle backpressure
}
```

`WithQueueSize(0)` removes the queue, so a submission only succeeds when a
worker is free at that instant.

## Fire and forget

`Go` submits a task and drops the handle, which is all a caller that only cares
about execution needs:

```go
if err := pool.Go(func() { doWork() }); err != nil {
    log.Println("pool is not accepting work:", err)
}
```

## Groups

A group is waited on as a unit. The first failing task cancels the group, so
tasks that have not started are skipped, while the running ones are allowed to
finish:

```go
group := pool.NewGroup()

for _, url := range urls {
    url := url
    group.SubmitErr(func() error { return fetch(url) })
}

if err := group.Wait(); err != nil {
    log.Println("first failure:", err)
}
```

`ResultGroup` keeps the results indexed by submission order, so the values line
up with the functions even though they finish out of order:

```go
group := resultPool.NewGroup()
group.SubmitErr(func() (int, error) { return fetchA() })
group.SubmitErr(func() (int, error) { return fetchB() })

values, err := group.Wait() // values[0] is fetchA's, values[1] is fetchB's
```

A task skipped because the group was canceled leaves the zero value in its slot.

## Subpools

A subpool runs its tasks on the parent's workers but keeps its own, lower
concurrency limit. It inherits the parent's context and queue settings:

```go
parent := task.NewPool(32)
defer parent.StopAndWait()

// At most 4 of the parent's workers run these tasks.
reports := parent.NewSubpool(4)
reports.Go(generateReport)
```

## Contexts

`WithContext` ties the pool to a context: once it is canceled, queued tasks are
skipped instead of executed and the pool stops accepting work.

```go
pool := task.NewPool(4, task.WithContext(ctx))
```

A skipped task reports the pool's cancellation cause, so `Wait` returns
`context.Canceled` or `context.DeadlineExceeded` rather than a pool-specific
error. `ErrContextCanceled` never reaches the caller: it is the marker the pool
uses internally to count the skip in `CanceledTasks` and `task.canceled`
instead of `FailedTasks`.

```go
if err := handle.Wait(); errors.Is(err, context.Canceled) {
    // the task never ran because the pool context was canceled
}
```

## Resizing

`Resize` changes the concurrency limit without restarting the pool. A value of
`0` removes the limit entirely, and shrinking lets the surplus workers retire as
they finish:

```go
pool.Resize(8)
pool.Resize(0) // unbounded
```

## Stopping

`Stop` rejects further submissions and lets the accepted tasks drain. It returns
a `Task` that completes once the pool is drained, which `StopAndWait` waits on:

```go
pool.StopAndWait()
```

Stopping is safe from any goroutine, including from inside a task.

## Metrics

Pools report through the global OpenTelemetry meter provider, so metrics appear
as soon as the application configures one. Pass `WithMeterProvider` to use a
provider other than the global one, and `WithMetricAttributes` to tell pools
apart:

```go
pool := task.NewPool(4,
    task.WithMeterProvider(provider),
    task.WithMetricAttributes(attribute.String("pool", "reports")),
)
```

| Instrument | Type | Meaning |
| ---------- | ---- | ------- |
| `task.submitted` | counter | submissions received, including the ones dropped later |
| `task.successful` | counter | tasks that finished without an error |
| `task.failed` | counter | tasks that failed, including recovered panics |
| `task.canceled` | counter | queued tasks skipped after cancellation |
| `task.dropped` | counter | submissions rejected because the queue was full or the pool was stopped |
| `task.workers.running` | gauge | workers executing a task right now |
| `task.queued` | gauge | tasks waiting for a worker |

## Inspection

Pools expose the counters directly, which is convenient in tests and health
checks: `SubmittedTasks`, `SuccessfulTasks`, `FailedTasks`, `CanceledTasks`,
`DroppedTasks`, `CompletedTasks`, `RunningWorkers` and `WaitingTasks`.

## Errors

| Error | Meaning |
| ----- | ------- |
| `ErrQueueFull` | the queue was full and the pool is non-blocking |
| `ErrPoolStopped` | the pool had stopped or was stopping |
| `ErrContextCanceled` | a task was skipped because the context was canceled; the pool uses it for accounting, so it does not reach a caller |
| `ErrGroupStopped` | the group was stopped through `Stop` |
| `ErrPanic` | the task panicked; the panic value is joined into the error |

## Default pool

Package-level helpers run on a shared unbounded pool: `Submit`, `SubmitErr`,
`Go`, `NewGroup` and `NewSubpool`.

## Test

```bash
cd task && go test -race ./...
```

## Architecture

### Data path: submit → queue → worker → handle

```
  caller
    │
    │  Submit / SubmitErr / Go / TrySubmit / TrySubmitErr
    ▼
┌───────────────────────────────────────────────────────────────┐
│ submit()                                                      │
│   submitted++                                                 │
│   ├─ pool closed ─────────────────▶ ErrPoolStopped            │
│   └─ queue full ─┬─ blocking ─────▶ wait on submitWaiters     │
│                  └─ non-blocking ─▶ ErrQueueFull, dropped++   │
└──────────────────────────────┬────────────────────────────────┘
                               │ push
                               ▼
┌───────────────────────────────────────────────────────────────┐
│ pending *queue[submission]   ring buffer, doubles when full   │
│   head ─▶ [ sub ][ sub ][ sub ] …                (FIFO)       │
└──────────────────────────────┬────────────────────────────────┘
                               │ pop
        ┌──────────────────────┼──────────────────────┐
        ▼                      ▼                      ▼
┌───────────────┐      ┌───────────────┐      ┌───────────────┐
│   worker #1   │      │   worker #2   │  …   │   worker #N   │
│   goroutine   │      │   goroutine   │      │   goroutine   │
└───────┬───────┘      └───────┬───────┘      └───────┬───────┘
        └──────────────────────┼──────────────────────┘
                               │ submission() error
                               ▼
┌───────────────────────────────────────────────────────────────┐
│ complete(err)                                                 │
│   nil                → successful++                           │
│   ErrContextCanceled → canceled++                             │
│   otherwise          → failed++   (panic → ErrPanic)          │
└──────────────────────────────┬────────────────────────────────┘
                               │ settle(value, err)
                               ▼
                   ┌───────────────────────┐
                   │ Task / ResultTask     │──▶ Wait() (R, error)
                   │ cancel-cause context  │
                   └───────────────────────┘
```

`workerCount` is an atomic counter: a worker retires when the queue is empty or
when `Resize` shrank the limit below the current count. A `runtime.Goexit` inside
a task is caught by the worker's `defer`, which accounts for the lost task and
promotes a new worker so the queue keeps moving.

### Subpool: borrows the parent's workers

```
  parent := NewPool(32)

    child := parent.NewSubpool(4)
      │   inherits: parent ctx, queueSize, nonBlocking,
      │             meterProvider, attributes
      ▼
  ┌──────────────────────────────────┐
  │ child.pending *queue[submission] │  the child owns the limit,
  │ maxConcurrency = 4               │  the parent owns the goroutines
  └────────────────┬─────────────────┘
                   │ pop
                   ▼
     parent.submit(subpoolSubmission(s))
                   │
                   ▼
  ┌────────────────────────────────────────────────────┐
  │ one of the parent's 32 workers                     │
  │   runs the child submission, then hands the next   │
  │   one back to the parent instead of holding the    │
  │   worker                                           │
  └────────────────────────────────────────────────────┘
```

The child enforces its own `maxConcurrency` on the tasks it queues, while the
parent caps the total goroutines. Killing the parent context stops both.

### Group: one unit of work

```
  group := pool.NewGroup()
    │
    │  Submit(fn) ─▶ pool.submit(groupCore.submission(index, fn))
    ▼
┌───────────────────────────────────────────────────────────────┐
│ groupCore.submission(index, fn)                               │
│   ├─ group ctx canceled ─▶ settle(index, zero, canceled)      │
│   └─ invokeTask ────────▶ settle(index, value, err)           │
└──────────────────────────────┬────────────────────────────────┘
                               │ settle
                               ▼
┌───────────────────────────────────────────────────────────────┐
│ groupCore.settle()                                            │
│   results[index] = value            (slot = submission order) │
│   first non-cancellation error ─▶ firstErr, then cancel group │
│   settled++ ; close(changed) ; changed = make(chan struct{})  │
└──────────────────────────────┬────────────────────────────────┘
                               │
              ┌────────────────┴────────────────┐
              ▼                                 ▼
  ┌───────────────────────┐         ┌───────────────────────┐
  │ Wait()                │         │ Done()                │
  │ waitFor(count)        │         │ closes when settled   │
  │ blocks until settled  │         │ == count, or canceled │
  └───────────┬───────────┘         └───────────────────────┘
              ▼
  []R in submission order + the first error
```

`Wait` always waits for the tasks that already started, so it never returns while
work is still mutating shared state. `Done` is the cheaper signal and closes as
soon as the group is canceled.

### Files

| File | Responsibility |
| ---- | -------------- |
| `pool.go` | the pool struct, workers, submit path, `Resize`, `Stop` |
| `queue.go` | the growable ring buffer behind `pending` |
| `handle.go` | `Task` / `ResultTask` handles on `context.WithCancelCause` |
| `work.go` | `submission`, the queued unit, and its adapters |
| `result.go` | `ResultPool[R]` |
| `group.go` | `Group` / `ResultGroup[R]` |
| `metrics.go` | the OTel counters and observable gauges |
| `options.go` | the `Option` set |
| `errors.go` | the exported error values |
| `default.go` | the package-level shared pool |

