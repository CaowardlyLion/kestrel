package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/tools"
)

const maxToolIterations = 15

// Engine coordinates chat turns, durable task runs, memory recall, and tool execution.
type Engine struct {
	store  *db.Store
	router *llm.Router
	mem    *memory.Engine
	tools  *tools.Registry
	broker *RunEventBroker
}

// NewEngine creates an agent Engine.
func NewEngine(store *db.Store, router *llm.Router, mem *memory.Engine, toolReg *tools.Registry) *Engine {
	return &Engine{
		store:  store,
		router: router,
		mem:    mem,
		tools:  toolReg,
		broker: NewRunEventBroker(),
	}
}

// Broker returns the RunEventBroker used for live task run SSE streams.
func (e *Engine) Broker() *RunEventBroker {
	return e.broker
}

// RunChatTurn processes a user message in a chat session, streaming LLM deltas and
// looping up to 15 tool iterations. If a tool requires approval, it emits an
// "approval_required" event and stops cleanly without failing.
func (e *Engine) RunChatTurn(ctx context.Context, sessionID, userContent string, onEvent func(ChatEvent)) error {
	return e.RunChatTurnWithImages(ctx, sessionID, userContent, nil, onEvent)
}

// RunChatTurnWithImages processes a user message (with optional base64/data-URI images)
// in a chat session, streaming LLM deltas and looping up to 15 tool iterations.
func (e *Engine) RunChatTurnWithImages(ctx context.Context, sessionID, userContent string, images []string, onEvent func(ChatEvent)) error {
	emit := func(typ string, data map[string]any) {
		if onEvent != nil {
			onEvent(ChatEvent{Type: typ, Data: data})
		}
	}
	fail := func(prefix string, err error) error {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil
		}
		emit("error", map[string]any{"error": err.Error()})
		return fmt.Errorf("%s: %w", prefix, err)
	}

	sess, err := e.store.GetSession(ctx, sessionID)
	if err != nil {
		return fail(fmt.Sprintf("get session %q", sessionID), err)
	}

	ag, err := e.store.GetAgent(ctx, sess.AgentID)
	if err != nil {
		return fail(fmt.Sprintf("get agent %q", sess.AgentID), err)
	}

	var projectRoot string
	if sess.ProjectID != "" {
		proj, err := e.store.GetProject(ctx, sess.ProjectID)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return fail(fmt.Sprintf("get project %q", sess.ProjectID), err)
		}
		if proj != nil {
			projectRoot = proj.RootPath
		}
	}

	metaJSON := "{}"
	if len(images) > 0 {
		if b, mErr := json.Marshal(map[string]any{
			"image_count": len(images),
			"images":      images,
		}); mErr == nil {
			metaJSON = string(b)
		}
	}

	if err := e.store.AddMessage(ctx, &db.ChatMessage{
		SessionID:    sessionID,
		Role:         string(llm.RoleUser),
		Content:      userContent,
		MetadataJSON: metaJSON,
	}); err != nil {
		return fail("save user message", err)
	}

	prov, err := e.router.Get(ag.Provider)
	if err != nil {
		return fail(fmt.Sprintf("get provider %q", ag.Provider), err)
	}
	isLocal := prov.IsLocal()

	history, err := e.store.ListMessages(ctx, sessionID)
	if err != nil {
		return fail("list messages", err)
	}
	recentUserHistory := recentUserMessages(history, 5)

	memStart := time.Now()
	sysPrompt, recalled, err := BuildSystemPromptWithHistory(ctx, e.store, e.mem, ag, sess.ProjectID, "", isLocal, userContent, recentUserHistory)
	if err != nil {
		return fail("build system prompt", err)
	}
	memoryMs := time.Since(memStart).Milliseconds()

	emit("meta", map[string]any{
		"session_id":     sessionID,
		"agent_id":       ag.ID,
		"provider":       ag.Provider,
		"model":          ag.Model,
		"recalled_count": len(recalled),
	})

	messages := dbMessagesToLLM(history)
	if len(images) > 0 && len(messages) > 0 && messages[len(messages)-1].Role == llm.RoleUser {
		messages[len(messages)-1].Images = images
	}

	var allTools []llm.ToolDef
	if e.tools != nil {
		allTools, err = e.tools.ListLLMTools(ctx, ag.ID, "")
		if err != nil {
			return fail("list tools", err)
		}
	}

	useOnDemand := isLocal && len(allTools) > 6
	var loadedTools map[string]bool
	if useOnDemand {
		allTools = append(allTools, toolLoadDef())
		loadedTools = make(map[string]bool)
		_, indexPrompt := tools.BuildOnDemandTools(allTools, loadedTools)
		if indexPrompt != "" {
			sysPrompt += "\n" + indexPrompt
		}
	}

	turnStart := time.Now()
	var ttftMs int64
	var gotFirstDelta bool
	var totalPromptTokens, totalCompletionTokens int

	for iter := 0; iter < maxToolIterations; iter++ {
		if ctx.Err() != nil {
			return nil
		}

		toolDefs := allTools
		if useOnDemand {
			toolDefs, _ = tools.BuildOnDemandTools(allTools, loadedTools)
		}

		resp, err := prov.StreamChat(ctx, llm.ChatRequest{
			Model:        ag.Model,
			SystemPrompt: sysPrompt,
			Messages:     messages,
			Tools:        toolDefs,
			Temperature:  ag.Temperature,
			MaxTokens:    ag.MaxTokens,
			ProjectRoot:  projectRoot,
		}, func(se llm.StreamEvent) {
			if se.Type == llm.EventDelta && se.Delta != "" {
				if !gotFirstDelta {
					gotFirstDelta = true
					ttftMs = time.Since(turnStart).Milliseconds()
				}
				emit("delta", map[string]any{"delta": se.Delta})
			}
		})
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return nil
			}
			emit("error", map[string]any{"error": err.Error()})
			return fmt.Errorf("stream chat: %w", err)
		}
		totalPromptTokens += resp.Usage.PromptTokens
		totalCompletionTokens += resp.Usage.CompletionTokens

		tcJSON := "[]"
		if len(resp.ToolCalls) > 0 {
			if b, mErr := json.Marshal(resp.ToolCalls); mErr == nil {
				tcJSON = string(b)
			}
		}

		if err := e.store.AddMessage(ctx, &db.ChatMessage{
			SessionID:     sessionID,
			Role:          string(llm.RoleAssistant),
			Content:       resp.Content,
			ToolCallsJSON: tcJSON,
		}); err != nil {
			emit("error", map[string]any{"error": err.Error()})
			return fmt.Errorf("save assistant message: %w", err)
		}

		messages = append(messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		if len(resp.ToolCalls) == 0 {
			totalMs := time.Since(turnStart).Milliseconds()
			_ = e.RecordUsage(ctx, sessionID, "", ag.ID, ag.Provider, ag.Model, totalPromptTokens, totalCompletionTokens, totalMs)
			emit("done", map[string]any{
				"content": resp.Content,
				"usage":   resp.Usage,
				"timings": map[string]any{
					"memory_ms": memoryMs,
					"ttft_ms":   ttftMs,
					"total_ms":  totalMs,
				},
			})
			return nil
		}

		for _, tc := range resp.ToolCalls {
			if ctx.Err() != nil {
				return nil
			}

			emit("tool_start", map[string]any{
				"tool_call_id": tc.ID,
				"tool_name":    tc.Name,
				"arguments":    json.RawMessage(tc.Arguments),
			})

			execCtx := tools.ExecContext{
				AgentID:      ag.ID,
				ProjectID:    sess.ProjectID,
				ProjectRoot:  projectRoot,
				SessionID:    sessionID,
				IsLocalModel: isLocal,
			}

			var out string
			var toolErr error
			if tc.Name == tools.ToolLoadName {
				out, toolErr = tools.HandleToolLoad(allTools, loadedTools, tc.Arguments)
			} else if e.tools == nil {
				toolErr = errors.New("tool registry is not configured")
			} else {
				out, toolErr = e.tools.Invoke(ctx, execCtx, tc.Name, tc.Arguments)
			}

			if toolErr != nil {
				if ctx.Err() != nil || errors.Is(toolErr, context.Canceled) {
					return nil
				}
				var apprReq *tools.ErrApprovalRequired
				if errors.As(toolErr, &apprReq) {
					emit("approval_required", map[string]any{
						"approval":     apprReq.Approval,
						"tool_call_id": tc.ID,
						"tool_name":    tc.Name,
					})
					return nil
				}
				out = fmt.Sprintf("error: %v", toolErr)
				emit("tool_result", map[string]any{
					"tool_call_id": tc.ID,
					"tool_name":    tc.Name,
					"output":       out,
					"is_error":     true,
				})
			} else {
				emit("tool_result", map[string]any{
					"tool_call_id": tc.ID,
					"tool_name":    tc.Name,
					"output":       out,
					"is_error":     false,
				})
			}

			if err := e.store.AddMessage(ctx, &db.ChatMessage{
				SessionID:  sessionID,
				Role:       string(llm.RoleTool),
				Content:    out,
				ToolCallID: tc.ID,
			}); err != nil {
				emit("error", map[string]any{"error": err.Error()})
				return fmt.Errorf("save tool message: %w", err)
			}

			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				Content:    out,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}
	}

	totalMs := time.Since(turnStart).Milliseconds()
	_ = e.RecordUsage(ctx, sessionID, "", ag.ID, ag.Provider, ag.Model, totalPromptTokens, totalCompletionTokens, totalMs)
	emit("done", map[string]any{
		"max_iterations_reached": true,
		"timings": map[string]any{
			"memory_ms": memoryMs,
			"ttft_ms":   ttftMs,
			"total_ms":  totalMs,
		},
	})
	return nil
}

