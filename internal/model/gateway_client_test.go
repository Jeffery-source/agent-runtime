package model

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestGatewayClientSendsToolConversation(t *testing.T) {
	const wantMessages = `[
		{"role":"user","content":"What time is it?"},
		{"role":"assistant","content":"","tool_calls":[
			{"id":"first","type":"function","function":{"name":"time","arguments":"{\"zone\":\"UTC\"}"}},
			{"id":"second","type":"function","function":{"name":"date","arguments":"{}"}}
		]},
		{"role":"tool","content":"12:00","tool_call_id":"first"},
		{"role":"tool","content":"Monday","tool_call_id":"second"}
	]`
	var want []map[string]any
	if err := json.Unmarshal([]byte(wantMessages), &want); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode gateway request: %v", err)
		} else if !reflect.DeepEqual(payload.Messages, want) {
			t.Errorf("gateway received messages %#v, want %#v", payload.Messages, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Monday at 12:00"}}]}`))
	}))
	defer server.Close()

	_, err := NewGatewayClient(server.URL).Chat(context.Background(), Request{
		Model: "test-model",
		Messages: []Message{
			{Role: "user", Content: "What time is it?"},
			{Role: "assistant", ToolCalls: []ToolCall{
				{ID: "first", Name: "time", Arguments: []byte(`{"zone":"UTC"}`)},
				{ID: "second", Name: "date", Arguments: []byte(`{}`)},
			}},
			{Role: "tool", Content: "12:00", ToolCallID: "first"},
			{Role: "tool", Content: "Monday", ToolCallID: "second"},
		},
	})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
}

func TestGatewayClientChat(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			if r.Method != http.MethodPost {
				t.Fatalf(
					"expected POST, got %s",
					r.Method,
				)
			}

			if r.URL.Path != "/chat/completions" {
				t.Fatalf(
					"expected /chat/completions, got %s",
					r.URL.Path,
				)
			}

			var req gatewayRequest

			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf(
					"decode request failed: %v",
					err,
				)
			}

			if req.Model != "qwen-plus" {
				t.Fatalf(
					"expected model qwen-plus, got %s",
					req.Model,
				)
			}

			if len(req.Messages) != 1 {
				t.Fatalf(
					"expected 1 message, got %d",
					len(req.Messages),
				)
			}

			if req.Messages[0].Content != "你好" {
				t.Fatalf(
					"unexpected message content: %s",
					req.Messages[0].Content,
				)
			}

			if req.Stream {
				t.Fatal("expected stream=false")
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			response := gatewayResponse{
				ID:    "chatcmpl-test",
				Model: "qwen-plus",
				Choices: []choice{
					{
						Index: 0,
						Message: gatewayMessage{
							Role:    "assistant",
							Content: "你好，我是 AI Assistant。",
						},
						FinishReason: "stop",
					},
				},
			}

			if err := json.NewEncoder(w).Encode(response); err != nil {
				t.Fatalf(
					"encode response failed: %v",
					err,
				)
			}
		}),
	)

	defer server.Close()

	client := NewGatewayClient(server.URL)

	response, err := client.Chat(
		context.Background(),
		Request{
			Model: "qwen-plus",
			Messages: []Message{
				{
					Role:    "user",
					Content: "你好",
				},
			},
		},
	)

	if err != nil {
		t.Fatalf(
			"chat failed: %v",
			err,
		)
	}

	if response.ID != "chatcmpl-test" {
		t.Fatalf(
			"expected ID chatcmpl-test, got %s",
			response.ID,
		)
	}

	if response.Model != "qwen-plus" {
		t.Fatalf(
			"expected model qwen-plus, got %s",
			response.Model,
		)
	}

	if response.Message.Role != "assistant" {
		t.Fatalf(
			"expected assistant role, got %s",
			response.Message.Role,
		)
	}

	if response.Message.Content != "你好，我是 AI Assistant。" {
		t.Fatalf(
			"unexpected response content: %s",
			response.Message.Content,
		)
	}

	if response.FinishReason != "stop" {
		t.Fatalf(
			"expected finish reason stop, got %s",
			response.FinishReason,
		)
	}
}

func TestGatewayClientChatError(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			http.Error(
				w,
				"internal server error",
				http.StatusInternalServerError,
			)
		}),
	)

	defer server.Close()

	client := NewGatewayClient(server.URL)

	_, err := client.Chat(
		context.Background(),
		Request{
			Model: "qwen-plus",
			Messages: []Message{
				{
					Role:    "user",
					Content: "你好",
				},
			},
		},
	)

	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestGatewayClientEmptyChoices(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			response := gatewayResponse{
				ID:      "chatcmpl-test",
				Model:   "qwen-plus",
				Choices: []choice{},
			}

			_ = json.NewEncoder(w).Encode(response)
		}),
	)

	defer server.Close()

	client := NewGatewayClient(server.URL)

	_, err := client.Chat(
		context.Background(),
		Request{
			Model: "qwen-plus",
			Messages: []Message{
				{
					Role:    "user",
					Content: "你好",
				},
			},
		},
	)

	if err == nil {
		t.Fatal("expected error for empty choices")
	}
}
