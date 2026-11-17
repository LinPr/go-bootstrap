package task

// defaultPool backs the package-level helpers. It has no concurrency limit, so
// the queue never rejects a submission: Submit grows the worker count on demand.
var defaultPool = newPool(0, nil)

// Submit runs task on the shared default pool and reports its outcome.
func Submit(task func()) Task {
	return defaultPool.Submit(task)
}

// SubmitErr runs task on the shared default pool and reports its error.
func SubmitErr(task func() error) Task {
	return defaultPool.SubmitErr(task)
}

// Go submits task to the shared default pool, discarding its outcome.
func Go(task func()) error {
	return defaultPool.Go(task)
}

// NewGroup creates a task group on the shared default pool.
func NewGroup() TaskGroup {
	return defaultPool.NewGroup()
}

// NewSubpool creates a pool that borrows the shared default pool's workers.
func NewSubpool(maxConcurrency int, options ...Option) Pool {
	return defaultPool.NewSubpool(maxConcurrency, options...)
}
