package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/auth"
	"github.com/ericcao/kestrel/internal/config"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/mcp"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/sandbox"
	"github.com/ericcao/kestrel/internal/scheduler"
	"github.com/ericcao/kestrel/internal/tools"
)

type mockLLMProvider struct {
	name string
}

func (m *mockLLMProvider) Name() string  { return m.name }
func (m *mockLLMProvider) IsLocal() bool { return true }
func (m *mockLLMProvider) ListModels(ctx context.Context) ([]string, error) {
	return []string{"mock-model-1"}, nil
}
func (m *mockLLMProvider) StreamChat(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
	if onEvent != nil {
		onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "Hello "})
		onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "from Kestrel!"})
	}
	return &llm.ChatResponse{
		Content: "Hello from Kestrel!",
	}, nil
}

type mockSandbox struct{}

func (m *mockSandbox) Available(ctx context.Context) bool { return false }
func (m *mockSandbox) Exec(ctx context.Context, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	return nil, sandbox.ErrDockerUnavailable
}

func newTestServer(t *testing.T, noAuth bool) (*Server, *db.Store, *llm.Router) {
	t.Helper()
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Host:              "127.0.0.1",
		Port:              41522,
		DataDir:           tmpDir,
		NoAuth:            noAuth,
		OllamaURL:         "http://127.0.0.1:11434",
		EmbedModel:        "qwen3-embedding:0.6b",
		SandboxImage:      "alpine:3.20",
		SandboxTimeoutSec: 30,
	}
	masterKey, err := cfg.EnsureDataDir()
	if err != nil {
		t.Fatalf("EnsureDataDir: %v", err)
	}
	store, err := db.Open(filepath.Join(tmpDir, "kestrel.db"), masterKey)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	authSvc := auth.New(store)
	router := llm.NewRouter("", "", "", cfg.OllamaURL)
	router.Register(&mockLLMProvider{name: "mock"})

	memEng, err := memory.NewEngine(store, nil)
	if err != nil {
		t.Fatalf("memory.NewEngine: %v", err)
	}
	sb := &mockSandbox{}
	toolReg := tools.NewRegistry(store, sb, agent.NewMemoryAdapter(memEng))
	agentEng := agent.NewEngine(store, router, memEng, toolReg)
	workers := agent.NewWorkerPool(agentEng, 1)
	sched := scheduler.New(store)
	mcpBridge := mcp.NewBridge(store, memEng)

	srv := NewServer(cfg, store, authSvc, router, memEng, sb, toolReg, agentEng, workers, sched, mcpBridge)
	return srv, store, router
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestAuthSetupLoginAndSettings(t *testing.T) {
	srv, store, _ := newTestServer(t, false)

	// 1. Health & setup status before init
	rr := doReq(t, srv, http.MethodGet, "/api/health", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/health = %d: %s", rr.Code, rr.Body.String())
	}
	var health map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &health)
	if health["status"] != "ok" || health["db_ok"] != true {
		t.Fatalf("unexpected health: %+v", health)
	}

	rr = doReq(t, srv, http.MethodGet, "/api/setup/status", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/setup/status = %d", rr.Code)
	}
	var st map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &st)
	if st["setupComplete"] != false || st["authenticated"] != false {
		t.Fatalf("expected setupComplete=false, got %+v", st)
	}

	// 2. Protected route rejected without auth
	rr = doReq(t, srv, http.MethodGet, "/api/agents", nil, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/agents without token, got %d", rr.Code)
	}

	// 3. Setup init sets cookie + returns token
	rr = doReq(t, srv, http.MethodPost, "/api/setup/init", map[string]string{"password": "secret-password"}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/setup/init = %d: %s", rr.Code, rr.Body.String())
	}
	var initResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &initResp)
	if initResp.Token == "" {
		t.Fatal("expected non-empty token from setup/init")
	}
	cookies := rr.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != auth.SessionCookieName {
		t.Fatalf("expected session cookie %s, got %+v", auth.SessionCookieName, cookies)
	}

	// 4. Login works and returns token
	rr = doReq(t, srv, http.MethodPost, "/api/auth/login", map[string]string{"password": "secret-password"}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/login = %d: %s", rr.Code, rr.Body.String())
	}

	// 5. Authenticated settings update & live key sync
	authHeaders := map[string]string{"Authorization": "Bearer " + initResp.Token}
	rr = doReq(t, srv, http.MethodPut, "/api/settings", map[string]any{
		"openai_api_key": "sk-test-1234",
		"ollama_url":     "http://127.0.0.1:11434",
	}, authHeaders)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d: %s", rr.Code, rr.Body.String())
	}
	var settings map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &settings)
	if settings["openai_api_key"] != maskedSecret {
		t.Fatalf("expected masked openai_api_key, got %v", settings["openai_api_key"])
	}
	stored, err := store.GetSetting(context.Background(), "openai_api_key")
	if err != nil || stored.Value != "sk-test-1234" {
		t.Fatalf("expected decrypted setting in store, got %v, err=%v", stored, err)
	}

	// 6. Logout clears cookie
	rr = doReq(t, srv, http.MethodPost, "/api/auth/logout", nil, authHeaders)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/logout = %d", rr.Code)
	}

	// 7. SPA fallback on /
	rr = doReq(t, srv, http.MethodGet, "/", nil, nil)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<html") {
		t.Fatalf("expected SPA index.html on /, got %d", rr.Code)
	}
}

