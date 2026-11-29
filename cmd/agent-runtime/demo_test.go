package main

import (
	"context"
	"testing"

	"github.com/Jeffery-source/agent-runtime/internal/model"
)

func TestDemoModelInterleavedConversations(t *testing.T) {
	client := &demoModel{}
	requests := []model.Request{
		{Messages: []model.Message{{Role: "user", Content: "first session"}}},
		{Messages: []model.Message{{Role: "user", Content: "second session"}}},
	}

	// Start both conversations before either receives a tool result.
	for i := range requests {
		reply, err := client.Chat(context.Background(), requests[i])
		if err != nil {
			t.Fatal(err)
		}
		calls := reply.Message.ToolCalls
		if len(calls) != 1 || calls[0].Name != "get_time" {
			t.Fatalf("session %d: expected a time tool call, got %+v", i, reply)
		}
		requests[i].Messages = append(requests[i].Messages, reply.Message,
			model.Message{Role: "tool", ToolCallID: calls[0].ID, Content: "12:00"})
	}

	for i, req := range requests {
		reply, err := client.Chat(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if reply.FinishReason != "stop" || reply.Message.Content == "" {
			t.Fatalf("session %d: expected final answer after tool result, got %+v", i, reply)
		}
		req.Messages = append(req.Messages, reply.Message, model.Message{Role: "user", Content: "again"})
		reply, err = client.Chat(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if reply.FinishReason != "tool_calls" {
			t.Fatalf("session %d: expected another tool call for a new turn, got %+v", i, reply)
		}
	}
}
