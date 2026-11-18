package task

import (
	"context"
	"fmt"
)

// Task is a handle to an accepted submission.
type Task interface {
	// Done is closed once the task settled or its context was canceled.
	Done() <-chan struct{}

	// Wait blocks until the task settled and reports its outcome.
	Wait() error
}

// ResultTask is a Task that also yields a value.
type ResultTask[R any] interface {
	// Done is closed once the task settled or its context was canceled.
	Done() <-chan struct{}

	// Wait blocks until the task settled and returns its value.
	Wait() (R, error)
}

// handle carries a task's outcome as a context cancel cause, so Done,
// propagation from the pool and single assignment all come from the context
// package instead of a hand-rolled channel and mutex.
//
// The mapping is worth stating explicitly, because nothing in the context API is
// named after what this type does:
//
//	settle(value, err)  is  cancel(&outcome[V]{value, err})
//	the result          is  context.Cause(ctx)
//
// Two properties come for free and are load-bearing:
//
//   - Only the first settle wins. A second cancel is a no-op, so settling a
//     handle twice cannot overwrite the result.
//   - An already canceled parent wins over every settle, because cancel is a
//     no-op once the parent is done. This is how a task whose pool was canceled
//     never produces a value: its settle is silently dropped and Wait reports
//     the pool's cause instead.
type handle[V any] struct {
	ctx context.Context
}

// Done is closed once the handle is settled or its parent context is done.
func (h *handle[V]) Done() <-chan struct{} {
	return h.ctx.Done()
}

// Wait blocks until the handle is settled and returns its result.
func (h *handle[V]) Wait() (V, error) {
	<-h.ctx.Done()

	if cause, ok := context.Cause(h.ctx).(*outcome[V]); ok {
		return cause.value, cause.err
	}

	// The parent context was canceled before the task produced a value.
	var zero V
	return zero, context.Cause(h.ctx)
}

// newHandle creates an unsettled handle and the function that settles it.
// Only the first settle wins; later ones are ignored.
func newHandle[V any](parent context.Context) (*handle[V], func(V, error)) {
	ctx, cancel := context.WithCancelCause(parent)
	h := &handle[V]{ctx: ctx}

	return h, func(value V, err error) {
		cancel(&outcome[V]{value: value, err: err})
	}
}

// outcome is the cancel cause that carries a task's result. It exists only
// because a cancel cause has to be an error, while a task's result is a value of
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
	return fmt.Sprintf("settled: %v", o.value)
}

// errorHandle narrows a handle to the error-only Task surface.
type errorHandle struct {
	*handle[struct{}]
}

// Wait blocks until the task settled and reports its error.
func (h errorHandle) Wait() error {
	_, err := h.handle.Wait()
	return err
}

// valueHandle narrows a handle to the ResultTask surface.
type valueHandle[R any] struct {
	*handle[R]
}

// newTask creates a Task that the returned function settles.
func newTask(ctx context.Context) (Task, func(error)) {
	h, settle := newHandle[struct{}](ctx)

	return errorHandle{h}, func(err error) {
		settle(struct{}{}, err)
	}
}

// newResultTask creates a ResultTask that the returned function settles.
func newResultTask[R any](ctx context.Context) (ResultTask[R], func(R, error)) {
	h, settle := newHandle[R](ctx)

	return valueHandle[R]{h}, settle
}

// stoppedHandle builds a handle that is already settled with ErrPoolStopped.
//
// It is detached from every pool context on purpose: a submission rejected
// because the pool stopped should report the rejection, not whichever
// cancellation cause the pool context happens to carry.
func stoppedHandle[V any]() *handle[V] {
	h, settle := newHandle[V](context.Background())

	var zero V
	settle(zero, ErrPoolStopped)

	return h
}

// stoppedTask is the shared handle returned when a submission is rejected
// because the pool is already stopped.
var stoppedTask = Task(errorHandle{stoppedHandle[struct{}]()})
