package task

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// Unbounded removes the queue limit: submissions never block and never fail
	// unless the pool is stopped.
	Unbounded = math.MaxInt

	// DefaultQueueSize is the queue limit of a pool created without WithQueueSize.
	DefaultQueueSize = Unbounded

	// DefaultNonBlocking is the value used when WithNonBlocking is omitted.
	DefaultNonBlocking = false
)

// Reasons the worker loop hands control back to itself.
var (
	errQueueEmpty         = errors.New("queue is empty")
	errMaxConcurrencyKept = errors.New("max concurrency reached")
)

// BasePool is the part of a pool that reports state instead of accepting work.
type BasePool interface {
	// RunningWorkers reports how many workers are executing a task right now.
	RunningWorkers() int64

	// SubmittedTasks reports how many submissions the pool received, including
	// the ones it dropped or has not run yet.
	SubmittedTasks() uint64

	// WaitingTasks reports how many submissions are still queued.
	WaitingTasks() uint64

	// FailedTasks reports how many tasks finished with an error.
	FailedTasks() uint64

	// SuccessfulTasks reports how many tasks finished without an error.
	SuccessfulTasks() uint64

	// CompletedTasks reports how many tasks finished, successfully or not.
	// Tasks skipped because the pool context was canceled are not counted.
	CompletedTasks() uint64

	// DroppedTasks reports how many submissions were rejected because the queue
	// was full or the pool had stopped.
	DroppedTasks() uint64

	// CanceledTasks reports how many queued tasks were skipped because the pool
	// context was canceled before a worker reached them.
	CanceledTasks() uint64

	// MaxConcurrency reports the maximum number of workers that may run at once.
	MaxConcurrency() int

	// QueueSize reports the configured queue limit.
	QueueSize() int

	// NonBlocking reports whether a full queue rejects a submission instead of
	// making it wait.
	NonBlocking() bool

	// Context returns the pool context. Canceling it skips queued tasks.
	Context() context.Context

	// Stop rejects further submissions and completes once every accepted task
	// has finished. The returned task's Wait reports nil.
	Stop() Task

	// StopAndWait is Stop followed by Wait.
	StopAndWait()

	// Stopped reports whether the pool has been stopped or its context canceled.
	Stopped() bool

	// Resize changes the maximum concurrency. A value of 0 removes the limit.
	Resize(maxConcurrency int)
}

// Pool runs tasks on a bounded set of workers.
type Pool interface {
	BasePool

	// Go submits a task and discards its outcome, reporting only whether the
	// submission was accepted.
	Go(task func()) error

	// Submit runs task, reporting its outcome through the returned handle.
	Submit(task func()) Task

	// SubmitErr is Submit for a task that can fail.
	SubmitErr(task func() error) Task

	// TrySubmit never blocks: it reports false when the task was not accepted.
	TrySubmit(task func()) (Task, bool)

	// TrySubmitErr never blocks: it reports false when the task was not accepted.
	TrySubmitErr(task func() error) (Task, bool)

	// NewSubpool creates a pool whose tasks run on this pool's workers, limited
	// to its own maxConcurrency.
	NewSubpool(maxConcurrency int, options ...Option) Pool

	// NewGroup creates a group of tasks that is waited on as a unit.
	NewGroup() TaskGroup

	// NewGroupContext creates a group bound to ctx instead of the pool context.
	NewGroupContext(ctx context.Context) TaskGroup
}

// job is a queued unit of work. It reports how the task ended so the worker can
// account for it.
type job func() error

// pool is the state shared by Pool and ResultPool.
type pool struct {
	mu             sync.Mutex
	parent         *pool
	ctx            context.Context
	cancel         context.CancelCauseFunc
	nonBlocking    bool
	panicRecovery  bool
	maxConcurrency int
	queueSize      int
	closed         atomic.Bool
	workerCount    atomic.Int64
	workerWG       sync.WaitGroup
	submitWaiters  chan struct{}
	tasks          *queue[job]
	stopped        chan struct{}
	stopOnce       sync.Once

	submitted  atomic.Uint64
	successful atomic.Uint64
	failed     atomic.Uint64
	dropped    atomic.Uint64
	canceled   atomic.Uint64

	meterProvider metric.MeterProvider
	attributes    []attribute.KeyValue
	metrics       *metrics
}

// Context returns the pool context.
func (p *pool) Context() context.Context {
	return p.ctx
}

// Stopped reports whether the pool refuses further work.
func (p *pool) Stopped() bool {
	return p.closed.Load() || p.ctx.Err() != nil
}

// MaxConcurrency returns the current concurrency limit.
func (p *pool) MaxConcurrency() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.maxConcurrency
}