func TestCRUDAndMCPCall(t *testing.T) {
	srv, store, _ := newTestServer(t, true)
	projDir := t.TempDir()

	// Create agent
	rr := doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name":     "Coder",
		"provider": "mock",
		"model":    "mock-model-1",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/agents = %d: %s", rr.Code, rr.Body.String())
	}
	var ag db.Agent
	_ = json.Unmarshal(rr.Body.Bytes(), &ag)

	// Upsert & delete skill by ID
	rr = doReq(t, srv, http.MethodPost, "/api/agents/"+ag.ID+"/skills", map[string]any{
		"name":        "go-style",
		"description": "Go conventions",
		"body":        "Usegofmt",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/agents/{id}/skills = %d: %s", rr.Code, rr.Body.String())
	}
	var sk db.AgentSkill
	_ = json.Unmarshal(rr.Body.Bytes(), &sk)
	rr = doReq(t, srv, http.MethodDelete, "/api/agents/"+ag.ID+"/skills/"+sk.ID, nil, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("DELETE skill = %d: %s", rr.Code, rr.Body.String())
	}

	// Create project + sync files
	rr = doReq(t, srv, http.MethodPost, "/api/projects", map[string]any{
		"name":      "Kestrel App",
		"root_path": projDir,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/projects = %d: %s", rr.Code, rr.Body.String())
	}
	var proj db.Project
	_ = json.Unmarshal(rr.Body.Bytes(), &proj)

	// Create memory & search
	rr = doReq(t, srv, http.MethodPost, "/api/memories", map[string]any{
		"drawer_kind": "project",
		"drawer_key":  proj.ID,
		"topic_key":   "arch",
		"content":     "Kestrel uses SQLite WAL mode.",
		"importance":  8,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/memories = %d: %s", rr.Code, rr.Body.String())
	}

	rr = doReq(t, srv, http.MethodPost, "/api/memories/search", map[string]any{
		"query":       "SQLite WAL",
		"drawer_kind": "project",
		"drawer_key":  proj.ID,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/memories/search = %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "SQLite WAL mode") {
		t.Fatalf("expected search result to contain memory, got %s", rr.Body.String())
	}

	// Sync project files
	rr = doReq(t, srv, http.MethodPost, "/api/projects/"+proj.ID+"/sync-files", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/projects/{id}/sync-files = %d: %s", rr.Code, rr.Body.String())
	}
	if _, err := os.Stat(filepath.Join(projDir, "AGENTS.md")); err != nil {
		t.Fatalf("expected AGENTS.md to exist: %v", err)
	}

	// Mint MCP capability & call /api/mcp/call
	rr = doReq(t, srv, http.MethodPost, "/api/projects/"+proj.ID+"/capabilities", map[string]any{
		"client_name": "claude-code",
		"scopes":      []string{"memory:read", "memory:write"},
		"ttl_hours":   1,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST capabilities = %d: %s", rr.Code, rr.Body.String())
	}
	var capResp struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &capResp)
	if capResp.Token == "" {
		t.Fatal("expected capability token")
	}

	rr = doReq(t, srv, http.MethodPost, "/api/mcp/call", map[string]any{
		"tool": "project_brief",
		"args": map[string]any{"project_id": proj.ID},
	}, map[string]string{"X-Kestrel-Capability": capResp.Token})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/call = %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "Kestrel App") {
		t.Fatalf("expected project_brief response to mention Kestrel App, got %s", rr.Body.String())
	}

	// Create task + run + approval
	rr = doReq(t, srv, http.MethodPost, "/api/tasks", map[string]any{
		"title":      "Check build",
		"project_id": proj.ID,
		"agent_id":   ag.ID,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/tasks = %d: %s", rr.Code, rr.Body.String())
	}
	var task db.Task
	_ = json.Unmarshal(rr.Body.Bytes(), &task)

	rr = doReq(t, srv, http.MethodPost, "/api/tasks/"+task.ID+"/run", nil, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/tasks/{id}/run = %d: %s", rr.Code, rr.Body.String())
	}
	var run db.TaskRun
	_ = json.Unmarshal(rr.Body.Bytes(), &run)

	rr = doReq(t, srv, http.MethodGet, "/api/runs/"+run.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/runs/{id} = %d: %s", rr.Code, rr.Body.String())
	}

	// Create pending approval and deny it
	appr := db.ToolApproval{
		AgentID:    ag.ID,
		ToolName:   "run_command",
		ParamsJSON: `{"command":"echo hi"}`,
		Status:     "pending",
		ExpiresAt:  time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	}
	if err := store.CreateApproval(context.Background(), &appr); err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}
	rr = doReq(t, srv, http.MethodPost, "/api/approvals/"+appr.ID+"/deny", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/approvals/{id}/deny = %d: %s", rr.Code, rr.Body.String())
	}
}

func TestChatSSEStreaming(t *testing.T) {
	srv, _, _ := newTestServer(t, true)

	// Create mock agent
	rr := doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name":     "StreamAgent",
		"provider": "mock",
		"model":    "mock-model-1",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/agents = %d: %s", rr.Code, rr.Body.String())
	}
	var ag db.Agent
	_ = json.Unmarshal(rr.Body.Bytes(), &ag)

	// Create session
	rr = doReq(t, srv, http.MethodPost, "/api/sessions", map[string]any{
		"title":    "SSE Test",
		"agent_id": ag.ID,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/sessions = %d: %s", rr.Code, rr.Body.String())
	}
	var sess db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &sess)

	// Stream chat via real httptest.Server
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/sessions/"+sess.ID+"/chat", "application/json", strings.NewReader(`{"content":"Hi"}`))
	if err != nil {
		t.Fatalf("POST /chat: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	var events []string
	var deltas strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	var curEvent string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			curEvent = strings.TrimPrefix(line, "event: ")
			events = append(events, curEvent)
		} else if strings.HasPrefix(line, "data: ") && curEvent == "delta" {
			var d struct {
				Delta string `json:"delta"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d); err == nil {
				deltas.WriteString(d.Delta)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scanner: %v", err)
	}

	if deltas.String() != "Hello from Kestrel!" {
		t.Fatalf("expected streamed deltas 'Hello from Kestrel!', got %q (events=%v)", deltas.String(), events)
	}
	if len(events) == 0 || events[len(events)-1] != "done" {
		t.Fatalf("expected final event 'done', got %v", events)
	}
}

type capturingMockLLMProvider struct {
	name      string
	lastReq   llm.ChatRequest
	onStream  func(ctx context.Context, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error)
}

func (m *capturingMockLLMProvider) Name() string  { return m.name }
func (m *capturingMockLLMProvider) IsLocal() bool { return true }
func (m *capturingMockLLMProvider) ListModels(ctx context.Context) ([]string, error) {
	return []string{"cap-model-1"}, nil
}
func (m *capturingMockLLMProvider) StreamChat(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
	m.lastReq = req
	if m.onStream != nil {
		return m.onStream(ctx, onEvent)
	}
	if onEvent != nil {
		onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "Captured reply"})
	}
	return &llm.ChatResponse{Content: "Captured reply"}, nil
}

func TestChatUXPinArchiveDeleteTruncateAndOptions(t *testing.T) {
	srv, store, router := newTestServer(t, true)
	capProv := &capturingMockLLMProvider{name: "capture"}
	router.Register(capProv)

	// Create default agent and specialist agent
	rr := doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name":     "PrimaryBot",
		"provider": "capture",
		"model":    "base-model",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST primary agent = %d: %s", rr.Code, rr.Body.String())
	}
	var primaryAg db.Agent
	_ = json.Unmarshal(rr.Body.Bytes(), &primaryAg)

	rr = doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name":     "Reviewer",
		"provider": "capture",
		"model":    "reviewer-model",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST reviewer agent = %d: %s", rr.Code, rr.Body.String())
	}
	var reviewerAg db.Agent
	_ = json.Unmarshal(rr.Body.Bytes(), &reviewerAg)

	// 1. Pin & Archive ordering
	rr = doReq(t, srv, http.MethodPost, "/api/sessions", map[string]any{
		"title":    "Older Session",
		"agent_id": primaryAg.ID,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST session1 = %d: %s", rr.Code, rr.Body.String())
	}
	var s1 db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &s1)

	rr = doReq(t, srv, http.MethodPost, "/api/sessions", map[string]any{
		"title":    "Newer Session",
		"agent_id": primaryAg.ID,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST session2 = %d: %s", rr.Code, rr.Body.String())
	}
	var s2 db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &s2)

	// Pin s1, archive s2
	rr = doReq(t, srv, http.MethodPut, "/api/sessions/"+s1.ID, map[string]any{
		"pinned": true,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT pin s1 = %d: %s", rr.Code, rr.Body.String())
	}
	var s1Updated db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &s1Updated)
	if !s1Updated.Pinned || s1Updated.Archived {
		t.Fatalf("expected s1 pinned=true archived=false, got %+v", s1Updated)
	}

	rr = doReq(t, srv, http.MethodPut, "/api/sessions/"+s2.ID, map[string]any{
		"archived": true,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT archive s2 = %d: %s", rr.Code, rr.Body.String())
	}
	var s2Updated db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &s2Updated)
	if !s2Updated.Archived || s2Updated.Pinned {
		t.Fatalf("expected s2 archived=true pinned=false, got %+v", s2Updated)
	}

	rr = doReq(t, srv, http.MethodGet, "/api/sessions", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/sessions = %d: %s", rr.Code, rr.Body.String())
	}
	var listed []db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &listed)
	if len(listed) < 2 || listed[0].ID != s1.ID {
		t.Fatalf("expected pinned session %s first, got %+v", s1.ID, listed)
	}

	// 2. Message delete & truncate_after=1
	ctx := context.Background()
	m1 := db.ChatMessage{SessionID: s1.ID, Role: "user", Content: "msg1"}
	m2 := db.ChatMessage{SessionID: s1.ID, Role: "assistant", Content: "msg2"}
	m3 := db.ChatMessage{SessionID: s1.ID, Role: "user", Content: "msg3"}
	m4 := db.ChatMessage{SessionID: s1.ID, Role: "assistant", Content: "msg4"}
	for _, msg := range []*db.ChatMessage{&m1, &m2, &m3, &m4} {
		if err := store.AddMessage(ctx, msg); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}

	// Single delete m2
	rr = doReq(t, srv, http.MethodDelete, "/api/sessions/"+s1.ID+"/messages/"+m2.ID, nil, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("DELETE single msg = %d: %s", rr.Code, rr.Body.String())
	}
	msgs, _ := store.ListMessages(ctx, s1.ID)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages after single delete, got %d", len(msgs))
	}

	// Truncate from m3 (deletes m3 and m4, leaving m1)
	rr = doReq(t, srv, http.MethodDelete, "/api/sessions/"+s1.ID+"/messages/"+m3.ID+"?truncate_after=1", nil, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("DELETE truncate msg = %d: %s", rr.Code, rr.Body.String())
	}
	msgs, _ = store.ListMessages(ctx, s1.ID)
	if len(msgs) != 1 || msgs[0].ID != m1.ID {
		t.Fatalf("expected only m1 remaining after truncate, got %+v", msgs)
	}

	// 3. @AgentName routing + model_override + files (with secret redaction & 64KiB cap)
	oversize := strings.Repeat("a", 70*1024)
	secretKey := "sk-ant-api03-1234567890abcdef1234567890abcdef"
	ts := httptest.NewServer(srv)
	defer ts.Close()

	chatBody, _ := json.Marshal(map[string]any{
		"content":        "@Reviewer please inspect",
		"model_override": "override-model-99",
		"files": []map[string]string{
			{"name": "notes.txt", "content": "api_key=" + secretKey + "\n" + oversize},
		},
	})
	resp, err := http.Post(ts.URL+"/api/sessions/"+s1.ID+"/chat", "application/json", bytes.NewReader(chatBody))
	if err != nil {
		t.Fatalf("POST /chat: %v", err)
	}
	defer resp.Body.Close()

	var metaData map[string]any
	scanner := bufio.NewScanner(resp.Body)
	var curEv string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			curEv = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") && curEv == "meta" {
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &metaData)
		}
	}
	if metaData["agent_id"] != reviewerAg.ID {
		t.Fatalf("expected @Reviewer routing to agent %s, got %v", reviewerAg.ID, metaData["agent_id"])
	}
	if metaData["model"] != "override-model-99" {
		t.Fatalf("expected model_override 'override-model-99' in meta, got %v", metaData["model"])
	}
	if capProv.lastReq.Model != "override-model-99" {
		t.Fatalf("expected LLM request model 'override-model-99', got %q", capProv.lastReq.Model)
	}
	lastUserMsg := capProv.lastReq.Messages[len(capProv.lastReq.Messages)-1].Content
	if !strings.Contains(lastUserMsg, `<attached-file name="notes.txt">`) {
		t.Fatalf("expected attached-file tag in LLM message, got %q", lastUserMsg)
	}
	if strings.Contains(lastUserMsg, secretKey) {
		t.Fatalf("expected secret key to be redacted in attached file")
	}
	if len(lastUserMsg) > 66*1024 {
		t.Fatalf("expected attached file to be capped at 64 KiB, got len=%d", len(lastUserMsg))
	}

	// 4. Save partial streamed text on Stop (context canceled)
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	capProv.onStream = func(sCtx context.Context, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
		if onEvent != nil {
			onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "Partial answer "})
		}
		cancelTurn()
		return nil, context.Canceled
	}
	eng := srv.agent
	if err := eng.RunChatTurnWithOptions(turnCtx, s2.ID, "stop me", agent.ChatTurnOptions{}, nil); err != nil {
		t.Fatalf("RunChatTurnWithOptions on cancel: %v", err)
	}
	s2Msgs, _ := store.ListMessages(ctx, s2.ID)
	if len(s2Msgs) != 2 || s2Msgs[1].Role != "assistant" || s2Msgs[1].Content != "Partial answer " {
		t.Fatalf("expected partial assistant message saved on stop, got %+v", s2Msgs)
	}
}

func TestMeetingParticipantsAndRoundSSE(t *testing.T) {
	srv, _, _ := newTestServer(t, true)

	// Create two agents
	var a1, a2 db.Agent
	rr := doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name": "Alpha", "provider": "mock", "model": "mock-model-1",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST agent1 = %d", rr.Code)
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &a1)

	rr = doReq(t, srv, http.MethodPost, "/api/agents", map[string]any{
		"name": "Beta", "provider": "mock", "model": "mock-model-1",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST agent2 = %d", rr.Code)
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &a2)

	// Create meeting with a1 only
	rr = doReq(t, srv, http.MethodPost, "/api/meetings", map[string]any{
		"title":           "Design Sync",
		"topic":           "Architecture",
		"participant_ids": []string{a1.ID},
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/meetings = %d: %s", rr.Code, rr.Body.String())
	}
	var m agent.Meeting
	_ = json.Unmarshal(rr.Body.Bytes(), &m)

	// Update participants to [a1, a2]
	rr = doReq(t, srv, http.MethodPut, "/api/meetings/"+m.ID+"/participants", map[string]any{
		"participant_ids": []string{a1.ID, a2.ID},
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT participants = %d: %s", rr.Code, rr.Body.String())
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	if len(m.ParticipantIDs) != 2 || m.ParticipantIDs[1] != a2.ID {
		t.Fatalf("expected 2 participants [a1, a2], got %v", m.ParticipantIDs)
	}

	// Run autonomous round (empty prompt) with SSE
	ts := httptest.NewServer(srv)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/meetings/"+m.ID+"/round", strings.NewReader(`{"prompt":""}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST meeting round SSE: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	var events []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			events = append(events, strings.TrimPrefix(line, "event: "))
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scanner: %v", err)
	}

	// Expect agent_start, delta(s), agent_done for both agents, then done
	hasStart, hasDelta, hasAgentDone, hasDone := 0, 0, 0, 0
	for _, ev := range events {
		switch ev {
		case "agent_start":
			hasStart++
		case "delta":
			hasDelta++
		case "agent_done":
			hasAgentDone++
		case "done":
			hasDone++
		}
	}
	if hasStart != 2 || hasDelta < 2 || hasAgentDone != 2 || hasDone != 1 {
		t.Fatalf("unexpected meeting SSE events (start=%d delta=%d agent_done=%d done=%d): %v", hasStart, hasDelta, hasAgentDone, hasDone, events)
	}
}
