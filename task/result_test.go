package task

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// eventually polls cond until it holds or the deadline expires.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// contextKey keys the values the tests attach to a context.
type contextKey struct{}

func TestResultPoolReturnsValues(t *testing.T) {
	pool := NewResultPool[int](4)
	defer pool.StopAndWait()

	handles := make([]ResultTask[int], 10)
	for i := range handles {
		handles[i] = pool.Submit(func() int {
			return i * i
		})
	}

	for i, handle := range handles {
		got, err := handle.Wait()
		if err != nil {
			t.Fatalf("task %d returned %v, want nil", i, err)
		}

		if want := i * i; got != want {
			t.Fatalf("task %d returned %d, want %d", i, got, want)
		}
	}
}

func TestResultPoolReportsErrors(t *testing.T) {
	pool := NewResultPool[string](2)
	defer pool.StopAndWait()

	cause := errors.New("boom")
	handle := pool.SubmitErr(func() (string, error) {
		return "", cause
	})

	value, err := handle.Wait()
	if !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want %v", err, cause)
	}

	if value != "" {
		t.Fatalf("value = %q, want the zero value", value)
	}
}

func TestResultPoolRecoversPanic(t *testing.T) {
	pool := NewResultPool[int](2)
	defer pool.StopAndWait()

	cause := errors.New("boom")
	_, err := pool.Submit(func() int {
		panic(cause)
	}).Wait()

	if !errors.Is(err, ErrPanic) || !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want it to wrap ErrPanic and the panic value", err)
	}
}

func TestResultPoolTrySubmit(t *testing.T) {
	pool := NewResultPool[int](1, WithQueueSize(0))
	defer pool.StopAndWait()

	started := make(chan struct{})
	release := make(chan struct{})

	pool.Submit(func() int {
		close(started)
		<-release
		return 1
	})
	<-started

	handle, ok := pool.TrySubmit(func() int { return 2 })
	if ok {
		t.Fatal("TrySubmit with a busy worker and no queue reported success")
	}

	if _, err := handle.Wait(); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("rejected task error = %v, want ErrQueueFull", err)
	}

	close(release)
}

func TestResultPoolSubmitAfterStop(t *testing.T) {
	pool := NewResultPool[int](2)
	pool.Submit(func() int { return 1 }).Wait()
	pool.StopAndWait()

	_, err := pool.Submit(func() int { return 2 }).Wait()
	if !errors.Is(err, ErrPoolStopped) {
		t.Fatalf("Submit after Stop = %v, want ErrPoolStopped", err)
	}
}

func TestResultPoolNewSubpool(t *testing.T) {
	parent := NewResultPool[int](8)
	defer parent.StopAndWait()

	child := parent.NewSubpool(2)

	got, err := child.Submit(func() int { return 42 }).Wait()
	if err != nil {
		t.Fatalf("subpool task error = %v, want nil", err)
	}

	if got != 42 {
		t.Fatalf("subpool task returned %d, want 42", got)
	}

	if child.MaxConcurrency() != 2 {
		t.Fatalf("subpool MaxConcurrency() = %d, want 2", child.MaxConcurrency())
	}

	if child.QueueSize() != parent.QueueSize() {
		t.Fatalf("subpool QueueSize() = %d, want %d", child.QueueSize(), parent.QueueSize())
	}
}

func TestSubpoolSharesParentContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ctx = context.WithValue(ctx, contextKey{}, "parent")

	parent := NewPool(8, WithContext(ctx))
	defer parent.StopAndWait()

	child := parent.NewSubpool(2)

	if got := child.Context().Value(contextKey{}); got != "parent" {
		t.Fatalf("subpool context value = %v, want the parent's", got)
	}

	cancel()

	eventually(t, "the subpool to observe the cancellation", func() bool {
		return child.Stopped()
	})
}

func TestSubpoolRespectsOwnLimit(t *testing.T) {
	parent := NewPool(16)
	defer parent.StopAndWait()

	child := parent.NewSubpool(1)

	release := make(chan struct{})
	var running atomic.Int64

	child.Submit(func() {
		running.Add(1)
		<-release
	})

	eventually(t, "the first subpool task to start", func() bool {
		return running.Load() == 1
	})

	// The subpool has a single worker, so the second task stays queued even
	// though the parent could run it.
	child.Submit(func() {})

	time.Sleep(10 * time.Millisecond)
	if got := running.Load(); got != 1 {
		t.Fatalf("%d subpool tasks ran at once, want 1", got)
	}

	close(release)
	parent.StopAndWait()
}

func TestTaskGroupRunsEveryTask(t *testing.T) {
	pool := NewPool(8)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	var count atomic.Int64
	for range 100 {
		group.Submit(func() { count.Add(1) })
	}

	if err := group.Wait(); err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}

	if got := count.Load(); got != 100 {
		t.Fatalf("ran %d tasks, want 100", got)
	}
}

func TestTaskGroupFirstErrorWins(t *testing.T) {
	pool := NewPool(1)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	first := errors.New("first")
	second := errors.New("second")

	// Serialized by a single worker, so the order is deterministic.
	group.SubmitErr(
		func() error { return first },
		func() error { return second },
	)

	if err := group.Wait(); !errors.Is(err, first) {
		t.Fatalf("Wait() = %v, want %v", err, first)
	}
}