// QueueSize returns the configured queue limit.
func (p *pool) QueueSize() int {
	return p.queueSize
}

// NonBlocking reports whether a full queue rejects submissions.
func (p *pool) NonBlocking() bool {
	return p.nonBlocking
}

// RunningWorkers returns the number of active workers.
func (p *pool) RunningWorkers() int64 {
	return p.workerCount.Load()
}

// SubmittedTasks returns the number of submissions received.
func (p *pool) SubmittedTasks() uint64 {
	return p.submitted.Load()
}

// WaitingTasks returns the number of queued submissions.
func (p *pool) WaitingTasks() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()

	return uint64(p.tasks.len())
}

// FailedTasks returns the number of tasks that failed.
func (p *pool) FailedTasks() uint64 {
	return p.failed.Load()
}

// SuccessfulTasks returns the number of tasks that succeeded.
func (p *pool) SuccessfulTasks() uint64 {
	return p.successful.Load()
}

// CompletedTasks returns the number of tasks that ran to completion.
func (p *pool) CompletedTasks() uint64 {
	return p.successful.Load() + p.failed.Load()
}

// DroppedTasks returns the number of rejected submissions.
func (p *pool) DroppedTasks() uint64 {
	return p.dropped.Load()
}

// CanceledTasks returns the number of queued tasks skipped after cancellation.
func (p *pool) CanceledTasks() uint64 {
	return p.canceled.Load()
}

// Resize changes how many tasks may run at once.
func (p *pool) Resize(maxConcurrency int) {
	if maxConcurrency == 0 {
		maxConcurrency = Unbounded
	}
	if maxConcurrency < 0 {
		panic(errors.New("maxConcurrency must be greater than or equal to 0"))
	}

	p.mu.Lock()

	// After a shrink the workers of the previous limit keep running until their
	// task ends, so only the difference is added, capped by the waiting work.
	newWorkers := min(maxConcurrency-int(p.workerCount.Load()), p.tasks.len())

	p.maxConcurrency = maxConcurrency

	if newWorkers > 0 {
		p.workerCount.Add(int64(newWorkers))
		p.workerWG.Add(newWorkers)
	}

	p.mu.Unlock()

	for range newWorkers {
		p.launchWorker(nil)
	}
}

// Go submits a task whose outcome is discarded.
func (p *pool) Go(task func()) error {
	return p.submit(errorJob(p, task, nil), p.nonBlocking)
}

// Submit runs task and returns a handle to its outcome.
func (p *pool) Submit(task func()) Task {
	handle, _ := p.submitTask(task, p.nonBlocking)
	return handle
}

// SubmitErr runs task and returns a handle to its error.
func (p *pool) SubmitErr(task func() error) Task {
	handle, _ := p.submitFailure(task, p.nonBlocking)
	return handle
}

// TrySubmit is Submit without waiting for room in the queue.
func (p *pool) TrySubmit(task func()) (Task, bool) {
	return p.submitTask(task, true)
}

// TrySubmitErr is SubmitErr without waiting for room in the queue.
func (p *pool) TrySubmitErr(task func() error) (Task, bool) {
	return p.submitFailure(task, true)
}

// NewSubpool creates a pool that borrows this pool's workers.
func (p *pool) NewSubpool(maxConcurrency int, options ...Option) Pool {
	return newPool(maxConcurrency, p, options...)
}

// NewGroup creates a task group bound to the pool context.
func (p *pool) NewGroup() TaskGroup {
	return newTaskGroup(p, p.ctx)
}

// NewGroupContext creates a task group bound to ctx.
func (p *pool) NewGroupContext(ctx context.Context) TaskGroup {
	return newTaskGroup(p, ctx)
}

// submitTask wraps task in a handle, then submits it.
func (p *pool) submitTask(task func(), nonBlocking bool) (Task, bool) {
	if p.Stopped() {
		return stoppedTask, false
	}

	handle, resolve := newTask(p.ctx)

	if err := p.submit(errorJob(p, task, resolve), nonBlocking); err != nil {
		resolve(err)
		return handle, false
	}

	return handle, true
}

// submitFailure is submitTask for a task that reports its own error.
func (p *pool) submitFailure(task func() error, nonBlocking bool) (Task, bool) {
	if p.Stopped() {
		return stoppedTask, false
	}

	handle, resolve := newTask(p.ctx)

	if err := p.submit(failureJob(p, task, resolve), nonBlocking); err != nil {
		resolve(err)
		return handle, false
	}

	return handle, true
}

// submit accounts for a submission and enqueues its job.
func (p *pool) submit(job job, nonBlocking bool) error {
	p.submitted.Add(1)
	p.metrics.add(p.ctx, p.metrics.submitted)

	var err error
	if nonBlocking {
		err = p.trySubmit(job)
	} else {
		err = p.blockingSubmit(job)
	}

	if err != nil {
		p.dropped.Add(1)
		p.metrics.add(p.ctx, p.metrics.dropped)
	}

	return err
}

