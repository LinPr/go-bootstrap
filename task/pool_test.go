package task

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolRunsEveryTask(t *testing.T) {
	pool := NewPool(100)

	const tasks = 1000
	var ran atomic.Int64

	for range tasks {
		pool.Submit(func() {
			time.Sleep(time.Millisecond)
			ran.Add(1)
		})
	}

	pool.StopAndWait()

	if got := ran.Load(); got != tasks {
		t.Fatalf("ran %d tasks, want %d", got, tasks)
	}
}

func TestPoolTaskWaitReturnsOutcome(t *testing.T) {
	pool := NewPool(4)
	defer pool.StopAndWait()

	ran := make(chan int, 1)
	task := pool.Submit(func() {
		ran <- 10
	})

	if err := task.Wait(); err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}

	if got := <-ran; got != 10 {
		t.Fatalf("task sent %d, want 10", got)
	}
}

func TestPoolRecoversPanic(t *testing.T) {
	pool := NewPool(4)
	defer pool.StopAndWait()

	cause := errors.New("boom")
	err := pool.Submit(func() {
		panic(cause)
	}).Wait()

	if !errors.Is(err, ErrPanic) {
		t.Fatalf("Wait() = %v, want it to wrap ErrPanic", err)
	}

	if !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want it to wrap the panic value", err)
	}

	if pool.FailedTasks() != 1 {
		t.Fatalf("FailedTasks() = %d, want 1", pool.FailedTasks())
	}
}

func TestPoolReportsTaskError(t *testing.T) {
	pool := NewPool(4)
	defer pool.StopAndWait()

	cause := errors.New("boom")
	task := pool.SubmitErr(func() error {
		return cause
	})

	if err := task.Wait(); !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want %v", err, cause)
	}
}

func TestPoolContextCancellationSkipsQueuedTasks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	pool := NewPool(1, WithContext(ctx))

	started := make(chan struct{})
	release := make(chan struct{})

	first := pool.Submit(func() {
		close(started)
		<-release
	})
	second := pool.Submit(func() {})

	<-started
	cancel()
	close(release)

	pool.StopAndWait()

	if err := first.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("first task error = %v, want context.Canceled", err)
	}

	if err := second.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("queued task error = %v, want context.Canceled", err)
	}

	if got := pool.CanceledTasks(); got != 1 {
		t.Fatalf("CanceledTasks() = %d, want 1", got)
	}

	// The first task started before the cancellation and ran its body to
	// completion, so it counts as a success even though its handle reports the
	// cancellation that reached it first.
	if got := pool.SuccessfulTasks(); got != 1 {
		t.Fatalf("SuccessfulTasks() = %d, want 1", got)
	}
}

func TestPoolStopRejectsSubmissions(t *testing.T) {
	pool := NewPool(4)
	pool.Submit(func() {}).Wait()
	pool.StopAndWait()

	if err := pool.Submit(func() {}).Wait(); !errors.Is(err, ErrPoolStopped) {
		t.Fatalf("Submit after Stop = %v, want ErrPoolStopped", err)
	}

	if err := pool.Go(func() {}); !errors.Is(err, ErrPoolStopped) {
		t.Fatalf("Go after Stop = %v, want ErrPoolStopped", err)
	}

	if !pool.Stopped() {
		t.Fatal("Stopped() = false, want true")
	}
}

func TestPoolStopWaitsForRunningTasks(t *testing.T) {
	pool := NewPool(2)

	started := make(chan struct{})
	release := make(chan struct{})

	task := pool.Submit(func() {
		close(started)
		<-release
	})
	<-started

	stopped := make(chan struct{})
	go func() {
		pool.StopAndWait()
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("StopAndWait returned while a task was still running")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("StopAndWait did not return after the task finished")
	}

	if err := task.Wait(); err != nil {
		t.Fatalf("task error = %v, want nil", err)
	}
}

func TestNewPoolRejectsNegativeConcurrency(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewPool(-1) did not panic")
		}
	}()

	NewPool(-1)
}

func TestPoolQueueSizeAndNonBlocking(t *testing.T) {
	pool := NewPool(1, WithQueueSize(1))
	defer pool.StopAndWait()

	if pool.QueueSize() != 1 {
		t.Fatalf("QueueSize() = %d, want 1", pool.QueueSize())
	}

	if pool.NonBlocking() {
		t.Fatal("NonBlocking() = true, want false")
	}
}

func TestPoolNonBlockingDropsWhenFull(t *testing.T) {
	pool := NewPool(1, WithQueueSize(1), WithNonBlocking(true))
	defer pool.StopAndWait()

	release := make(chan struct{})
	running := pool.Submit(func() { <-release })
	pool.Submit(func() {})

	task, ok := pool.TrySubmit(func() {})
	if ok {
		t.Fatal("TrySubmit on a full queue reported success")
	}

	close(release)

	if err := task.Wait(); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("dropped task error = %v, want ErrQueueFull", err)
	}

	if got := pool.DroppedTasks(); got != 1 {
		t.Fatalf("DroppedTasks() = %d, want 1", got)
	}

	running.Wait()
}

