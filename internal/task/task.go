package task

import (
	"sync"
	"time"

	"github.com/Jeffery-source/agent-runtime/internal/event"
	"github.com/Jeffery-source/agent-runtime/internal/execution"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
)

type Task struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Input     string `json:"input"`

	Status Status `json:"status"`

	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`

	CreatedAt time.Time            `json:"created_at"`
	StartedAt *time.Time           `json:"started_at,omitempty"`
	EndedAt   *time.Time           `json:"ended_at,omitempty"`
	Execution *execution.Execution `json:"execution,omitempty"`

	events *eventStream
}

type Event struct {
	Type string    `json:"type"`
	Data any       `json:"data"`
	Time time.Time `json:"time"`
}

// Snapshots of a task share one bounded stream. Slow consumers can miss old
// events; the persisted task status and output remain available through Get.
type eventStream struct {
	mu     sync.Mutex
	queue  chan event.Event
	closed bool
}

func newEventStream() *eventStream {
	return &eventStream{queue: make(chan event.Event, 32)}
}

func (s *eventStream) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
}

func (t *Task) Emit(e event.Event) {
	s := t.events
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.queue <- e:
		return
	default:
	}
	// A reader may already have made room since the queue was full.
	select {
	case <-s.queue:
	default:
	}
	s.queue <- e
}

func (t *Task) EventsChan() <-chan event.Event {
	if t.events == nil {
		// Loaded snapshots have no live producer or persisted event history.
		ended := make(chan event.Event)
		close(ended)
		return ended
	}
	return t.events.queue
}
