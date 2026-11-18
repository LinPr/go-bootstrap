package task

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// Group is a set of functions waited on together.
//
// The first task that fails cancels the group, so tasks that have not started yet
// are skipped. Tasks already running are allowed to finish.
type Group interface {
	// Submit adds tasks to the group.
	Submit(fns ...func()) Group

	// SubmitErr adds tasks that can fail to the group.
	SubmitErr(fns ...func() error) Group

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

// ResultGroup is a Group whose tasks return a value.
type ResultGroup[R any] interface {
	// Submit adds tasks to the group.
	Submit(fns ...func() R) ResultGroup[R]

	// SubmitErr adds tasks that can fail to the group.
	SubmitErr(fns ...func() (R, error)) ResultGroup[R]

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

// submit queues one submission per function, keeping each result in its slot.
func (g *groupCore[R]) submit(fns []func() (R, error)) {
	for _, fn := range fns {
		index := int(g.nextIndex.Add(1) - 1)

		err := g.pool.submit(g.submission(index, fn), g.pool.nonBlocking)
		if err != nil {
			// The task never ran, so its slot has to settle here.
			g.settle(index, *new(R), err)
		}
	}
}

// submission builds the queued unit of work for one group task.
func (g *groupCore[R]) submission(index int, fn func() (R, error)) submission {
	return func() error {
		if err := g.ctx.Err(); err != nil {
			// The group already stopped, so the task is skipped instead of run.
			err = errors.Join(ErrContextCanceled, err)
			g.settle(index, *new(R), err)

			return err
		}

		value, err := invokeTask(g.pool.panicRecovery, fn)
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

// group adapts the core to the error-only group interface.
type group struct {
	*groupCore[struct{}]
}

// Submit adds tasks to the group.
func (g *group) Submit(fns ...func()) Group {
	g.groupCore.submit(wrapPlain(fns))
	return g
}

// SubmitErr adds fallible tasks to the group.
func (g *group) SubmitErr(fns ...func() error) Group {
	g.groupCore.submit(wrapFallible(fns))
	return g
}

// Wait blocks until every submitted task settled.
func (g *group) Wait() error {
	g.groupCore.waitFor(int(g.nextIndex.Load()))

	return g.err()
}

// Done is closed once every task submitted so far settled or the group was
// canceled.
func (g *group) Done() <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		g.groupCore.waitUntilSettledOrCanceled(int(g.nextIndex.Load()))
	}()

	return done
}

// resultGroup adapts the core to the result-returning group interface.
type resultGroup[R any] struct {
	*groupCore[R]
}

// Submit adds tasks to the group.
func (g *resultGroup[R]) Submit(fns ...func() R) ResultGroup[R] {
	wrapped := make([]func() (R, error), len(fns))
	for i, fn := range fns {
		wrapped[i] = func() (R, error) {
			return fn(), nil
		}
	}

	g.groupCore.submit(wrapped)
	return g
}

// SubmitErr adds fallible tasks to the group.
func (g *resultGroup[R]) SubmitErr(fns ...func() (R, error)) ResultGroup[R] {
	g.groupCore.submit(fns)
	return g
}

// Wait blocks until every submitted task settled and returns the values in
// submission order.
func (g *resultGroup[R]) Wait() ([]R, error) {
	results := g.groupCore.waitFor(int(g.nextIndex.Load()))

	return results, g.err()
}

// Done is closed once every task submitted so far settled or the group was
// canceled.
func (g *resultGroup[R]) Done() <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		g.groupCore.waitUntilSettledOrCanceled(int(g.nextIndex.Load()))
	}()

	return done
}

// wrapPlain adapts plain functions to the form groups queue.
func wrapPlain(fns []func()) []func() (struct{}, error) {
	wrapped := make([]func() (struct{}, error), len(fns))
	for i, fn := range fns {
		wrapped[i] = func() (struct{}, error) {
			fn()
			return struct{}{}, nil
		}
	}

	return wrapped
}

// wrapFallible adapts fallible functions to the form groups queue.
func wrapFallible(fns []func() error) []func() (struct{}, error) {
	wrapped := make([]func() (struct{}, error), len(fns))
	for i, fn := range fns {
		wrapped[i] = func() (struct{}, error) {
			return struct{}{}, fn()
		}
	}

	return wrapped
}

// newGroup creates a group of error-only tasks.
func newGroup(p *pool, ctx context.Context) Group {
	return &group{newGroupCore[struct{}](p, ctx)}
}

// newResultGroup creates a group of tasks that return a value.
func newResultGroup[R any](p *pool, ctx context.Context) ResultGroup[R] {
	return &resultGroup[R]{newGroupCore[R](p, ctx)}
}
