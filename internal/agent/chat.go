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

const (
	maxToolIterations  = 15
	maxAttachedFileLen = 64 * 1024
)

// AttachedFile represents a text file attached to a chat turn.
type AttachedFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// ChatTurnOptions configures optional inputs and per-turn overrides for a chat turn.
type ChatTurnOptions struct {
	Images        []string
	Files         []AttachedFile
	ModelOverride string
}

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
	return e.RunChatTurnWithOptions(ctx, sessionID, userContent, ChatTurnOptions{}, onEvent)
}

// RunChatTurnWithImages processes a user message (with optional base64/data-URI images)
// in a chat session, streaming LLM deltas and looping up to 15 tool iterations.
func (e *Engine) RunChatTurnWithImages(ctx context.Context, sessionID, userContent string, images []string, onEvent func(ChatEvent)) error {
	return e.RunChatTurnWithOptions(ctx, sessionID, userContent, ChatTurnOptions{Images: images}, onEvent)
}

// RunChatTurnWithOptions processes a user message with optional images, attached files,
// model override, and @AgentName prefix routing.
func (e *Engine) RunChatTurnWithOptions(ctx context.Context, sessionID, userContent string, opts ChatTurnOptions, onEvent func(ChatEvent)) error {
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

	ag, err := e.resolveTurnAgent(ctx, sess.AgentID, userContent)
	if err != nil {
		return fail(fmt.Sprintf("get agent %q", sess.AgentID), err)
	}
	if trimmedModel := strings.TrimSpace(opts.ModelOverride); trimmedModel != "" {
		ag.Model = trimmedModel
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

	metaMap := make(map[string]any)
	if len(opts.Images) > 0 {
		metaMap["image_count"] = len(opts.Images)
		metaMap["images"] = opts.Images
	}
	if len(opts.Files) > 0 {
		fileNames := make([]string, 0, len(opts.Files))
		for _, f := range opts.Files {
			name := strings.TrimSpace(f.Name)
			if name == "" {
				name = "attachment"
			}
			fileNames = append(fileNames, name)
		}
		metaMap["file_count"] = len(opts.Files)
		metaMap["file_names"] = fileNames
	}
	metaJSON := "{}"
	if len(metaMap) > 0 {
		if b, mErr := json.Marshal(metaMap); mErr == nil {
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
	if len(messages) > 0 && messages[len(messages)-1].Role == llm.RoleUser {
		if len(opts.Images) > 0 {
			messages[len(messages)-1].Images = opts.Images
		}
		if fileSuffix := formatAttachedFiles(opts.Files); fileSuffix != "" {
			messages[len(messages)-1].Content += fileSuffix
		}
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

		var fullContent strings.Builder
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
				fullContent.WriteString(se.Delta)
				if !gotFirstDelta {
					gotFirstDelta = true
					ttftMs = time.Since(turnStart).Milliseconds()
				}
				emit("delta", map[string]any{"delta": se.Delta})
			}
		})
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				e.savePartialAssistantMessage(sessionID, fullContent.String())
				return nil
			}
			emit("error", map[string]any{"error": err.Error()})
			return fmt.Errorf("stream chat: %w", err)
		}
		if ctx.Err() != nil {
			partial := fullContent.String()
			if partial == "" {
				partial = resp.Content
			}
			e.savePartialAssistantMessage(sessionID, partial)
			return nil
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

func (e *Engine) resolveTurnAgent(ctx context.Context, defaultAgentID, userContent string) (*db.Agent, error) {
	if strings.HasPrefix(userContent, "@") {
		if spaceIdx := strings.IndexByte(userContent, ' '); spaceIdx > 1 {
			target := userContent[1:spaceIdx]
			if agents, err := e.store.ListAgents(ctx); err == nil {
				for i := range agents {
					if agents[i].Name == target {
						ag := agents[i]
						return &ag, nil
					}
				}
				for i := range agents {
					if strings.EqualFold(agents[i].Name, target) {
						ag := agents[i]
						return &ag, nil
					}
				}
			}
		}
	}
	return e.store.GetAgent(ctx, defaultAgentID)
}

func formatAttachedFiles(files []AttachedFile) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	for _, f := range files {
		name := strings.ReplaceAll(strings.TrimSpace(f.Name), `"`, `'`)
		if name == "" {
			name = "attachment"
		}
		content := f.Content
		if len(content) > maxAttachedFileLen {
			content = content[:maxAttachedFileLen]
		}
		redacted, _ := memory.RedactSecrets(content)
		b.WriteString("\n<attached-file name=\"")
		b.WriteString(name)
		b.WriteString("\">\n")
		b.WriteString(redacted)
		if !strings.HasSuffix(redacted, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("</attached-file>")
	}
	return b.String()
}

func (e *Engine) savePartialAssistantMessage(sessionID, partial string) {
	if partial == "" {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = e.store.AddMessage(saveCtx, &db.ChatMessage{
		SessionID:     sessionID,
		Role:          string(llm.RoleAssistant),
		Content:       partial,
		ToolCallsJSON: "[]",
	})
}