// blockingSubmit retries until the job is queued, the pool stops, or its
// context is canceled.
func (p *pool) blockingSubmit(job job) error {
	for {
		err := p.trySubmit(job)
		if !errors.Is(err, ErrQueueFull) {
			return err
		}

		// A worker frees a slot and pokes this channel; the pool stopping does
		// the same through the context.
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-p.submitWaiters:
		}
	}
}

// trySubmit queues job, launching a worker when one is available.
func (p *pool) trySubmit(job job) error {
	p.mu.Lock()

	// Checked under the mutex so the stop path cannot start waiting on
	// workerWG while this submission is still about to add to it.
	if p.Stopped() {
		p.mu.Unlock()
		return ErrPoolStopped
	}

	queued := p.tasks.len()
	queueEnabled := p.queueSize != 0

	if queueEnabled && queued >= p.queueSize {
		p.mu.Unlock()
		return ErrQueueFull
	}

	if int(p.workerCount.Load()) >= p.maxConcurrency {
		// Without a queue there is nowhere to park the task, so a busy pool
		// rejects it even in blocking mode.
		if !queueEnabled {
			p.mu.Unlock()
			return ErrQueueFull
		}

		p.tasks.push(job)
		p.mu.Unlock()

		return nil
	}

	p.workerCount.Add(1)
	p.workerWG.Add(1)

	if queued > 0 {
		// Keep FIFO order: the new job goes to the back of the queue and the
		// worker starts with the oldest one.
		p.tasks.push(job)
		job, _ = p.tasks.pop()
	}

	p.mu.Unlock()

	p.launchWorker(job)

	// One slot was just consumed, but the queue may still have room, so wake
	// another submitter.
	p.notifySubmitWaiter()

	return nil
}

// launchWorker starts a worker for job, directly or through the parent pool when
// this is a subpool.
func (p *pool) launchWorker(job job) {
	if p.parent == nil {
		go p.worker(job)
		return
	}

	// A subpool owns no goroutines: it hands the task to a parent worker, which
	// then chains the next queued task through the parent as well.
	_ = p.parent.submit(p.subpoolJob(job), p.nonBlocking)
}

// worker drains the queue until it is empty or the pool shrank below the
// current worker count.
func (p *pool) worker(job job) {
	exitedNormally := false

	defer func() {
		if exitedNormally {
			return
		}

		// runtime.Goexit skips the task's own bookkeeping, so account for the
		// lost task and replace the worker to keep the queue moving.
		p.complete(errAbnormalExit)

		next, err := p.readTask()
		if err != nil {
			return
		}

		p.launchWorker(next)
		p.notifySubmitWaiter()
	}()

	for {
		if job != nil {
			p.complete(job())
		}

		next, err := p.readTask()
		if err != nil {
			exitedNormally = true
			return
		}

		job = next
	}
}

// subpoolJob runs one subpool task on a parent worker, then continues with the
// next queued task by submitting it to the parent again.
func (p *pool) subpoolJob(job job) job {
	return func() (err error) {
		exitedNormally := false

		defer func() {
			if exitedNormally {
				return
			}

			p.complete(errAbnormalExit)

			if next, readErr := p.readTask(); readErr == nil {
				p.launchWorker(next)
			}
		}()

		if job != nil {
			p.complete(job())
		}

		exitedNormally = true

		for {
			next, readErr := p.readTask()
			if readErr != nil {
				return nil
			}

			if err := p.parent.submit(p.subpoolJob(next), p.nonBlocking); err == nil {
				return nil
			}

			// The parent refuses work, so this task will never run. Keep reading
			// so the workers already started can retire.
			err = errors.Join(ErrContextCanceled, ErrPoolStopped)
			p.complete(err)
		}
	}
}

// readTask hands the next queued job to the calling worker.
func (p *pool) readTask() (job, error) {
	p.mu.Lock()

	if p.tasks.len() == 0 {
		p.retireWorker()
		p.mu.Unlock()
		p.notifySubmitWaiter()

		return nil, errQueueEmpty
	}

	if int(p.workerCount.Load()) > p.maxConcurrency {
		// Resize shrank the pool: this worker is surplus to requirements.
		p.retireWorker()
		p.mu.Unlock()

		return nil, errMaxConcurrencyKept
	}

	next, _ := p.tasks.pop()
	p.mu.Unlock()

	p.notifySubmitWaiter()

	return next, nil
}

// retireWorker drops the calling worker from the running count.
func (p *pool) retireWorker() {
	p.workerCount.Add(-1)
	p.workerWG.Done()
}

