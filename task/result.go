package task

import (
	"context"
)

// ResultPool is a pool whose tasks return a value.
type ResultPool[R any] interface {
	BasePool

	// Submit runs fn, reporting its value through the returned handle.
	Submit(fn func() R) ResultTask[R]

	// SubmitErr is Submit for a task that can fail.
	SubmitErr(fn func() (R, error)) ResultTask[R]

	// TrySubmit never blocks: it reports false when the task was not accepted.
	TrySubmit(fn func() R) (ResultTask[R], bool)

	// TrySubmitErr never blocks: it reports false when the task was not accepted.
	TrySubmitErr(fn func() (R, error)) (ResultTask[R], bool)

	// NewSubpool creates a pool whose tasks run on this pool's workers, limited
	// to its own maxConcurrency.
	NewSubpool(maxConcurrency int, options ...Option) ResultPool[R]

	// NewGroup creates a group of tasks that is waited on as a unit.
	NewGroup() ResultGroup[R]

	// NewGroupContext creates a group bound to ctx instead of the pool context.
	NewGroupContext(ctx context.Context) ResultGroup[R]
}

// resultPool adds the result-returning surface to a pool.
type resultPool[R any] struct {
	*pool
}

// Submit runs fn and reports its value through the returned handle.
func (p *resultPool[R]) Submit(fn func() R) ResultTask[R] {
	task, _ := p.submitResult(func() (R, error) {
		return fn(), nil
	}, p.nonBlocking)

	return task
}

// SubmitErr runs fn and reports its value through the returned handle.
func (p *resultPool[R]) SubmitErr(fn func() (R, error)) ResultTask[R] {
	task, _ := p.submitResult(fn, p.nonBlocking)
	return task
}

// TrySubmit is Submit without waiting for room in the queue.
func (p *resultPool[R]) TrySubmit(fn func() R) (ResultTask[R], bool) {
	return p.submitResult(func() (R, error) {
		return fn(), nil
	}, true)
}

// TrySubmitErr is SubmitErr without waiting for room in the queue.
func (p *resultPool[R]) TrySubmitErr(fn func() (R, error)) (ResultTask[R], bool) {
	return p.submitResult(fn, true)
}

// NewSubpool creates a pool that borrows this pool's workers.
func (p *resultPool[R]) NewSubpool(maxConcurrency int, options ...Option) ResultPool[R] {
	return &resultPool[R]{newPool(maxConcurrency, p.pool, options...)}
}

// NewGroup creates a result group bound to the pool context.
func (p *resultPool[R]) NewGroup() ResultGroup[R] {
	return newResultGroup[R](p.pool, p.ctx)
}

// NewGroupContext creates a result group bound to ctx.
func (p *resultPool[R]) NewGroupContext(ctx context.Context) ResultGroup[R] {
	return newResultGroup[R](p.pool, ctx)
}

// submitResult wraps fn in a handle, then submits it.
func (p *resultPool[R]) submitResult(fn func() (R, error), nonBlocking bool) (ResultTask[R], bool) {
	if p.Stopped() {
		return valueHandle[R]{stoppedHandle[R]()}, false
	}

	task, settle := newResultTask[R](p.ctx)

	if err := p.pool.submit(newSubmission(p.pool, fn, settle), nonBlocking); err != nil {
		var zero R
		settle(zero, err)

		return task, false
	}

	return task, true
}

// NewResultPool creates a pool whose tasks return a value, running at most
// maxConcurrency of them at once. A value of 0 removes the limit.
func NewResultPool[R any](maxConcurrency int, options ...Option) ResultPool[R] {
	return &resultPool[R]{newPool(maxConcurrency, nil, options...)}
}
