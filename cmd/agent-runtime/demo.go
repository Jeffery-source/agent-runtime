package main

import (
	"context"
	"math/rand"
	"strconv"
	"time"

	"github.com/Jeffery-source/agent-runtime/internal/model"
)

// timeTool 演示工具：获取当前服务器时间。
type timeTool struct{}

func (t *timeTool) Name() string { return "get_time" }

func (t *timeTool) Description() string { return "获取当前服务器时间" }

func (t *timeTool) InputSchema() []byte {
	return []byte(`{"type":"object","properties":{},"additionalProperties":false}`)
}

func (t *timeTool) Execute(ctx context.Context, arguments []byte) (string, error) {
	return time.Now().Format(time.RFC3339), nil
}

// Money 演示工具：获取当前货币余额。
type MoneyTool struct{}

func (t *MoneyTool) Name() string { return "get_money" }

func (t *MoneyTool) Description() string { return "获取当前货币余额" }

func (t *MoneyTool) InputSchema() []byte {
	return []byte(`{"type":"object","properties":{},"additionalProperties":false}`)
}

func (t *MoneyTool) Execute(ctx context.Context, arguments []byte) (string, error) {
	balance := rand.Intn(10) + 1
	return strconv.Itoa(balance), nil
}

// demoModel 根据当前会话的工具结果决定是否结束本轮演示。
type demoModel struct{}

const demoTimeCallID = "call-get-time"

func (m *demoModel) Chat(
	ctx context.Context,
	request model.Request,
) (*model.Response, error) {

	if n := len(request.Messages); n > 0 {
		last := request.Messages[n-1]
		if last.Role == "tool" && last.ToolCallID == demoTimeCallID {
			return &model.Response{
				ID:    "demo-call-final",
				Model: request.Model,
				Message: model.Message{
					Role:    "assistant",
					Content: "演示闭环完成：已通过 get_time 工具获取时间。",
				},
				FinishReason: "stop",
			}, nil
		}
	}

	return &model.Response{
		ID:    "demo-call-tool",
		Model: request.Model,
		Message: model.Message{
			Role: "assistant",
			ToolCalls: []model.ToolCall{{
				ID:        demoTimeCallID,
				Name:      "get_time",
				Arguments: []byte(`{}`),
			}},
		},
		FinishReason: "tool_calls",
	}, nil
}
