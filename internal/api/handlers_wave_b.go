package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/audit"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/mcpclient"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/tools"
	"github.com/ericcao/kestrel/internal/workflows"
	"github.com/google/uuid"
)

type serverPromptRunner struct {
	store  *db.Store
	router *llm.Router
}

func newServerPromptRunner(store *db.Store, router *llm.Router) workflows.PromptRunner {
	return &serverPromptRunner{store: store, router: router}
}

func (r *serverPromptRunner) RunPrompt(ctx context.Context, agentID, prompt string) (string, error) {
	if r.router == nil {
		return "", errors.New("llm router is not configured")
	}

	var ag *db.Agent
	if r.store != nil {
		if strings.TrimSpace(agentID) != "" {
			got, err := r.store.GetAgent(ctx, agentID)
			if err != nil {
				return "", fmt.Errorf("get agent %q: %w", agentID, err)
			}
			ag = got
		} else {
			agents, err := r.store.ListAgents(ctx)
			if err == nil && len(agents) > 0 {
				ag = &agents[0]
			}
		}
	}

	var resolvedAgentID, providerName, model, sysPrompt string
	var temp float64
	var maxTokens int
	if ag != nil {
		resolvedAgentID = ag.ID
		providerName = ag.Provider
		model = ag.Model
		sysPrompt = ag.SystemPrompt
		temp = ag.Temperature
		maxTokens = ag.MaxTokens
	}

	prov, err := r.router.Get(providerName)
	if err != nil {
		return "", fmt.Errorf("get provider %q: %w", providerName, err)
	}

	start := time.Now()
	resp, err := prov.StreamChat(ctx, llm.ChatRequest{
		Model:        model,
		SystemPrompt: sysPrompt,
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: prompt},
		},
		Temperature: temp,
		MaxTokens:   maxTokens,
	}, nil)
	durMs := time.Since(start).Milliseconds()
	if err != nil {
		return "", err
	}
	if r.store != nil && r.store.DB() != nil {
		_ = agent.NewEngine(r.store, r.router, nil, nil).RecordUsage(
			ctx, "", "", resolvedAgentID, providerName, model,
			resp.Usage.PromptTokens, resp.Usage.CompletionTokens, durMs,
		)
	}
	return resp.Content, nil
}

func (s *Server) logAudit(ctx context.Context, category, action, targetID string, details map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Log(ctx, category, action, "owner", targetID, details)
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) withAudit(category, action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cw := &statusCaptureWriter{ResponseWriter: w, status: http.StatusOK}
		next(cw, r)
		if cw.status >= 200 && cw.status < 300 {
			s.logAudit(r.Context(), category, action, r.PathValue("id"), map[string]any{
				"method": r.Method,
				"path":   r.URL.Path,
			})
		}
	}
}

