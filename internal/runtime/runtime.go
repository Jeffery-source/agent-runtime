package runtime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/Jeffery-source/agent-runtime/internal/agent"
	"github.com/Jeffery-source/agent-runtime/internal/agentcontext"
	"github.com/Jeffery-source/agent-runtime/internal/event"
	"github.com/Jeffery-source/agent-runtime/internal/execution"
	"github.com/Jeffery-source/agent-runtime/internal/memory"
	"github.com/Jeffery-source/agent-runtime/internal/message"
	"github.com/Jeffery-source/agent-runtime/internal/model"
	"github.com/Jeffery-source/agent-runtime/internal/session"
	"github.com/Jeffery-source/agent-runtime/internal/skill"
	"github.com/Jeffery-source/agent-runtime/internal/task"
	"github.com/Jeffery-source/agent-runtime/internal/tool"
)

const DefaultMaxIterations = 10

type Runtime struct {
	agents   *agent.Registry
	sessions *session.Manager
	model    model.Client
	tools    *tool.Registry
	skills   *skill.Registry
	tasks    *task.Manager
	mem      memory.Memory
}

func New(
	agents *agent.Registry,
	sessions *session.Manager,
	modelClient model.Client,
	tools *tool.Registry,
	tasks *task.Manager,
) *Runtime {
	return &Runtime{
		agents:   agents,
		sessions: sessions,
		model:    modelClient,
		tools:    tools,
		tasks:    tasks,
		skills:   skill.NewRegistry(),
	}
}
func (r *Runtime) SetSkillRegistry(
	skills *skill.Registry,
) {
	if skills != nil {
		r.skills = skills
	}
}

// SetMemory 注入可插拔的会话消息持久化后端。可选：不设置则仅在内存中维护。
func (r *Runtime) SetMemory(mem memory.Memory) {
	r.mem = mem
}

type RunRequest struct {
	AgentID   string
	SessionID string
	Input     string
	EventSink event.Sink
}

type RunResponse struct {
	SessionID string               `json:"session_id"`
	Content   string               `json:"content"`
	Status    RunStatus            `json:"status"`
	Execution *execution.Execution `json:"execution,omitempty"`
}

