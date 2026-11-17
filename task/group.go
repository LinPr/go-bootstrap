package task

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// TaskGroup is a set of tasks waited on together.
//
// The first task that fails cancels the group, so tasks that have not started yet
// are skipped. Tasks already running are allowed to finish.
type TaskGroup interface {
	// Submit adds tasks to the group.
	Submit(tasks ...func()) TaskGroup

	// SubmitErr adds tasks that can fail to the group.
	SubmitErr(tasks ...func() error) TaskGroup

	// Wait blocks until every submitted task settled and returns the first error
	// encountered.
	Wait() error

	// Done is closed once every task submitted so far has settled, the group was
	// stopped, or its context was canceled.
	Done() <-chan struct{}

	// Stop cancels the remaining tasks without interrupting the running ones.
	Stop()

	// Context returns the group context, canceled by the parent, by the first
	// failing task, or by Stop.
	Context() context.Context
}

// ResultTaskGroup is a TaskGroup whose tasks return a value.
type ResultTaskGroup[R any] interface {
	// Submit adds tasks to the group.
	Submit(tasks ...func() R) ResultTaskGroup[R]

	// SubmitErr adds tasks that can fail to the group.
	SubmitErr(tasks ...func() (R, error)) ResultTaskGroup[R]

	// Wait blocks until every submitted task settled and returns the values in
	// submission order. A task that produced no value leaves the zero value.
	Wait() ([]R, error)

	// Done is closed once every task submitted so far has settled, the group was
	// stopped, or its context was canceled.
	Done() <-chan struct{}

	// Stop cancels the remaining tasks without interrupting the running ones.
	Stop()

	// Context returns the group context.
	Context() context.Context
}

// groupCore holds the bookkeeping shared by both group kinds.
type groupCore[R any] struct {
	pool   *pool
	ctx    context.Context
	cancel context.CancelCauseFunc

	// nextIndex numbers the submissions so a result can be stored in the slot
	// matching its position.
	nextIndex atomic.Int64

	mu       sync.Mutex
	results  []R
	firstErr error
	settled  int
	// changed is replaced and closed on every state change, so waiters re-check
	// the state without needing a condition variable.
	changed chan struct{}
}

// newGroupCore wires a group to ctx.
func newGroupCore[R any](p *pool, ctx context.Context) *groupCore[R] {
	groupCtx, cancel := context.WithCancelCause(ctx)

	return &groupCore[R]{
		pool:    p,
		ctx:     groupCtx,
		cancel:  cancel,
		changed: make(chan struct{}),
	}
}

// Context returns the group context.
func (g *groupCore[R]) Context() context.Context {
	return g.ctx
}

// Stop cancels the group, skipping the tasks that have not started.
func (g *groupCore[R]) Stop() {
	g.cancel(ErrGroupStopped)
}

// Wait blocks until count tasks settled and returns the recorded values.
//
// It keeps waiting after the group was canceled or stopped: tasks that already
// started are allowed to finish, and only then does the caller see why the group
// ended.
func (g *groupCore[R]) waitFor(count int) []R {
	g.mu.Lock()
	for g.settled < count {
		changed := g.changed
		g.mu.Unlock()

		<-changed

		g.mu.Lock()
	}

	results := make([]R, len(g.results))
	copy(results, g.results)

	g.mu.Unlock()

	return results
}

// waitUntilSettledOrCanceled blocks until count tasks settled or the group was
// canceled, whichever comes first.
func (g *groupCore[R]) waitUntilSettledOrCanceled(count int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for g.settled < count && g.ctx.Err() == nil {
		changed := g.changed
		g.mu.Unlock()

		select {
		case <-changed:
		case <-g.ctx.Done():
		}

		g.mu.Lock()
	}
}

// submit queues one job per task, keeping each result in its slot.
func (g *groupCore[R]) submit(tasks []func() (R, error)) {
	for _, task := range tasks {
		index := int(g.nextIndex.Add(1) - 1)

		err := g.pool.submit(g.job(index, task), g.pool.nonBlocking)
		if err != nil {
			// The task never ran, so its slot has to settle here.
			g.settle(index, *new(R), err)
		}
	}
}

// job builds the queued unit of work for one group task.
func (g *groupCore[R]) job(index int, task func() (R, error)) job {
	return func() error {
		if err := g.ctx.Err(); err != nil {
			// The group already stopped, so the task is skipped instead of run.
			err = errors.Join(ErrContextCanceled, err)
			g.settle(index, *new(R), err)

			return err
		}

		value, err := invokeTask(g.pool.panicRecovery, task)
		g.settle(index, value, err)

		return err
	}
}

