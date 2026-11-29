package task

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Jeffery-source/agent-runtime/internal/event"
)

func TestTaskEventOverflowRetainsRecentEvents(t *testing.T) {
	m := NewManager()
	task, err := m.Create("t", "a", "s", "input")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.Events(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(task.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 64; i++ {
			task.Emit(event.Event{Data: i})
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("slow or absent observer blocked task execution")
	}
	if err := m.Complete(task.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	for i := 32; i < 64; i++ {
		select {
		case e, ok := <-stream:
			if !ok || e.Data != i {
				t.Fatalf("expected event %d, got %+v, open=%v", i, e, ok)
			}
		default:
			t.Fatalf("missing buffered event %d", i)
		}
	}
	assertEventStreamClosed(t, stream)
}

func TestTaskEventsCloseDuringEmission(t *testing.T) {
	for _, status := range []Status{StatusCompleted, StatusFailed, StatusCanceled} {
		t.Run(string(status), func(t *testing.T) {
			m := NewManager()
			task, err := m.Create("t", "a", "s", "input")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(task.ID); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			for range 4 {
				wg.Go(func() {
					<-start
					for range 6 {
						task.Emit(event.Event{})
					}
				})
			}
			close(start)
			switch status {
			case StatusCompleted:
				err = m.Complete(task.ID, "", nil)
			case StatusFailed:
				err = m.Fail(task.ID, nil)
			case StatusCanceled:
				err = m.Cancel(task.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			stream := task.EventsChan()
			for len(stream) > 0 {
				<-stream
			}
			task.Emit(event.Event{Type: "late"})
			assertEventStreamClosed(t, stream)
		})
	}
}

func TestRestoredTaskEvents(t *testing.T) {
	store := NewFileStore(filepath.Join(t.TempDir(), "tasks.json"))
	if err := store.Save([]*Task{
		{ID: "done", Status: StatusCompleted},
		{ID: "pending", Status: StatusPending},
		{ID: "interrupted", Status: StatusRunning},
	}); err != nil {
		t.Fatal(err)
	}
	items, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	if err := m.Restore(items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		stream, err := m.Events(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		assertEventStreamClosed(t, stream)
	}
	if err := m.Start("pending"); err != nil {
		t.Fatal(err)
	}
	task, err := m.Get("pending")
	if err != nil {
		t.Fatal(err)
	}
	task.Emit(event.Event{Type: "resumed"})
	select {
	case e := <-task.EventsChan():
		if e.Type != "resumed" {
			t.Fatalf("unexpected event after restart: %+v", e)
		}
	default:
		t.Fatal("missing event after restart")
	}
}

func assertEventStreamClosed(t *testing.T, stream <-chan event.Event) {
	t.Helper()
	select {
	case _, open := <-stream:
		if open {
			t.Fatal("unexpected event on completed stream")
		}
	default:
		t.Fatal("completed stream is still open")
	}
}
