package task

import (
	"context"
)

// ResultPool is a pool whose tasks return a value.
type ResultPool[R any] interface {
	BasePool

	// Submit runs task and reports its value through the returned handle.
	Submit(task func() R) ResultTask[R]

	// SubmitErr is Submit for a task that can fail.
	SubmitErr(task func() (R, error)) ResultTask[R]

	// TrySubmit never blocks: it reports false when the task was not accepted.
	TrySubmit(task func() R) (ResultTask[R], bool)

	// TrySubmitErr never blocks: it reports false when the task was not accepted.
	TrySubmitErr(task func() (R, error)) (ResultTask[R], bool)

	// NewSubpool creates a pool whose tasks run on this pool's workers, limited
	// to its own maxConcurrency.
	NewSubpool(maxConcurrency int, options ...Option) ResultPool[R]

	// NewGroup creates a group of tasks that is waited on as a unit.
	NewGroup() ResultTaskGroup[R]

	// NewGroupContext creates a group bound to ctx instead of the pool context.
	NewGroupContext(ctx context.Context) ResultTaskGroup[R]
}

// resultPool adds the result-returning surface to a pool.
type resultPool[R any] struct {
	*pool
}

// Submit runs task and reports its value through the returned handle.
func (p *resultPool[R]) Submit(task func() R) ResultTask[R] {
	handle, _ := p.submitResult(func() (R, error) {
		return task(), nil
	}, p.nonBlocking)

	return handle
}

// SubmitErr runs task and reports its value through the returned handle.
func (p *resultPool[R]) SubmitErr(task func() (R, error)) ResultTask[R] {
	handle, _ := p.submitResult(task, p.nonBlocking)
	return handle
}

// TrySubmit is Submit without waiting for room in the queue.
func (p *resultPool[R]) TrySubmit(task func() R) (ResultTask[R], bool) {
	return p.submitResult(func() (R, error) {
		return task(), nil
	}, true)
}

// TrySubmitErr is SubmitErr without waiting for room in the queue.
func (p *resultPool[R]) TrySubmitErr(task func() (R, error)) (ResultTask[R], bool) {
	return p.submitResult(task, true)
}

// NewSubpool creates a pool that borrows this pool's workers.
func (p *resultPool[R]) NewSubpool(maxConcurrency int, options ...Option) ResultPool[R] {
	return &resultPool[R]{newPool(maxConcurrency, p.pool, options...)}
}

// NewGroup creates a result group bound to the pool context.
func (p *resultPool[R]) NewGroup() ResultTaskGroup[R] {
	return newResultTaskGroup[R](p.pool, p.ctx)
}

// NewGroupContext creates a result group bound to ctx.
func (p *resultPool[R]) NewGroupContext(ctx context.Context) ResultTaskGroup[R] {
	return newResultTaskGroup[R](p.pool, ctx)
}

// submitResult wraps task in a handle, then submits it.
func (p *resultPool[R]) submitResult(task func() (R, error), nonBlocking bool) (ResultTask[R], bool) {
	if p.Stopped() {
		handle, resolve := newResultTask[R](p.ctx)

		var zero R
		resolve(zero, ErrPoolStopped)

		return handle, false
	}

	handle, resolve := newResultTask[R](p.ctx)

	if err := p.pool.submit(newJob(p.pool, task, resolve), nonBlocking); err != nil {
		var zero R
		resolve(zero, err)

		return handle, false
	}

	return handle, true
}

// NewResultPool creates a pool whose tasks return a value, running at most
// maxConcurrency of them at once. A value of 0 removes the limit.
func NewResultPool[R any](maxConcurrency int, options ...Option) ResultPool[R] {
	return &resultPool[R]{newPool(maxConcurrency, nil, options...)}
}
