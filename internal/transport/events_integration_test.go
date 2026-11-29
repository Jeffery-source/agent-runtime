package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Jeffery-source/agent-runtime/internal/event"
	"github.com/Jeffery-source/agent-runtime/internal/runtime"
	"github.com/Jeffery-source/agent-runtime/internal/session"
	"github.com/Jeffery-source/agent-runtime/internal/task"
)

type eventBurstRunner struct{}

func (eventBurstRunner) Run(_ context.Context, req runtime.RunRequest) (*runtime.RunResponse, error) {
	for i := range 64 {
		req.EventSink.Emit(event.Event{Type: "progress", Data: i})
	}
	return &runtime.RunResponse{Content: "done"}, nil
}

func TestTaskCompletesBeforeFirstEventSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := task.NewManager()
		service := task.NewServiceWithPool(manager, runtime.NewExecutor(manager, eventBurstRunner{}), 1, 1)
		defer service.Shutdown()
		s := NewServer(service, session.NewManager())
		rec := doRequest(t, s, http.MethodPost, "/v1/tasks", `{"agent_id":"a","session_id":"s","input":"run"}`)
		var submitted task.Task
		if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &submitted) != nil || submitted.ID == "" {
			t.Fatalf("unexpected submission response: %d %s", rec.Code, rec.Body)
		}

		synctest.Wait()
		taskPath := "/v1/tasks/" + submitted.ID
		rec = doRequest(t, s, http.MethodGet, taskPath, "")
		var result task.Task
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil ||
			result.Status != task.StatusCompleted || result.Output != "done" {
			t.Fatalf("task did not finish before subscription: %d %s", rec.Code, rec.Body)
		}

		var want strings.Builder
		for i := 32; i < 64; i++ {
			fmt.Fprintf(&want, "event: progress\ndata: %d\n\n", i)
		}
		rec = doRequest(t, s, http.MethodGet, taskPath+"/events", "")
		if rec.Code != http.StatusOK || rec.Body.String() != want.String() {
			t.Fatalf("unexpected buffered events: %d %s", rec.Code, rec.Body)
		}
		rec = doRequest(t, s, http.MethodGet, taskPath+"/events", "")
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("unexpected reconnect response: %d %s", rec.Code, rec.Body)
		}
	})
}