func parsePositiveInt(raw string, def, max int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if max > 0 && n > max {
		return max
	}
	return n
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(r.Body).Decode(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// --- Audit ---

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	if s.audit == nil {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []audit.Entry{}})
		return
	}
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 100, 500)

	entries, err := s.audit.List(r.Context(), category, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []audit.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// --- External MCP Servers ---

type mcpServerRecord struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env,omitempty"`
	Enabled   bool              `json:"enabled"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.DB().QueryContext(r.Context(), `
		SELECT id, name, command, args_json, env_json, enabled, created_at, updated_at
		FROM mcp_servers
		ORDER BY created_at ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	servers := make([]mcpServerRecord, 0)
	for rows.Next() {
		var rec mcpServerRecord
		var argsJSON, envJSON string
		var enabledInt int
		if err := rows.Scan(&rec.ID, &rec.Name, &rec.Command, &argsJSON, &envJSON, &enabledInt, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		rec.Enabled = enabledInt != 0
		_ = json.Unmarshal([]byte(argsJSON), &rec.Args)
		if rec.Args == nil {
			rec.Args = []string{}
		}
		_ = json.Unmarshal([]byte(envJSON), &rec.Env)
		servers = append(servers, rec)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers})
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string            `json:"name"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
		Enabled *bool             `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	name := strings.TrimSpace(req.Name)
	command := strings.TrimSpace(req.Command)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if command == "" {
		writeError(w, http.StatusBadRequest, "command is required")
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}

	args := req.Args
	if args == nil {
		args = []string{}
	}
	env := req.Env
	if env == nil {
		env = map[string]string{}
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid args")
		return
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid env")
		return
	}

	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	ctx := r.Context()

	if _, err := s.store.DB().ExecContext(ctx, `
		INSERT INTO mcp_servers (id, name, command, args_json, env_json, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, id, name, command, string(argsJSON), string(envJSON), enabledInt, now, now); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "mcp server name already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var discovered []mcpclient.ToolInfo
	if enabled && s.mcpClient != nil {
		toolsList, err := s.mcpClient.Connect(ctx, mcpclient.ServerConfig{
			Name:    name,
			Command: command,
			Args:    args,
			Env:     env,
		})
		if err != nil {
			_, _ = s.store.DB().ExecContext(ctx, `DELETE FROM mcp_servers WHERE id = ?`, id)
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		discovered = toolsList
	}
	if discovered == nil {
		discovered = []mcpclient.ToolInfo{}
	}

	s.logAudit(ctx, "mcp", "server_add", id, map[string]any{
		"name":    name,
		"command": command,
		"enabled": enabled,
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         id,
		"name":       name,
		"command":    command,
		"args":       args,
		"env":        env,
		"enabled":    enabled,
		"tools":      discovered,
		"created_at": now,
		"updated_at": now,
	})
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()

	var name string
	err := s.store.DB().QueryRowContext(ctx, `SELECT name FROM mcp_servers WHERE id = ?`, id).Scan(&name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if _, err := s.store.DB().ExecContext(ctx, `DELETE FROM mcp_servers WHERE id = ?`, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if s.mcpClient != nil {
		_ = s.mcpClient.Disconnect(name)
	}
	s.logAudit(ctx, "mcp", "server_delete", id, map[string]any{"name": name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListMCPTools(w http.ResponseWriter, r *http.Request) {
	var list []mcpclient.ToolInfo
	if s.mcpClient != nil {
		list = s.mcpClient.Tools()
	}
	if list == nil {
		list = []mcpclient.ToolInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": list})
}

// --- Skill Scanner ---

func (s *Server) handleScanSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := tools.ScanExternalSkills("")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if skills == nil {
		skills = []tools.ScannedSkill{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": skills})
}

// --- Chat Extras & Usage ---

func (s *Server) handleSessionBtw(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Question string `json:"question"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Question) == "" {
		writeError(w, http.StatusBadRequest, "question is required")
		return
	}

	answer, err := s.agent.SideQuestion(r.Context(), id, req.Question)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"answer": answer})
}

