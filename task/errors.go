package task

import "errors"

// Errors reported by the pool and its task handles.
var (
	// ErrQueueFull means the queue is full and the pool is non-blocking, so the
	// submission was dropped.
	ErrQueueFull = errors.New("queue is full")

	// ErrPoolStopped means the pool no longer accepts tasks.
	ErrPoolStopped = errors.New("pool stopped")

	// ErrPanic wraps a panic recovered from a task. The recovered value is
	// joined to it, so errors.Is matches both.
	ErrPanic = errors.New("task panicked")

	// ErrContextCanceled means the task was skipped because its context was
	// already canceled when a worker picked it up.
	ErrContextCanceled = errors.New("context canceled")

	// ErrGroupStopped means the group was stopped before all tasks finished.
	ErrGroupStopped = errors.New("task group stopped")

	// errAbnormalExit accounts for a worker killed by runtime.Goexit, which
	// skips the task's own bookkeeping.
	errAbnormalExit = errors.New("worker exited abnormally")
)