func (r *Runtime) Run(
	ctx context.Context,
	req RunRequest,
) (*RunResponse, error) {

	if req.AgentID == "" {
		return nil, ErrEmptyAgentID
	}

	if req.SessionID == "" {
		return nil, ErrEmptySessionID
	}

	if req.Input == "" {
		return nil, ErrEmptyInput
	}

	ag, err := r.agents.Get(req.AgentID)
	if err != nil {
		return nil, fmt.Errorf(
			"%w: %v",
			ErrAgentNotFound,
			err,
		)
	}

	release, err := r.sessions.AcquireTurn(ctx, req.SessionID)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return &RunResponse{SessionID: req.SessionID, Status: RunStatusCanceled}, err
		}
		return nil, fmt.Errorf(
			"%w: %v",
			ErrSessionNotFound,
			err,
		)
	}
	defer release()

	err = r.saveMessage(
		ctx,
		req.SessionID,
		message.Message{
			Role:    message.RoleUser,
			Content: req.Input,
		},
	)
	if err != nil {
		return nil, fmt.Errorf(
			"add user message: %w",
			err,
		)
	}

	exec := execution.NewExecution()

	exec.AddStep(execution.Step{
		Type:      execution.StepInput,
		Iteration: 0,
		Content:   req.Input,
	})
	content, err := r.runLoop(
		ctx,
		ag,
		req.SessionID,
		exec,
		req.EventSink,
	)
	if err != nil {

		status := RunStatusFailed

		if errors.Is(err, context.Canceled) ||
			errors.Is(err, context.DeadlineExceeded) {
			status = RunStatusCanceled
		}

		return &RunResponse{
			SessionID: req.SessionID,
			Content:   content,
			Status:    status,
			Execution: exec,
		}, err
	}

	return &RunResponse{
		SessionID: req.SessionID,
		Content:   content,
		Status:    RunStatusCompleted,
		Execution: exec,
	}, nil
}
func (r *Runtime) skillInstructions(ag *agent.Agent) string {
	if r.skills == nil || len(ag.Skills) == 0 {
		return ""
	}

	var instructions []string

	for _, skillID := range ag.Skills {
		s, ok := r.skills.Get(skillID)
		if !ok {
			continue
		}

		if s.Instructions != "" {
			instructions = append(instructions, s.Instructions)
		}
	}

	return strings.Join(instructions, "\n\n")
}
func (r *Runtime) runLoop(
	ctx context.Context,
	ag *agent.Agent,
	sessionID string,
	exec *execution.Execution,
	sink event.Sink,
) (string, error) {

	maxIterations := ag.MaxIterations

	if maxIterations <= 0 {
		maxIterations = DefaultMaxIterations
	}

	for iteration := 0; iteration < maxIterations; iteration++ {

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		sessionData, err := r.sessions.Get(sessionID)
		if err != nil {
			return "", fmt.Errorf(
				"get session %q: %w",
				sessionID,
				fmt.Errorf("%w: %v", ErrSessionNotFound, err),
			)
		}

		skillDefs := r.skillDefinitions(ag)
		skillInstructions := r.skillInstructions(ag)

		// 组装上下文：system prompt + 会话历史 + 工具定义。
		toolDefs, offered := r.toolDefinitions(ag)
		agentCtx := agentcontext.Build(
			ag.SystemPrompt,
			skillInstructions,
			sessionData.Messages,
			toolDefs,
		)

		log.Printf(
			"[agent] iteration=%d model=%s messages=%d skills=%d tools=%d",
			iteration+1,
			ag.Model,
			len(agentCtx.ToModelMessages()),
			len(skillDefs),
			len(toolDefs),
		)
		if sink != nil {
			sink.Emit(event.Event{
				Type: "model_call",
				Data: map[string]any{
					"iteration": iteration + 1,
					"model":     ag.Model,
					"messages":  len(agentCtx.ToModelMessages()),
					"tools":     len(toolDefs),
				},
			})
		}

		response, err := r.model.Chat(
			ctx,
			model.Request{
				Model:          ag.Model,
				Messages:       agentCtx.ToModelMessages(),
				Temperature:    ag.Temperature,
				ConversationID: ag.ConversationID,
				Tools:          toolDefs,
			},
		)

		if err != nil {

			if errors.Is(err, context.Canceled) ||
				errors.Is(err, context.DeadlineExceeded) {
				return "", err
			}

			return "", fmt.Errorf(
				"%w: %v",
				ErrModelCall,
				err,
			)
		}
		if sink != nil {
			sink.Emit(event.Event{
				Type: "model_response",
				Data: map[string]any{
					"iteration":     iteration + 1,
					"finish_reason": response.FinishReason,
					"tool_calls":    len(response.Message.ToolCalls),
				},
			})
		}
		hasToolCalls := len(response.Message.ToolCalls) > 0

		if hasToolCalls {

			decision := execution.DecisionCallTool

			if len(response.Message.ToolCalls) > 1 {
				decision = execution.DecisionCallTools
			}

			summary := buildDecisionSummary(
				response.Message.ToolCalls,
			)

			exec.AddStep(execution.Step{
				Type:      execution.StepDecision,
				Iteration: iteration + 1,
				Decision:  decision,
				Summary:   summary,
				Reasoning: response.Message.Reasoning,
			})
			if sink != nil {
				sink.Emit(event.Event{
					Type: "decision",
					Data: map[string]any{
						"iteration": iteration + 1,
						"decision":  decision,
						"summary":   summary,
						"reasoning": response.Message.Reasoning,
					},
				})
			}
		}
		log.Printf(
			"[agent] iteration=%d finish_reason=%s tool_calls=%d decision=%s",
			iteration+1,
			response.FinishReason,
			len(response.Message.ToolCalls),
			func() string {
				if len(response.Message.ToolCalls) > 0 {
					return "call_tools"
				}
				return "finish"
			}(),
		)
		// 没有 Tool Call，Agent 完成。
		if len(response.Message.ToolCalls) == 0 {
			log.Printf(
				"[agent] final_response iteration=%d content=%s",
				iteration+1,
				response.Message.Content,
			)
			exec.AddStep(execution.Step{
				Type:      execution.StepFinish,
				Iteration: iteration + 1,
				Content:   response.Message.Content,
			})
			if sink != nil {
				sink.Emit(event.Event{
					Type: "final",
					Data: map[string]any{
						"iteration": iteration + 1,
						"content":   response.Message.Content,
					},
				})
			}
			for _, step := range exec.GetSteps() {
				if step.ToolCall != nil {
					log.Printf(
						"[execution] id=%s type=%s iteration=%d tool_id=%s tool_name=%s arguments=%s result=%s",
						step.ID,
						step.Type,
						step.Iteration,
						step.ToolCall.ID,
						step.ToolCall.Name,
						string(step.ToolCall.Arguments),
						step.Result,
					)
				} else {
					log.Printf(
						"[execution] id=%s type=%s iteration=%d content=%s reasoning=%s result=%s",
						step.ID,
						step.Type,
						step.Iteration,
						step.Content,
						step.Reasoning,
						step.Result,
					)
				}
			}
			err := r.saveMessage(
				ctx,
				sessionID,
				message.Message{
					Role:    message.RoleAssistant,
					Content: response.Message.Content,
				},
			)
			if err != nil {
				return "", fmt.Errorf(
					"add assistant message: %w",
					err,
				)
			}

			return response.Message.Content, nil
		}

		calls, err := r.resolveToolCalls(response.Message.ToolCalls, offered)
		if err != nil {
			return "", err
		}

		// 保存 Assistant Tool Call。
		err = r.saveMessage(
			ctx,
			sessionID,
			message.Message{
				Role:      message.RoleAssistant,
				Content:   response.Message.Content,
				ToolCalls: convertToolCalls(response.Message.ToolCalls),
			},
		)
		if err != nil {
			return "", fmt.Errorf(
				"add tool call message: %w",
				err,
			)
		}
		for _, call := range response.Message.ToolCalls {
			log.Printf(
				"[agent] tool_call id=%s name=%s arguments=%s",
				call.ID,
				call.Name,
				string(call.Arguments),
			)
		}
		// 执行 Tool Calls。
		err = r.executeToolCalls(
			ctx,
			sessionID,
			calls,
			exec,
			iteration+1,
			sink,
		)
		if err != nil {
			return "", err
		}
	}
	log.Printf("[execution] steps=%+v", exec.GetSteps())
	return "", ErrMaxIterations
}

