package task

import (
	"errors"
)

// newJob adapts a typed task and its completion callback into a job.
//
// The context is checked when a worker picks the job up, not when it is
// submitted: a task that sat in the queue while the pool was canceled is skipped
// and reported as ErrContextCanceled instead of running.
func newJob[R any](p *pool, task func() (R, error), resolve func(R, error)) job {
	ctx := p.ctx

	return func() error {
		if err := ctx.Err(); err != nil {
			var zero R
			err = errors.Join(ErrContextCanceled, err)
			if resolve != nil {
				resolve(zero, err)
			}

			return err
		}

		out, err := invokeTask(p.panicRecovery, task)
		if resolve != nil {
			resolve(out, err)
		}

		return err
	}
}

// errorJob adapts a task that only reports an error.
func errorJob(p *pool, task func(), resolve func(error)) job {
	return newJob(p, func() (struct{}, error) {
		task()
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if resolve != nil {
			resolve(err)
		}
	})
}

// failureJob adapts a task that reports its own error.
func failureJob(p *pool, task func() error, resolve func(error)) job {
	return newJob(p, func() (struct{}, error) {
		return struct{}{}, task()
	}, func(_ struct{}, err error) {
		if resolve != nil {
			resolve(err)
		}
	})
}
