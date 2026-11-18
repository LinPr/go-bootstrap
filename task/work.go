package task

import (
	"errors"
)

// submission is what the queue holds: a task's function with its outcome
// callback already bound.
//
// The extra layer over a bare func() error exists because the callback has to be
// reachable from outside the function. It is invoked in two places: when the
// function returns, and on the submit path when the pool refuses to enqueue it
// and nobody else will ever settle the caller's handle.
type submission func() error

// newSubmission binds a typed function and its settle callback into a queued
// submission.
//
// The context is checked when a worker picks the submission up, not when it is
// submitted: a task that sat in the queue while the pool was canceled is skipped
// and accounted as ErrContextCanceled instead of running.
func newSubmission[R any](p *pool, fn func() (R, error), settle func(R, error)) submission {
	ctx := p.ctx

	return func() error {
		if err := ctx.Err(); err != nil {
			var zero R
			err = errors.Join(ErrContextCanceled, err)
			if settle != nil {
				settle(zero, err)
			}

			return err
		}

		out, err := invokeTask(p.panicRecovery, fn)
		if settle != nil {
			settle(out, err)
		}

		return err
	}
}

// plainSubmission adapts a function that reports nothing.
func plainSubmission(p *pool, fn func(), settle func(error)) submission {
	return fallibleSubmission(p, func() error {
		fn()
		return nil
	}, settle)
}

// fallibleSubmission adapts a function that reports its own error.
func fallibleSubmission(p *pool, fn func() error, settle func(error)) submission {
	return newSubmission(p, func() (struct{}, error) {
		return struct{}{}, fn()
	}, func(_ struct{}, err error) {
		if settle != nil {
			settle(err)
		}
	})
}