// settle records one finished task and wakes the waiters.
func (g *groupCore[R]) settle(index int, value R, err error) {
	g.mu.Lock()

	for len(g.results) <= index {
		g.results = append(g.results, *new(R))
	}
	g.results[index] = value

	// Only a real failure explains why the group stopped. The tasks canceled by
	// it settle afterwards with a cancellation error, which must not mask the
	// cause that is about to be reported.
	if err != nil && g.firstErr == nil && !isCancellation(err) {
		g.firstErr = err
	}

	g.settled++
	close(g.changed)
	g.changed = make(chan struct{})

	g.mu.Unlock()

	if err != nil {
		// Cancel outside the lock: the tasks it wakes settle on their own.
		g.cancel(err)
	}
}

// err reports why the group stopped.
func (g *groupCore[R]) err() error {
	g.mu.Lock()
	firstErr := g.firstErr
	g.mu.Unlock()

	if firstErr != nil {
		return firstErr
	}

	return context.Cause(g.ctx)
}

// isCancellation reports whether err only says that work was skipped.
func isCancellation(err error) bool {
	return errors.Is(err, ErrContextCanceled) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, ErrGroupStopped)
}

// taskGroup adapts the core to the error-only group interface.
type taskGroup struct {
	*groupCore[struct{}]
}

// Submit adds tasks to the group.
func (g *taskGroup) Submit(tasks ...func()) TaskGroup {
	g.groupCore.submit(wrapTasks(tasks))
	return g
}

// SubmitErr adds fallible tasks to the group.
func (g *taskGroup) SubmitErr(tasks ...func() error) TaskGroup {
	g.groupCore.submit(wrapTasksError(tasks))
	return g
}

// Wait blocks until every submitted task settled.
func (g *taskGroup) Wait() error {
	g.groupCore.waitFor(int(g.nextIndex.Load()))

	return g.err()
}

// Done is closed once every task submitted so far settled or the group was
// canceled.
func (g *taskGroup) Done() <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		g.groupCore.waitUntilSettledOrCanceled(int(g.nextIndex.Load()))
	}()

	return done
}

// resultTaskGroup adapts the core to the result-returning group interface.
type resultTaskGroup[R any] struct {
	*groupCore[R]
}

// Submit adds tasks to the group.
func (g *resultTaskGroup[R]) Submit(tasks ...func() R) ResultTaskGroup[R] {
	wrapped := make([]func() (R, error), len(tasks))
	for i, task := range tasks {
		wrapped[i] = func() (R, error) {
			return task(), nil
		}
	}

	g.groupCore.submit(wrapped)
	return g
}

// SubmitErr adds fallible tasks to the group.
func (g *resultTaskGroup[R]) SubmitErr(tasks ...func() (R, error)) ResultTaskGroup[R] {
	g.groupCore.submit(tasks)
	return g
}

// Wait blocks until every submitted task settled and returns the values in
// submission order.
func (g *resultTaskGroup[R]) Wait() ([]R, error) {
	results := g.groupCore.waitFor(int(g.nextIndex.Load()))

	return results, g.err()
}

// Done is closed once every task submitted so far settled or the group was
// canceled.
func (g *resultTaskGroup[R]) Done() <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		g.groupCore.waitUntilSettledOrCanceled(int(g.nextIndex.Load()))
	}()

	return done
}

// wrapTasks adapts plain tasks to the form groups queue.
func wrapTasks(tasks []func()) []func() (struct{}, error) {
	wrapped := make([]func() (struct{}, error), len(tasks))
	for i, task := range tasks {
		wrapped[i] = func() (struct{}, error) {
			task()
			return struct{}{}, nil
		}
	}

	return wrapped
}

// wrapTasksError adapts fallible tasks to the form groups queue.
func wrapTasksError(tasks []func() error) []func() (struct{}, error) {
	wrapped := make([]func() (struct{}, error), len(tasks))
	for i, task := range tasks {
		wrapped[i] = func() (struct{}, error) {
			return struct{}{}, task()
		}
	}

	return wrapped
}

// newTaskGroup creates a group of error-only tasks.
func newTaskGroup(p *pool, ctx context.Context) TaskGroup {
	return &taskGroup{newGroupCore[struct{}](p, ctx)}
}

// newResultTaskGroup creates a group of tasks that return a value.
func newResultTaskGroup[R any](p *pool, ctx context.Context) ResultTaskGroup[R] {
	return &resultTaskGroup[R]{newGroupCore[R](p, ctx)}
}