func (s *Server) handleSessionFork(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		UpToMessageID string `json:"up_to_message_id"`
		Title         string `json:"title"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	forked, err := s.agent.ForkSession(r.Context(), id, req.UpToMessageID, req.Title)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		if strings.Contains(err.Error(), "not found in session") {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, forked)
}

func (s *Server) handleSessionExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	md, err := s.agent.ExportSessionMarkdown(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"markdown": md})
}

func (s *Server) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 20, 200)

	hits, err := s.agent.SearchMessages(r.Context(), q, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if hits == nil {
		hits = []agent.MessageSearchHit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	summary, err := s.agent.UsageSummary(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// --- Workflows ---

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.DB().QueryContext(r.Context(), `
		SELECT id, name, description, nodes_json, edges_json, enabled
		FROM workflows
		ORDER BY created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	list := make([]workflows.Workflow, 0)
	for rows.Next() {
		var wf workflows.Workflow
		var nodesJSON, edgesJSON string
		var enabledInt int
		if err := rows.Scan(&wf.ID, &wf.Name, &wf.Description, &nodesJSON, &edgesJSON, &enabledInt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		wf.Enabled = enabledInt != 0
		_ = json.Unmarshal([]byte(nodesJSON), &wf.Nodes)
		_ = json.Unmarshal([]byte(edgesJSON), &wf.Edges)
		if wf.Nodes == nil {
			wf.Nodes = []workflows.Node{}
		}
		if wf.Edges == nil {
			wf.Edges = []workflows.Edge{}
		}
		list = append(list, wf)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": list})
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string           `json:"id"`
		Name        string           `json:"name"`
		Description string           `json:"description"`
		Nodes       []workflows.Node `json:"nodes"`
		Edges       []workflows.Edge `json:"edges"`
		Enabled     *bool            `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = uuid.NewString()
	}
	nodes := req.Nodes
	if nodes == nil {
		nodes = []workflows.Node{}
	}
	edges := req.Edges
	if edges == nil {
		edges = []workflows.Edge{}
	}

	wf := workflows.Workflow{
		ID:          id,
		Name:        strings.TrimSpace(req.Name),
		Description: req.Description,
		Nodes:       nodes,
		Edges:       edges,
		Enabled:     enabled,
	}
	if err := s.workflows.Register(r.Context(), wf); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "workflow name already exists")
			return
		}
		if strings.Contains(err.Error(), "invalid workflow DAG") {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wf)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.workflows.Delete(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) || strings.Contains(strings.ToLower(err.Error()), "not found") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Input map[string]any `json:"input"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	run, err := s.workflows.Run(r.Context(), id, req.Input)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no rows") || strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logAudit(r.Context(), "workflow", "run", id, map[string]any{
		"run_id": run.ID,
		"status": run.Status,
	})
	writeJSON(w, http.StatusOK, run)
}

// --- Memory Depth ---

func (s *Server) handleListMemoryTrash(w http.ResponseWriter, r *http.Request) {
	mems, err := s.mem.ListTrash(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if mems == nil {
		mems = []db.Memory{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": mems})
}

func (s *Server) handleRestoreMemory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mem.RestoreFromTrash(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "memory", "restore", id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteMemoryTwoSeg(w http.ResponseWriter, r *http.Request) {
	a := r.PathValue("a")
	b := r.PathValue("b")
	if a == "people" {
		r.SetPathValue("key", b)
		s.handleForgetPerson(w, r)
		return
	}
	if b == "purge" {
		r.SetPathValue("id", a)
		s.handlePurgeMemory(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handlePurgeMemory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mem.PurgeMemory(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "memory", "purge", id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMemoryGraph(w http.ResponseWriter, r *http.Request) {
	graph, err := s.mem.GetMemoryGraph(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) handleListMemoryQuestions(w http.ResponseWriter, r *http.Request) {
	qs, err := s.mem.ListOpenQuestions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if qs == nil {
		qs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"questions": qs})
}

func (s *Server) handleCreateMemoryQuestion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID string `json:"project_id"`
		Question  string `json:"question"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Question) == "" {
		writeError(w, http.StatusBadRequest, "question is required")
		return
	}

	qID, err := s.mem.RecordOpenQuestion(r.Context(), req.ProjectID, req.Question)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         qID,
		"project_id": strings.TrimSpace(req.ProjectID),
		"question":   strings.TrimSpace(req.Question),
		"status":     "open",
	})
}

func (s *Server) handleAnswerMemoryQuestion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Answer string `json:"answer"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Answer) == "" {
		writeError(w, http.StatusBadRequest, "answer is required")
		return
	}

	mem, err := s.mem.AnswerOpenQuestion(r.Context(), id, req.Answer)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleExportPerson(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	exp, err := s.mem.ExportPerson(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, exp)
}

func (s *Server) handleForgetPerson(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	purged, err := s.mem.ForgetPerson(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "purged": purged})
}

func (s *Server) handleImportHistory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DrawerKind string `json:"drawer_kind"`
		DrawerKey  string `json:"drawer_key"`
		Format     string `json:"format"`
		Data       string `json:"data"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Format) == "" || strings.TrimSpace(req.Data) == "" {
		writeError(w, http.StatusBadRequest, "format and data are required")
		return
	}

	rep, err := memory.ImportCodingHistory(r.Context(), s.store, req.DrawerKind, req.DrawerKey, req.Format, []byte(req.Data))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
