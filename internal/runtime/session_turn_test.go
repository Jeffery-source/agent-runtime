package runtime

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/Jeffery-source/agent-runtime/internal/agent"
	"github.com/Jeffery-source/agent-runtime/internal/message"
	"github.com/Jeffery-source/agent-runtime/internal/model"
	"github.com/Jeffery-source/agent-runtime/internal/session"
	"github.com/Jeffery-source/agent-runtime/internal/tool"
)

type turnModel struct{}

func (turnModel) Chat(_ context.Context, req model.Request) (*model.Response, error) {
	last := req.Messages[len(req.Messages)-1]
	reply := model.Message{Role: "assistant", Content: "reply to " + last.Content}
	if last.Role == "user" && last.Content == "first" {
		reply = model.Message{Role: "assistant", ToolCalls: []model.ToolCall{{ID: "call", Name: "query_attendance"}}}
	}
	return &model.Response{Message: reply}, nil
}

type pausedTurnTool struct {
	attendanceTool
	started chan struct{}
	resume  chan struct{}
}

func (p *pausedTurnTool) Execute(context.Context, []byte) (string, error) {
	close(p.started)
	<-p.resume
	return "tool result", nil
}

func TestRuntimeSerializesTurnsWithinSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		agents := agent.NewRegistry()
		if err := agents.Register(&agent.Agent{ID: "agent", Tools: []string{"query_attendance"}}); err != nil {
			t.Fatal(err)
		}
		sessions := session.NewManager()
		for _, id := range []string{"shared", "independent"} {
			if _, err := sessions.Create(id, "agent", "user"); err != nil {
				t.Fatal(err)
			}
		}
		tools := tool.NewRegistry()
		paused := &pausedTurnTool{started: make(chan struct{}), resume: make(chan struct{})}
		if err := tools.Register(paused); err != nil {
			t.Fatal(err)
		}
		type result struct {
			resp *RunResponse
			err  error
		}
		run := func(ctx context.Context, rt *Runtime, id, input string) <-chan result {
			done := make(chan result, 1)
			go func() {
				resp, err := rt.Run(ctx, RunRequest{AgentID: "agent", SessionID: id, Input: input})
				done <- result{resp, err}
			}()
			return done
		}

		firstRuntime := New(agents, sessions, turnModel{}, tools, nil)
		secondRuntime := New(agents, sessions, turnModel{}, tools, nil)
		first := run(t.Context(), firstRuntime, "shared", "first")
		<-paused.started
		second := run(t.Context(), secondRuntime, "shared", "second")
		ctx, cancel := context.WithCancel(t.Context())
		waiter := run(ctx, secondRuntime, "shared", "canceled")
		synctest.Wait()
		cancel()
		if got := <-waiter; !errors.Is(got.err, context.Canceled) || got.resp == nil || got.resp.Status != RunStatusCanceled {
			t.Errorf("canceled waiter returned %+v", got)
		}
		if got := <-run(t.Context(), secondRuntime, "independent", "other"); got.err != nil || got.resp.Content != "reply to other" {
			t.Errorf("independent session returned %+v", got)
		}
		partial, err := sessions.Get("shared")
		if err != nil || len(partial.Messages) != 2 || len(partial.Messages[1].ToolCalls) != 1 {
			t.Errorf("history while the tool is blocked: %+v, error %v", partial, err)
		}

		close(paused.resume)
		if got := <-first; got.err != nil || got.resp.Content != "reply to tool result" {
			t.Errorf("first turn returned %+v", got)
		}
		if got := <-second; got.err != nil || got.resp.Content != "reply to second" {
			t.Errorf("second turn returned %+v", got)
		}
		history, err := sessions.Get("shared")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"first", "", "tool result", "reply to tool result", "second", "reply to second"}
		if len(history.Messages) != len(want) {
			t.Fatalf("unexpected history: %+v", history.Messages)
		}
		for i, content := range want {
			if history.Messages[i].Content != content {
				t.Errorf("message %d content %q, want %q", i, history.Messages[i].Content, content)
			}
		}
		if history.Messages[2].Role != message.RoleTool || history.Messages[2].ToolCallID != "call" {
			t.Errorf("tool result lost its call ID: %+v", history.Messages[2])
		}
	})
}