// notifySubmitWaiter wakes one blocked submitter.
//
// The channel holds a single value: a waiter is only interested in the fact that
// room may exist, and a buffered send cannot deadlock when a worker signals
// before a submitter starts reading.
func (p *pool) notifySubmitWaiter() {
	select {
	case p.submitWaiters <- struct{}{}:
	default:
	}
}

// complete accounts for one finished task.
func (p *pool) complete(err error) {
	switch {
	case err == nil:
		p.successful.Add(1)
		p.metrics.add(p.ctx, p.metrics.successful)
	case errors.Is(err, ErrContextCanceled):
		p.canceled.Add(1)
		p.metrics.add(p.ctx, p.metrics.canceled)
	default:
		p.failed.Add(1)
		p.metrics.add(p.ctx, p.metrics.failed)
	}
}

// Stop rejects further submissions and completes once the pool has drained.
func (p *pool) Stop() Task {
	p.stopOnce.Do(func() {
		// Setting closed under the mutex closes the window where a submission
		// could add to workerWG after the wait below has started.
		p.mu.Lock()
		p.closed.Store(true)
		p.mu.Unlock()

		go func() {
			defer close(p.stopped)

			// Workers exit only once the queue is empty, so this also covers
			// every accepted task.
			p.workerWG.Wait()

			p.metrics.close()

			// Canceling last resolves the handles of tasks a runtime.Goexit
			// killed, which would otherwise block in Wait forever.
			p.cancel(ErrPoolStopped)
		}()
	})

	return stopTask{p.stopped}
}

// StopAndWait stops the pool and waits for it to drain.
func (p *pool) StopAndWait() {
	p.Stop().Wait()
}

// stopTask reports pool shutdown through the pool's own channel.
type stopTask struct {
	done <-chan struct{}
}

// Done is closed once the pool has drained.
func (s stopTask) Done() <-chan struct{} {
	return s.done
}

// Wait blocks until the pool has drained.
func (s stopTask) Wait() error {
	<-s.done
	return nil
}

// invokeTask calls fn, turning a panic into ErrPanic when recovery is enabled.
func invokeTask[R any](panicRecovery bool, fn func() (R, error)) (out R, err error) {
	if !panicRecovery {
		return fn()
	}

	defer func() {
		if r := recover(); r != nil {
			var zero R
			out, err = zero, panicErr(r)
		}
	}()

	return fn()
}

// panicErr wraps a recovered panic with the stack that produced it.
func panicErr(r any) error {
	if err, ok := r.(error); ok {
		return fmt.Errorf("%w: %w, %s", ErrPanic, err, debug.Stack())
	}

	return fmt.Errorf("%w: %v, %s", ErrPanic, r, debug.Stack())
}

// newPool builds a pool, subpool included.
func newPool(maxConcurrency int, parent *pool, options ...Option) *pool {
	p := &pool{
		ctx:            context.Background(),
		nonBlocking:    DefaultNonBlocking,
		panicRecovery:  true,
		queueSize:      DefaultQueueSize,
		submitWaiters:  make(chan struct{}, 1),
		tasks:          newQueue[job](),
		stopped:        make(chan struct{}),
		meterProvider:  otel.GetMeterProvider(),
		maxConcurrency: maxConcurrency,
	}

	if parent != nil {
		if maxConcurrency > parent.MaxConcurrency() {
			panic(fmt.Errorf("maxConcurrency cannot be greater than the parent pool's maxConcurrency (%d)", parent.MaxConcurrency()))
		}

		p.parent = parent
		p.ctx = parent.Context()
		p.queueSize = parent.queueSize
		p.nonBlocking = parent.nonBlocking
		p.panicRecovery = parent.panicRecovery
		p.meterProvider = parent.meterProvider
		p.attributes = append(p.attributes, parent.attributes...)
	}

	// Zero means "as many as the pool above allows".
	if maxConcurrency == 0 {
		if parent != nil {
			maxConcurrency = parent.MaxConcurrency()
		} else {
			maxConcurrency = Unbounded
		}
	}

	if maxConcurrency < 0 {
		panic(errors.New("maxConcurrency must be greater than or equal to 0"))
	}

	p.maxConcurrency = maxConcurrency

	for _, option := range options {
		option(p)
	}

	p.ctx, p.cancel = context.WithCancelCause(p.ctx)

	p.metrics = newMetrics(p.meterProvider, p.attributes)
	p.metrics.observeRunningWorkers(p)

	return p
}

// NewPool creates a pool that runs at most maxConcurrency tasks at once. A value
// of 0 removes the limit.
func NewPool(maxConcurrency int, options ...Option) Pool {
	return newPool(maxConcurrency, nil, options...)
}
