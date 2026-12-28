package agent

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/google/uuid"
)

// ReplyTimings captures latency breakdown for a chat turn.
type ReplyTimings struct {
	MemoryMs int64 `json:"memory_ms"`
	TTFTMs   int64 `json:"ttft_ms"`
	TotalMs  int64 `json:"total_ms"`
}

// MessageSearchHit represents a matched chat message with its session metadata.
type MessageSearchHit struct {
	MessageID    string `json:"message_id"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	Role         string `json:"role"`
	Content      string `json:"content"`
	Snippet      string `json:"snippet"`
	CreatedAt    string `json:"created_at"`
}

// ExtractThinking splits <think>...</think> reasoning blocks from final answer text.
// Multiple <think> blocks are joined with double newlines; an unclosed <think> tag
// treats the remainder of content as thinking.
func ExtractThinking(content string) (thinking string, answer string) {
	const openTag = "<think>"
	const closeTag = "</think>"

	var thinkParts []string
	var answerParts []string

	rest := content
	for len(rest) > 0 {
		lower := strings.ToLower(rest)
		openIdx := strings.Index(lower, openTag)
		if openIdx < 0 {
			answerParts = append(answerParts, rest)
			break
		}

		if openIdx > 0 {
			answerParts = append(answerParts, rest[:openIdx])
		}

		afterOpen := rest[openIdx+len(openTag):]
		lowerAfter := strings.ToLower(afterOpen)
		closeIdx := strings.Index(lowerAfter, closeTag)
		if closeIdx < 0 {
			if t := strings.TrimSpace(afterOpen); t != "" {
				thinkParts = append(thinkParts, t)
			}
			break
		}

		if t := strings.TrimSpace(afterOpen[:closeIdx]); t != "" {
			thinkParts = append(thinkParts, t)
		}
		rest = afterOpen[closeIdx+len(closeTag):]
	}

	thinking = strings.TrimSpace(strings.Join(thinkParts, "\n\n"))
	answer = strings.TrimSpace(strings.Join(answerParts, ""))
	return thinking, answer
}

// SideQuestion answers an ephemeral /btw side question using the session's agent,
// project memory, and recent conversation history without persisting messages to chat_messages.
func (e *Engine) SideQuestion(ctx context.Context, sessionID, question string) (string, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return "", errors.New("question cannot be empty")
	}

	sess, err := e.store.GetSession(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("get session %q: %w", sessionID, err)
	}

	ag, err := e.store.GetAgent(ctx, sess.AgentID)
	if err != nil {
		return "", fmt.Errorf("get agent %q: %w", sess.AgentID, err)
	}

	prov, err := e.router.Get(ag.Provider)
	if err != nil {
		return "", fmt.Errorf("get provider %q: %w", ag.Provider, err)
	}

	var projectRoot string
	if sess.ProjectID != "" {
		proj, pErr := e.store.GetProject(ctx, sess.ProjectID)
		if pErr != nil && !errors.Is(pErr, db.ErrNotFound) {
			return "", fmt.Errorf("get project %q: %w", sess.ProjectID, pErr)
		}
		if proj != nil {
			projectRoot = proj.RootPath
		}
	}

	sysPrompt, _, err := BuildSystemPrompt(ctx, e.store, e.mem, ag, sess.ProjectID, "", prov.IsLocal(), question)
	if err != nil {
		return "", fmt.Errorf("build system prompt: %w", err)
	}
	sysPrompt += "\n\nNote: The user is asking an ephemeral side question (/btw). Answer concisely using available context without altering the main conversation."

	history, err := e.store.ListMessages(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("list messages: %w", err)
	}
	const maxHistory = 20
	if len(history) > maxHistory {
		history = history[len(history)-maxHistory:]
		for len(history) > 0 && history[0].Role == string(llm.RoleTool) {
			history = history[1:]
		}
	}

	messages := dbMessagesToLLM(history)
	messages = append(messages, llm.Message{
		Role:    llm.RoleUser,
		Content: question,
	})

	resp, err := prov.StreamChat(ctx, llm.ChatRequest{
		Model:        ag.Model,
		SystemPrompt: sysPrompt,
		Messages:     messages,
		Temperature:  ag.Temperature,
		MaxTokens:    ag.MaxTokens,
		ProjectRoot:  projectRoot,
	}, nil)
	if err != nil {
		return "", fmt.Errorf("stream chat: %w", err)
	}

	return resp.Content, nil
}

// ForkSession duplicates a chat session and its messages up to upToMessageID (inclusive)
// into a new branched session. If upToMessageID is empty, all messages are copied.
func (e *Engine) ForkSession(ctx context.Context, sessionID, upToMessageID, newTitle string) (*db.ChatSession, error) {
	orig, err := e.store.GetSession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session %q: %w", sessionID, err)
	}

	msgs, err := e.store.ListMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}

	if upToMessageID != "" {
		found := -1
		for i, m := range msgs {
			if m.ID == upToMessageID {
				found = i
				break
			}
		}
		if found < 0 {
			return nil, fmt.Errorf("message %q not found in session %q", upToMessageID, sessionID)
		}
		msgs = msgs[:found+1]
	}

	title := strings.TrimSpace(newTitle)
	if title == "" {
		if orig.Title != "" {
			title = orig.Title + " (Fork)"
		} else {
			title = "Forked Chat"
		}
	}

	forked := &db.ChatSession{
		Title:     title,
		AgentID:   orig.AgentID,
		ProjectID: orig.ProjectID,
	}
	if err := e.store.CreateSession(ctx, forked); err != nil {
		return nil, fmt.Errorf("create forked session: %w", err)
	}

	for _, m := range msgs {
		copyMsg := &db.ChatMessage{
			SessionID:     forked.ID,
			Role:          m.Role,
			Content:       m.Content,
			ToolCallsJSON: m.ToolCallsJSON,
			ToolCallID:    m.ToolCallID,
			MetadataJSON:  m.MetadataJSON,
			CreatedAt:     m.CreatedAt,
		}
		if err := e.store.AddMessage(ctx, copyMsg); err != nil {
			return nil, fmt.Errorf("copy message %q: %w", m.ID, err)
		}
	}

	return forked, nil
}

// ExportSessionMarkdown exports a chat session and its messages as formatted Markdown.
func (e *Engine) ExportSessionMarkdown(ctx context.Context, sessionID string) (string, error) {
	sess, err := e.store.GetSession(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("get session %q: %w", sessionID, err)
	}

	msgs, err := e.store.ListMessages(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("list messages: %w", err)
	}

	agentLabel := sess.AgentID
	if ag, err := e.store.GetAgent(ctx, sess.AgentID); err == nil && ag.Name != "" {
		agentLabel = fmt.Sprintf("%s (%s)", ag.Name, ag.ID)
	}

	var sb strings.Builder
	title := sess.Title
	if title == "" {
		title = "Chat Session"
	}
	sb.WriteString("# " + title + "\n\n")
	sb.WriteString("- **Session ID:** `" + sess.ID + "`\n")
	sb.WriteString("- **Agent:** " + agentLabel + "\n")
	if sess.ProjectID != "" {
		sb.WriteString("- **Project ID:** `" + sess.ProjectID + "`\n")
	}
	if sess.CreatedAt != "" {
		sb.WriteString("- **Created:** " + sess.CreatedAt + "\n")
	}
	sb.WriteString("\n---\n\n")

	for _, m := range msgs {
		roleTitle := formatRoleHeader(m.Role)
		if m.CreatedAt != "" {
			sb.WriteString(fmt.Sprintf("## %s (%s)\n\n", roleTitle, m.CreatedAt))
		} else {
			sb.WriteString(fmt.Sprintf("## %s\n\n", roleTitle))
		}
		if m.ToolCallID != "" {
			sb.WriteString(fmt.Sprintf("_Tool Call ID: `%s`_\n\n", m.ToolCallID))
		}
		if m.Content != "" {
			sb.WriteString(m.Content + "\n\n")
		}
		if m.ToolCallsJSON != "" && m.ToolCallsJSON != "[]" {
			sb.WriteString("```json\n" + m.ToolCallsJSON + "\n```\n\n")
		}
	}

	return sb.String(), nil
}

func formatRoleHeader(role string) string {
	if role == "" {
		return "Unknown"
	}
	return strings.ToUpper(role[:1]) + strings.ToLower(role[1:])
}

// SearchMessages searches chat_messages content case-insensitively and returns matching
// hits with session metadata.
func (e *Engine) SearchMessages(ctx context.Context, query string, limit int) ([]MessageSearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []MessageSearchHit{}, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}

	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q))
	pattern := "%" + escaped + "%"

	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT m.id, m.session_id, COALESCE(s.title, ''), m.role, m.content, m.created_at
		FROM chat_messages m
		JOIN chat_sessions s ON s.id = m.session_id
		WHERE LOWER(m.content) LIKE ? ESCAPE '\'
		ORDER BY m.created_at DESC, m.rowid DESC
		LIMIT ?
	`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}
	defer rows.Close()

	hits := make([]MessageSearchHit, 0)
	for rows.Next() {
		var h MessageSearchHit
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.SessionTitle, &h.Role, &h.Content, &h.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan search hit: %w", err)
		}
		h.Snippet = buildSearchSnippet(h.Content, q, 160)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search hits: %w", err)
	}
	return hits, nil
}

