package task

import (
	"context"
	"fmt"
)

// Task is a handle to a submitted job.
type Task interface {
	// Done is closed once the job finished or the task was canceled.
	Done() <-chan struct{}

	// Wait blocks until the job finished and reports its outcome.
	Wait() error
}

// ResultTask is a handle to a submitted job that also yields a value.
type ResultTask[R any] interface {
	// Done is closed once the job finished or the task was canceled.
	Done() <-chan struct{}

	// Wait blocks until the job finished and returns its value.
	Wait() (R, error)
}

// handle carries a job's outcome on a context cancel cause, so Done, propagation
// from the pool and single assignment all come from the context package instead
// of a hand-rolled channel and mutex.
//
// The mapping is worth stating explicitly, because nothing in the context API is
// named after what this type does:
//
//	resolve(value, err)  is  cancel(&outcome[V]{value, err})
//	the result           is  context.Cause(ctx)
//
// Two properties come for free and are load-bearing:
//
//   - Only the first resolve wins. A second cancel is a no-op, so resolving a
//     handle twice cannot overwrite the result.
//   - An already canceled parent wins over every resolve, because cancel is a
//     no-op once the parent is done. This is how a task whose pool was canceled
//     never produces a value: its resolve is silently dropped and Wait reports
//     the pool's cause instead.
type handle[V any] struct {
	ctx context.Context
}

// Done is closed once the handle is resolved or its parent context is done.
func (h *handle[V]) Done() <-chan struct{} {
	return h.ctx.Done()
}

// Wait blocks until the handle is resolved and returns its result.
func (h *handle[V]) Wait() (V, error) {
	<-h.ctx.Done()

	if resolved, ok := context.Cause(h.ctx).(*outcome[V]); ok {
		return resolved.value, resolved.err
	}

	// The parent context was canceled before the job produced a value.
	var zero V
	return zero, context.Cause(h.ctx)
}

// newHandle creates an unresolved handle and the function that resolves it.
// Only the first resolve wins; later ones are ignored.
func newHandle[V any](parent context.Context) (*handle[V], func(V, error)) {
	ctx, cancel := context.WithCancelCause(parent)
	h := &handle[V]{ctx: ctx}

	return h, func(value V, err error) {
		cancel(&outcome[V]{value: value, err: err})
	}
}

// outcome is the cancel cause that carries a job's result. It exists only
// because a cancel cause has to be an error, while a job's result is a value of
// an arbitrary type.
type outcome[V any] struct {
	value V
	err   error
}

// Error satisfies the cancel-cause contract. Nothing displays it: Wait type
// asserts back to *outcome[V] and reads the fields, so this string never reaches
// a caller.
func (o *outcome[V]) Error() string {
	if o.err != nil {
		return o.err.Error()
	}
	return fmt.Sprintf("resolved: %v", o.value)
}

// errorHandle narrows a handle to the error-only Task surface.
type errorHandle struct {
	*handle[struct{}]
}

// Wait blocks until the job finished and reports its error.
func (h errorHandle) Wait() error {
	_, err := h.handle.Wait()
	return err
}

// valueHandle narrows a handle to the ResultTask surface.
type valueHandle[R any] struct {
	*handle[R]
}

// newTask creates a Task resolved through the returned function.
func newTask(ctx context.Context) (Task, func(error)) {
	h, resolve := newHandle[struct{}](ctx)

	return errorHandle{h}, func(err error) {
		resolve(struct{}{}, err)
	}
}

// newResultTask creates a ResultTask resolved through the returned function.
func newResultTask[R any](ctx context.Context) (ResultTask[R], func(R, error)) {
	h, resolve := newHandle[R](ctx)

	return valueHandle[R]{h}, resolve
}

// stoppedTask is the shared handle returned when a submission is rejected
// because the pool is already stopped.
var stoppedTask = func() Task {
	h, resolve := newHandle[struct{}](context.Background())
	resolve(struct{}{}, ErrPoolStopped)
	return errorHandle{h}
}()
