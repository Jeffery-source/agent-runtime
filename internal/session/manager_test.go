package session

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/Jeffery-source/agent-runtime/internal/message"
)

func TestSessionOwnsMessageHistory(t *testing.T) {
	m := NewManager()
	created, err := m.Create("s", "agent", "user")
	if err != nil {
		t.Fatal(err)
	}
	created.UserID = "changed"
	args := []byte(`{"city":"X"}`)
	msg := message.Message{ToolCalls: []message.ToolCall{{Name: "weather", Arguments: args}}}
	if err := m.AddMessage("s", msg); err != nil {
		t.Fatal(err)
	}
	args[0] = 'x'
	msg.ToolCalls[0].Name = "changed"
	for _, sess := range m.List() {
		sess.Messages[0].ToolCalls[0].Arguments[1] = 'y'
	}
	got, err := m.Get("s")
	if err != nil {
		t.Fatal(err)
	}
	call := got.Messages[0].ToolCalls[0]
	if got.UserID != "user" || call.Name != "weather" || string(call.Arguments) != `{"city":"X"}` {
		t.Fatalf("stored session was modified through a caller reference: %+v", got)
	}
}

func TestManagerReclaimsTurnAfterCancellation(t *testing.T) {
	m := NewManager()
	if _, err := m.Create("session", "agent", "user"); err != nil {
		t.Fatal(err)
	}
	release, err := m.AcquireTurn(t.Context(), "session")
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.AcquireTurn(canceled, "session"); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire occupied turn: %v", err)
	}
	release()
	if len(m.turns) != 0 {
		t.Fatal("turn entry retained after its holder and waiter left")
	}
	if _, err := m.AcquireTurn(canceled, "session"); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire free turn with canceled context: %v", err)
	}
	if len(m.turns) != 0 {
		t.Fatal("canceled acquisition retained a turn entry")
	}
}

func TestManagerCreateAndGet(t *testing.T) {
	manager := NewManager()

	session, err := manager.Create(
		"session-001",
		"attendance",
		"user-001",
	)

	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	if session.ID != "session-001" {
		t.Fatalf("expected session ID %q, got %q",
			"session-001",
			session.ID,
		)
	}

	if session.AgentID != "attendance" {
		t.Fatalf("expected agent ID %q, got %q",
			"attendance",
			session.AgentID,
		)
	}

	got, err := manager.Get("session-001")
	if err != nil {
		t.Fatalf("get session failed: %v", err)
	}

	if got.ID != session.ID {
		t.Fatalf("expected session ID %q, got %q",
			session.ID,
			got.ID,
		)
	}
}

func TestManagerGetNotFound(t *testing.T) {
	manager := NewManager()

	_, err := manager.Get("not-exist")

	if err != ErrSessionNotFound {
		t.Fatalf(
			"expected ErrSessionNotFound, got %v",
			err,
		)
	}
}

func TestManagerAddMessage(t *testing.T) {
	manager := NewManager()

	_, err := manager.Create(
		"session-001",
		"attendance",
		"user-001",
	)

	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	msg := message.Message{
		Role:    message.RoleUser,
		Content: "张三今天有没有迟到？",
	}

	err = manager.AddMessage("session-001", msg)
	if err != nil {
		t.Fatalf("add message failed: %v", err)
	}

	session, err := manager.Get("session-001")
	if err != nil {
		t.Fatalf("get session failed: %v", err)
	}

	if len(session.Messages) != 1 {
		t.Fatalf(
			"expected 1 message, got %d",
			len(session.Messages),
		)
	}

	if session.Messages[0].Content != msg.Content {
		t.Fatalf(
			"expected message %q, got %q",
			msg.Content,
			session.Messages[0].Content,
		)
	}
}

func TestManagerDeleteWhileTurnsAreActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewManager()
		if _, err := m.Create("room", "agent", "old-user"); err != nil {
			t.Fatal(err)
		}
		first, err := m.AcquireTurn(t.Context(), "room")
		if err != nil {
			t.Fatal(err)
		}
		waiter := make(chan func(), 1)
		go func() {
			next, err := m.AcquireTurn(t.Context(), "room")
			if err != nil {
				t.Errorf("queued turn: %v", err)
			}
			waiter <- next
		}()
		synctest.Wait()
		if err := m.Delete("room"); !errors.Is(err, ErrSessionBusy) {
			t.Errorf("delete with queued turn: %v", err)
		}
		first()
		second := <-waiter
		if second == nil {
			t.Fatal("queued turn was lost")
		}
		if err := m.Delete("room"); !errors.Is(err, ErrSessionBusy) {
			t.Errorf("delete during second turn: %v", err)
		}
		if _, err := m.Create("room", "agent", "new-user"); err == nil {
			t.Error("active session ID was reused")
		}
		second()
		if err := m.Delete("room"); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Create("room", "agent", "new-user"); err != nil {
			t.Fatalf("reuse ID after final release: %v", err)
		}
	})
}

func TestManagerDelete(t *testing.T) {
	manager := NewManager()

	_, err := manager.Create(
		"session-001",
		"attendance",
		"user-001",
	)

	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	err = manager.Delete("session-001")
	if err != nil {
		t.Fatalf("delete session failed: %v", err)
	}

	_, err = manager.Get("session-001")

	if err != ErrSessionNotFound {
		t.Fatalf(
			"expected ErrSessionNotFound after delete, got %v",
			err,
		)
	}
}

func TestManagerList(t *testing.T) {
	manager := NewManager()

	_, err := manager.Create(
		"session-001",
		"attendance",
		"user-001",
	)
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	_, err = manager.Create(
		"session-002",
		"mes",
		"user-002",
	)
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	sessions := manager.List()

	if len(sessions) != 2 {
		t.Fatalf(
			"expected 2 sessions, got %d",
			len(sessions),
		)
	}
}