// skillDefinitions 把 Agent 配置的 Skill 名称解析为 Skill 列表。
func (r *Runtime) skillDefinitions(
	ag *agent.Agent,
) []*skill.Skill {

	if len(ag.Skills) == 0 {
		return nil
	}

	skills := make([]*skill.Skill, 0, len(ag.Skills))

	for _, id := range ag.Skills {
		s, ok := r.skills.Get(id)
		if !ok {
			log.Printf(
				"[agent] skill_not_found id=%s",
				id,
			)
			continue
		}

		skills = append(skills, s)
	}

	return skills
}

// toolDefinitions 把 Agent 配置的工具名解析为工具契约列表。
func (r *Runtime) toolDefinitions(
	ag *agent.Agent,
) ([]model.ToolDefinition, map[string]bool) {

	if len(ag.Tools) == 0 {
		return nil, nil
	}

	defs := make([]model.ToolDefinition, 0, len(ag.Tools))
	offered := make(map[string]bool, len(ag.Tools))

	for _, name := range ag.Tools {
		t, err := r.tools.Get(name)
		if err != nil {
			continue
		}
		offered[name] = true
		defs = append(defs, model.ToolDefinition{
			Name:        name,
			Description: t.Description(),
			InputSchema: t.InputSchema(),
		})
	}

	return defs, offered
}

// saveMessage 先写入会话，再（可选）同步到持久化后端。
func (r *Runtime) saveMessage(
	ctx context.Context,
	sessionID string,
	msg message.Message,
) error {

	if err := r.sessions.AddMessage(sessionID, msg); err != nil {
		return err
	}

	if r.mem != nil {
		// 持久化失败不阻塞 Agent 主流程。
		_ = r.mem.Save(ctx, sessionID, msg)
	}

	return nil
}

