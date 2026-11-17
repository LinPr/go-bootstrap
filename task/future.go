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

// future carries a job's outcome on a context cause, so Done, propagation from
// the pool and idempotent resolution all come from the context package instead
// of a hand-rolled channel and mutex.
type future[V any] struct {
	ctx context.Context
}

// Done is closed once the future is resolved or its parent context is done.
func (f *future[V]) Done() <-chan struct{} {
	return f.ctx.Done()
}

// Wait blocks until the future is resolved and returns its outcome.
func (f *future[V]) Wait() (V, error) {
	<-f.ctx.Done()

	if resolved, ok := context.Cause(f.ctx).(*resolution[V]); ok {
		return resolved.value, resolved.err
	}

	// The parent context was canceled before the job produced a value.
	var zero V
	return zero, context.Cause(f.ctx)
}

// newFuture creates an unresolved future and the function that resolves it.
// Only the first resolution wins; later ones are ignored.
func newFuture[V any](parent context.Context) (*future[V], func(V, error)) {
	ctx, cancel := context.WithCancelCause(parent)
	f := &future[V]{ctx: ctx}

	return f, func(value V, err error) {
		cancel(&resolution[V]{value: value, err: err})
	}
}

// resolution is the cancel cause that carries a job's outcome.
type resolution[V any] struct {
	value V
	err   error
}

func (r *resolution[V]) Error() string {
	if r.err != nil {
		return r.err.Error()
	}
	return fmt.Sprintf("resolved: %v", r.value)
}

// errorFuture narrows a future to the error-only Task surface.
type errorFuture struct {
	*future[struct{}]
}

// Wait blocks until the job finished and reports its error.
func (f errorFuture) Wait() error {
	_, err := f.future.Wait()
	return err
}

// valueFuture narrows a future to the ResultTask surface.
type valueFuture[R any] struct {
	*future[R]
}

// newTask creates a Task resolved through the returned function.
func newTask(ctx context.Context) (Task, func(error)) {
	f, resolve := newFuture[struct{}](ctx)

	return errorFuture{f}, func(err error) {
		resolve(struct{}{}, err)
	}
}

// newResultTask creates a ResultTask resolved through the returned function.
func newResultTask[R any](ctx context.Context) (ResultTask[R], func(R, error)) {
	f, resolve := newFuture[R](ctx)

	return valueFuture[R]{f}, resolve
}

// stoppedTask is the shared handle returned when a submission is rejected
// because the pool is already stopped.
var stoppedTask = func() Task {
	f, resolve := newFuture[struct{}](context.Background())
	resolve(struct{}{}, ErrPoolStopped)
	return errorFuture{f}
}()