func TestPoolQueueSizeZeroRejectsWhenBusy(t *testing.T) {
	pool := NewPool(1, WithQueueSize(0))
	defer pool.StopAndWait()

	started := make(chan struct{})
	release := make(chan struct{})

	pool.Submit(func() {
		close(started)
		<-release
	})
	<-started

	if _, ok := pool.TrySubmit(func() {}); ok {
		t.Fatal("TrySubmit with no queue and a busy worker reported success")
	}

	close(release)
}

func TestPoolResizeGrowsWorkers(t *testing.T) {
	pool := NewPool(1)
	defer pool.StopAndWait()

	started := make(chan struct{}, 4)
	release := make(chan struct{})

	for range 4 {
		pool.Submit(func() {
			started <- struct{}{}
			<-release
		})
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the first worker never started a task")
	}

	if got := pool.MaxConcurrency(); got != 1 {
		t.Fatalf("MaxConcurrency() = %d, want 1 before Resize", got)
	}

	pool.Resize(4)

	if got := pool.MaxConcurrency(); got != 4 {
		t.Fatalf("MaxConcurrency() = %d, want 4", got)
	}

	// Only a resize can start the three remaining tasks: one worker was held
	// by the first task the whole time.
	for range 3 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatalf("Resize(4) did not start the queued tasks, running workers = %d", pool.RunningWorkers())
		}
	}

	close(release)
	pool.StopAndWait()

	if got := pool.RunningWorkers(); got != 0 {
		t.Fatalf("RunningWorkers() = %d, want 0 after Stop", got)
	}
}

func TestPoolResizeZeroRemovesLimit(t *testing.T) {
	pool := NewPool(10)
	defer pool.StopAndWait()

	pool.Resize(0)

	if got := pool.MaxConcurrency(); got != math.MaxInt {
		t.Fatalf("MaxConcurrency() = %d, want %d", got, math.MaxInt)
	}
}

func TestPoolMetricsCountOutcomes(t *testing.T) {
	pool := NewPool(8)

	const tasks = 100
	var ran atomic.Int64

	for i := range tasks {
		pool.SubmitErr(func() error {
			ran.Add(1)
			if i%2 == 0 {
				return nil
			}
			return errors.New("odd")
		})
	}

	pool.StopAndWait()

	if got := ran.Load(); got != tasks {
		t.Fatalf("ran %d tasks, want %d", got, tasks)
	}

	if got := pool.SubmittedTasks(); got != tasks {
		t.Fatalf("SubmittedTasks() = %d, want %d", got, tasks)
	}

	if got := pool.CompletedTasks(); got != tasks {
		t.Fatalf("CompletedTasks() = %d, want %d", got, tasks)
	}

	if got := pool.SuccessfulTasks(); got != tasks/2 {
		t.Fatalf("SuccessfulTasks() = %d, want %d", got, tasks/2)
	}

	if got := pool.FailedTasks(); got != tasks/2 {
		t.Fatalf("FailedTasks() = %d, want %d", got, tasks/2)
	}

	if got := pool.DroppedTasks(); got != 0 {
		t.Fatalf("DroppedTasks() = %d, want 0", got)
	}

	if got := pool.RunningWorkers(); got != 0 {
		t.Fatalf("RunningWorkers() = %d, want 0", got)
	}
}

func TestPoolWaitingTasksStaysWithinQueueSize(t *testing.T) {
	const queueSize = 32

	pool := NewPool(4, WithQueueSize(queueSize))
	defer pool.StopAndWait()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5000 {
			pool.Go(func() {})
		}
	}()

	for {
		select {
		case <-done:
			return
		default:
		}

		if waiting := pool.WaitingTasks(); waiting > queueSize {
			t.Fatalf("WaitingTasks() = %d, want at most %d", waiting, queueSize)
		}
	}
}

func TestPoolStopAndWaitAfterGoexit(t *testing.T) {
	pool := NewPool(4)

	exited := pool.SubmitErr(func() error {
		runtime.Goexit()
		return nil
	})

	normal := pool.SubmitErr(func() error { return nil })

	stopped := make(chan struct{})
	go func() {
		pool.StopAndWait()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("StopAndWait blocked after a task called runtime.Goexit")
	}

	if err := normal.Wait(); err != nil {
		t.Fatalf("following task error = %v, want nil", err)
	}

	// The pool cancels on stop, so the killed task resolves through the context
	// instead of hanging in Wait.
	if err := exited.Wait(); !errors.Is(err, ErrPoolStopped) && !errors.Is(err, ErrContextCanceled) {
		t.Fatalf("killed task error = %v, want a pool or context error", err)
	}
}

func TestPoolSubmitWhileStoppingIsSafe(t *testing.T) {
	pool := NewPool(0)

	var wg sync.WaitGroup

	wg.Go(func() {
		time.Sleep(500 * time.Microsecond)
		pool.StopAndWait()
	})

	for range 2000 {
		wg.Go(func() {
			pool.Submit(func() {
				time.Sleep(10 * time.Millisecond)
			})
		})
	}

	wg.Wait()
}

func TestDefaultPoolSubmit(t *testing.T) {
	ran := make(chan struct{})

	if err := Go(func() { close(ran) }); err != nil {
		t.Fatalf("Go() = %v, want nil", err)
	}

	select {
	case <-ran:
	case <-time.After(3 * time.Second):
		t.Fatal("the default pool did not run the task")
	}
}