type resolvedToolCall struct {
	model.ToolCall
	implementation tool.Tool
}

// Validate the whole batch before saving its assistant message or running any tool.
func (r *Runtime) resolveToolCalls(calls []model.ToolCall, offered map[string]bool) ([]resolvedToolCall, error) {
	resolved := make([]resolvedToolCall, 0, len(calls))
	for _, call := range calls {
		if !offered[call.Name] {
			return nil, fmt.Errorf("%w: %q was not offered to this agent", ErrToolNotFound, call.Name)
		}
		implementation, err := r.tools.Get(call.Name)
		if err != nil {
			return nil, fmt.Errorf("%w: %q", ErrToolNotFound, call.Name)
		}
		resolved = append(resolved, resolvedToolCall{ToolCall: call, implementation: implementation})
	}
	return resolved, nil
}

func (r *Runtime) executeToolCalls(
	ctx context.Context,
	sessionID string,
	toolCalls []resolvedToolCall,
	exec *execution.Execution,
	iteration int,
	sink event.Sink,
) error {

	for _, toolCall := range toolCalls {

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		log.Printf(
			"[agent] executing_tool name=%s arguments=%s",
			toolCall.Name,
			string(toolCall.Arguments),
		)
		exec.AddStep(execution.Step{
			Type:      execution.StepAction,
			Iteration: iteration,
			ToolCall: &execution.ToolCallInfo{
				ID:        toolCall.ID,
				Name:      toolCall.Name,
				Arguments: string(toolCall.Arguments),
			},
		})
		if sink != nil {
			sink.Emit(event.Event{
				Type: "tool_call",
				Data: map[string]any{
					"iteration": iteration,
					"id":        toolCall.ID,
					"name":      toolCall.Name,
					"arguments": string(toolCall.Arguments),
				},
			})
		}
		result, err := toolCall.implementation.Execute(
			ctx,
			toolCall.Arguments,
		)
		log.Printf(
			"[agent] tool_result name=%s result=%s error=%v",
			toolCall.Name,
			result,
			err,
		)
		if err != nil {
			if errors.Is(err, context.Canceled) ||
				errors.Is(err, context.DeadlineExceeded) {
				return err
			}

			// Tool 业务错误作为 Tool Result 返回给 Model。
			result = err.Error()
		}
		if sink != nil {
			sink.Emit(event.Event{
				Type: "tool_result",
				Data: map[string]any{
					"iteration": iteration,
					"id":        toolCall.ID,
					"name":      toolCall.Name,
					"result":    result,
				},
			})
		}
		exec.AddStep(execution.Step{
			Type:      execution.StepObservation,
			Iteration: iteration,
			ToolCall: &execution.ToolCallInfo{
				ID:        toolCall.ID,
				Name:      toolCall.Name,
				Arguments: string(toolCall.Arguments),
			},
			Result: result,
		})
		err = r.saveMessage(
			ctx,
			sessionID,
			message.Message{
				Role:       message.RoleTool,
				Content:    result,
				ToolCallID: toolCall.ID,
			},
		)

		if err != nil {
			return fmt.Errorf(
				"add tool result: %w",
				err,
			)
		}
	}

	return nil
}

func convertToolCalls(
	calls []model.ToolCall,
) []message.ToolCall {

	result := make(
		[]message.ToolCall,
		0,
		len(calls),
	)

	for _, call := range calls {
		result = append(
			result,
			message.ToolCall{
				ID:        call.ID,
				Name:      call.Name,
				Arguments: call.Arguments,
			},
		)
	}

	return result
}

func buildDecisionSummary(
	toolCalls []model.ToolCall,
) string {

	names := make([]string, 0)

	for _, call := range toolCalls {
		names = append(names, call.Name)
	}

	switch len(names) {

	case 1:
		return "调用工具查询：" + names[0]

	default:
		return "调用多个工具查询：" +
			strings.Join(names, "、")
	}
}
