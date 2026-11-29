package task

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type gatedExecutor struct {
	started chan string
	release chan struct{}
}

func (e *gatedExecutor) Execute(ctx context.Context, id string) (*Task, error) {
	e.started <- id
	<-e.release
	return &Task{ID: id}, nil
}

func TestSubmitFullQueueCreatesNoTask(t *testing.T) {
	exec := &gatedExecutor{started: make(chan string, 2), release: make(chan struct{})}
	s := NewServiceWithPool(NewManager(), exec, 1, 1)
	t.Cleanup(func() {
		close(exec.release)
		s.Shutdown()
	})
	submit := func() (*Task, error) {
		return s.Submit(t.Context(), "agent", "session", "input")
	}
	if _, err := submit(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exec.started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	if _, err := submit(); err != nil {
		t.Fatal(err)
	}
	if _, err := submit(); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("submit to full queue = %v", err)
	}
	if got := len(s.List()); got != 2 {
		t.Fatalf("found %d tasks after two accepted submissions", got)
	}
}

func TestSubmitDuringShutdown(t *testing.T) {
	const count = 32
	exec := &gatedExecutor{started: make(chan string, count), release: make(chan struct{})}
	close(exec.release)
	s := NewServiceWithPool(NewManager(), exec, 1, count)
	start := make(chan struct{})
	var group sync.WaitGroup
	for range count {
		group.Go(func() {
			<-start
			if _, err := s.Submit(t.Context(), "agent", "session", "input"); err != nil && !errors.Is(err, ErrServiceClosed) {
				t.Errorf("unexpected submit error: %v", err)
			}
		})
	}
	group.Go(func() {
		<-start
		s.Shutdown()
	})
	close(start)
	group.Wait()
	if _, err := s.Submit(t.Context(), "agent", "session", "after shutdown"); !errors.Is(err, ErrServiceClosed) {
		t.Fatalf("submit after shutdown = %v", err)
	}
	if got, want := len(exec.started), len(s.List()); got != want {
		t.Fatalf("drained %d tasks, recorded %d", got, want)
	}
}
