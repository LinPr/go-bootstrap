package task

// defaultPool backs the package-level helpers. It has no concurrency limit, so
// the queue never rejects a submission: Submit grows the worker count on demand.
var defaultPool = newPool(0, nil)

// Submit runs fn on the shared default pool and reports its outcome.
func Submit(fn func()) Task {
	return defaultPool.Submit(fn)
}

// SubmitErr runs fn on the shared default pool and reports its error.
func SubmitErr(fn func() error) Task {
	return defaultPool.SubmitErr(fn)
}

// Go submits fn to the shared default pool, discarding its outcome.
func Go(fn func()) error {
	return defaultPool.Go(fn)
}

// NewGroup creates a task group on the shared default pool.
func NewGroup() Group {
	return defaultPool.NewGroup()
}

// NewSubpool creates a pool that borrows the shared default pool's workers.
func NewSubpool(maxConcurrency int, options ...Option) Pool {
	return defaultPool.NewSubpool(maxConcurrency, options...)
}