func TestTaskGroupCancellationSkipsPendingTasks(t *testing.T) {
	pool := NewPool(1)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	cause := errors.New("boom")
	var skipped atomic.Int64

	group.SubmitErr(func() error { return cause })
	for range 10 {
		group.SubmitErr(func() error {
			skipped.Add(1)
			return nil
		})
	}

	if err := group.Wait(); !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want %v", err, cause)
	}

	if got := skipped.Load(); got != 0 {
		t.Fatalf("%d tasks ran after the group was canceled, want 0", got)
	}
}

func TestTaskGroupStop(t *testing.T) {
	pool := NewPool(1)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	release := make(chan struct{})
	started := make(chan struct{})

	group.Submit(func() {
		close(started)
		<-release
	})
	var skipped atomic.Int64
	for range 5 {
		group.Submit(func() { skipped.Add(1) })
	}

	<-started
	group.Stop()

	// Done reports the cancellation right away, while Wait keeps blocking until
	// the task that already started has finished.
	select {
	case <-group.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done() did not close after Stop")
	}

	close(release)

	if err := group.Wait(); !errors.Is(err, ErrGroupStopped) {
		t.Fatalf("Wait() = %v, want ErrGroupStopped", err)
	}

	if got := skipped.Load(); got != 0 {
		t.Fatalf("%d tasks ran after Stop, want 0", got)
	}
}

func TestTaskGroupDoneClosesAfterWait(t *testing.T) {
	pool := NewPool(4)
	defer pool.StopAndWait()

	group := pool.NewGroup()
	group.Submit(func() { time.Sleep(5 * time.Millisecond) })

	select {
	case <-group.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done() never closed")
	}
}

func TestTaskGroupContextCancellation(t *testing.T) {
	pool := NewPool(2)
	defer pool.StopAndWait()

	ctx, cancel := context.WithCancel(context.Background())
	group := pool.NewGroupContext(ctx)

	if group.Context() == nil {
		t.Fatal("Context() returned nil")
	}

	cancel()

	if err := group.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait() = %v, want context.Canceled", err)
	}

	if cause := context.Cause(group.Context()); !errors.Is(cause, context.Canceled) {
		t.Fatalf("context cause = %v, want context.Canceled", cause)
	}
}

func TestResultTaskGroupPreservesOrder(t *testing.T) {
	pool := NewResultPool[int](8)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	// Reverse the completion order relative to submission order: the results
	// must still come back indexed by submission.
	for i := range 20 {
		group.Submit(func() int {
			time.Sleep(time.Duration(20-i) * time.Millisecond)
			return i
		})
	}

	results, err := group.Wait()
	if err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}

	if len(results) != 20 {
		t.Fatalf("got %d results, want 20", len(results))
	}

	for i, got := range results {
		if got != i {
			t.Fatalf("results[%d] = %d, want %d", i, got, i)
		}
	}
}

func TestResultTaskGroupError(t *testing.T) {
	pool := NewResultPool[int](4)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	cause := fmt.Errorf("boom")
	group.SubmitErr(func() (int, error) { return 1, cause })

	_, err := group.Wait()
	if !errors.Is(err, cause) {
		t.Fatalf("Wait() = %v, want %v", err, cause)
	}
}

func TestResultTaskGroupCanceledSlotKeepsZeroValue(t *testing.T) {
	pool := NewResultPool[int](1)
	defer pool.StopAndWait()

	group := pool.NewGroup()

	release := make(chan struct{})
	started := make(chan struct{})

	group.SubmitErr(func() (int, error) {
		close(started)
		<-release
		return 5, nil
	})
	group.Submit(func() int { return 7 })

	<-started

	// Stop while the first task is still running: it is allowed to finish, while
	// the queued task is skipped.
	group.Stop()
	close(release)

	results, err := group.Wait()
	if !errors.Is(err, ErrGroupStopped) {
		t.Fatalf("Wait() = %v, want ErrGroupStopped", err)
	}

	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}

	if results[0] != 5 {
		t.Fatalf("results[0] = %d, want 5", results[0])
	}

	if results[1] != 0 {
		t.Fatalf("results[1] = %d, want the zero value of a skipped task", results[1])
	}
}

func TestDefaultPoolHelpers(t *testing.T) {
	done := make(chan struct{})

	group := NewGroup()
	group.Submit(func() { close(done) })

	if err := group.Wait(); err != nil {
		t.Fatalf("Wait() = %v, want nil", err)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the default pool group did not run the task")
	}

	subpool := NewSubpool(2)
	if err := subpool.Go(func() {}); err != nil {
		t.Fatalf("Go() = %v, want nil", err)
	}

	subpool.StopAndWait()
}

func TestGroupWaitIsReusable(t *testing.T) {
	pool := NewPool(4)
	defer pool.StopAndWait()

	group := pool.NewGroup()
	group.Submit(func() {})

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := group.Wait(); err != nil {
				t.Errorf("Wait() = %v, want nil", err)
			}
		})
	}

	wg.Wait()
}