func buildSearchSnippet(content, query string, maxLen int) string {
	if len(content) <= maxLen {
		return content
	}
	idx := strings.Index(strings.ToLower(content), strings.ToLower(query))
	if idx < 0 {
		return content[:maxLen] + "..."
	}
	start := idx - maxLen/3
	if start < 0 {
		start = 0
	}
	end := start + maxLen
	if end > len(content) {
		end = len(content)
	}
	snippet := content[start:end]
	if start > 0 {
		snippet = "..." + snippet
	}
	if end < len(content) {
		snippet = snippet + "..."
	}
	return snippet
}

func (e *Engine) ensureUsageTable(ctx context.Context) error {
	_, err := e.store.DB().ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS usage_logs (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_usage_logs_created_at ON usage_logs(created_at);
	`)
	return err
}

// RecordUsage persists a token and latency usage entry into usage_logs.
func (e *Engine) RecordUsage(ctx context.Context, sessionID, runID, agentID, provider, model string, promptTok, compTok int, latencyMs int64) error {
	if err := e.ensureUsageTable(ctx); err != nil {
		return fmt.Errorf("ensure usage_logs: %w", err)
	}
	_, err := e.store.DB().ExecContext(ctx, `
		INSERT INTO usage_logs (id, session_id, run_id, agent_id, provider, model, prompt_tokens, completion_tokens, latency_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, uuid.NewString(), sessionID, runID, agentID, provider, model, promptTok, compTok, latencyMs, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("insert usage_log: %w", err)
	}
	return nil
}

// UsageSummary returns aggregate token, request, and latency statistics from usage_logs.
func (e *Engine) UsageSummary(ctx context.Context) (map[string]any, error) {
	if err := e.ensureUsageTable(ctx); err != nil {
		return nil, fmt.Errorf("ensure usage_logs: %w", err)
	}

	var totalReq, totalPrompt, totalComp int64
	var avgLatency sql.NullFloat64
	err := e.store.DB().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(completion_tokens), 0), AVG(latency_ms)
		FROM usage_logs
	`).Scan(&totalReq, &totalPrompt, &totalComp, &avgLatency)
	if err != nil {
		return nil, fmt.Errorf("query usage totals: %w", err)
	}

	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT provider, model, COUNT(*), COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(completion_tokens), 0), COALESCE(AVG(latency_ms), 0)
		FROM usage_logs
		GROUP BY provider, model
		ORDER BY COUNT(*) DESC, provider ASC, model ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query usage by model: %w", err)
	}
	defer rows.Close()

	byModel := make([]map[string]any, 0)
	for rows.Next() {
		var provider, model string
		var reqs, pTok, cTok int64
		var mLat float64
		if err := rows.Scan(&provider, &model, &reqs, &pTok, &cTok, &mLat); err != nil {
			return nil, fmt.Errorf("scan usage by model: %w", err)
		}
		byModel = append(byModel, map[string]any{
			"provider":          provider,
			"model":             model,
			"requests":          reqs,
			"prompt_tokens":     pTok,
			"completion_tokens": cTok,
			"total_tokens":      pTok + cTok,
			"avg_latency_ms":    mLat,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage by model: %w", err)
	}

	return map[string]any{
		"total_requests":          totalReq,
		"total_prompt_tokens":     totalPrompt,
		"total_completion_tokens": totalComp,
		"total_tokens":            totalPrompt + totalComp,
		"avg_latency_ms":          avgLatency.Float64,
		"by_model":                byModel,
	}, nil
}