func recentUserMessages(msgs []db.ChatMessage, limit int) []string {
	if limit <= 0 || len(msgs) <= 1 {
		return nil
	}
	// Exclude the just-appended final user message so History contains prior turns.
	prior := msgs[:len(msgs)-1]
	var out []string
	for i := len(prior) - 1; i >= 0 && len(out) < limit; i-- {
		if prior[i].Role == string(llm.RoleUser) && strings.TrimSpace(prior[i].Content) != "" {
			out = append(out, prior[i].Content)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// ExecuteApprovedChatTool executes a previously approved tool call for a chat session
// and appends the resulting tool message to the session.
func (e *Engine) ExecuteApprovedChatTool(ctx context.Context, approvalID string) (string, error) {
	appr, err := e.store.GetApproval(ctx, approvalID)
	if err != nil {
		return "", fmt.Errorf("get approval %q: %w", approvalID, err)
	}

	var projectID, projectRoot string
	if appr.SessionID != "" {
		sess, err := e.store.GetSession(ctx, appr.SessionID)
		if err != nil {
			return "", fmt.Errorf("get session %q: %w", appr.SessionID, err)
		}
		projectID = sess.ProjectID
		if projectID != "" {
			proj, err := e.store.GetProject(ctx, projectID)
			if err == nil && proj != nil {
				projectRoot = proj.RootPath
			}
		}
	}

	var isLocal bool
	if ag, err := e.store.GetAgent(ctx, appr.AgentID); err == nil {
		if prov, err := e.router.Get(ag.Provider); err == nil {
			isLocal = prov.IsLocal()
		}
	}

	execCtx := tools.ExecContext{
		AgentID:      appr.AgentID,
		ProjectID:    projectID,
		ProjectRoot:  projectRoot,
		SessionID:    appr.SessionID,
		IsLocalModel: isLocal,
		ApprovedID:   approvalID,
	}

	out, err := e.tools.Invoke(ctx, execCtx, appr.ToolName, json.RawMessage(appr.ParamsJSON))
	if err != nil {
		return "", err
	}

	if appr.SessionID != "" {
		toolCallID := e.findMatchingToolCallID(ctx, appr.SessionID, appr.ToolName, appr.ParamsJSON)
		if err := e.store.AddMessage(ctx, &db.ChatMessage{
			SessionID:  appr.SessionID,
			Role:       string(llm.RoleTool),
			Content:    out,
			ToolCallID: toolCallID,
		}); err != nil {
			return out, fmt.Errorf("append tool result message: %w", err)
		}
	}

	return out, nil
}

func (e *Engine) findMatchingToolCallID(ctx context.Context, sessionID, toolName, paramsJSON string) string {
	msgs, err := e.store.ListMessages(ctx, sessionID)
	if err != nil {
		return ""
	}
	normParams := strings.TrimSpace(paramsJSON)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != string(llm.RoleAssistant) || msgs[i].ToolCallsJSON == "" || msgs[i].ToolCallsJSON == "[]" {
			continue
		}
		var tcs []llm.ToolCall
		if err := json.Unmarshal([]byte(msgs[i].ToolCallsJSON), &tcs); err != nil {
			continue
		}
		for _, tc := range tcs {
			if tc.Name == toolName && strings.TrimSpace(string(tc.Arguments)) == normParams {
				return tc.ID
			}
		}
		for _, tc := range tcs {
			if tc.Name == toolName {
				return tc.ID
			}
		}
	}
	return ""
}

func dbMessagesToLLM(msgs []db.ChatMessage) []llm.Message {
	out := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		msg := llm.Message{
			Role:       llm.Role(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		}
		if m.Role == string(llm.RoleAssistant) && m.ToolCallsJSON != "" && m.ToolCallsJSON != "[]" {
			var tcs []llm.ToolCall
			if err := json.Unmarshal([]byte(m.ToolCallsJSON), &tcs); err == nil {
				msg.ToolCalls = tcs
			}
		}
		out = append(out, msg)
	}
	return out
}

func toolLoadDef() llm.ToolDef {
	return llm.ToolDef{
		Name:        tools.ToolLoadName,
		Description: "Load full parameter schemas for one or more on-demand tools by name before calling them.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Single tool name to load",
				},
				"names": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "List of tool names to load",
				},
			},
		},
	}
}
