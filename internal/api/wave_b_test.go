package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/audit"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/tools"
	"github.com/ericcao/kestrel/internal/workflows"
)

func TestWaveB_CustomProvidersAndAuditLog(t *testing.T) {
	fakeOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "qwen3-coder"}}})
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeOpenAI.Close()

	srv, _, _ := newTestServer(t, true)

	// Create custom provider -> should succeed and emit an audit entry
	rr := doReq(t, srv, http.MethodPost, "/api/providers/custom", map[string]any{
		"name":     "vllm-local",
		"kind":     "openai-compatible",
		"base_url": fakeOpenAI.URL,
		"api_key":  "sk-waveb-secret",
		"is_local": true,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/providers/custom = %d: %s", rr.Code, rr.Body.String())
	}
	var created CustomProvider
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created provider: %v", err)
	}
	if created.APIKey != maskedSecret {
		t.Fatalf("APIKey = %q, want %q", created.APIKey, maskedSecret)
	}

	// Delete custom provider -> should succeed and emit an audit entry
	rr = doReq(t, srv, http.MethodDelete, "/api/providers/custom/"+created.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/providers/custom/%s = %d: %s", created.ID, rr.Code, rr.Body.String())
	}

	// Query audit log filtered by category=provider
	rr = doReq(t, srv, http.MethodGet, "/api/audit?category=provider&limit=10", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/audit = %d: %s", rr.Code, rr.Body.String())
	}
	var auditResp struct {
		Entries []audit.Entry `json:"entries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &auditResp); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	if len(auditResp.Entries) < 2 {
		t.Fatalf("expected >= 2 provider audit entries, got %d", len(auditResp.Entries))
	}
}

func TestWaveB_SkillsScanAndMCPServers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	skillDir := filepath.Join(home, ".claude", "skills", "waveb-helper")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill dir: %v", err)
	}
	skillMD := "---\nname: waveb-helper\ndescription: Helps with Wave B\n---\nRun tests cleanly.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	srv, _, _ := newTestServer(t, true)

	// Scan external skills
	rr := doReq(t, srv, http.MethodGet, "/api/skills/scan", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/skills/scan = %d: %s", rr.Code, rr.Body.String())
	}
	var scanResp struct {
		Skills []tools.ScannedSkill `json:"skills"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode skills: %v", err)
	}
	if len(scanResp.Skills) != 1 || scanResp.Skills[0].Name != "waveb-helper" {
		t.Fatalf("unexpected scanned skills: %+v", scanResp.Skills)
	}

	// MCP servers CRUD (disabled so no child process is spawned)
	rr = doReq(t, srv, http.MethodPost, "/api/mcp-servers", map[string]any{
		"name":    "local-tools",
		"command": "echo",
		"args":    []string{"ok"},
		"enabled": false,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/mcp-servers = %d: %s", rr.Code, rr.Body.String())
	}
	var mcpCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &mcpCreated)

	rr = doReq(t, srv, http.MethodGet, "/api/mcp-servers", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp-servers = %d", rr.Code)
	}
	rr = doReq(t, srv, http.MethodGet, "/api/mcp-servers/tools", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp-servers/tools = %d", rr.Code)
	}
	rr = doReq(t, srv, http.MethodDelete, "/api/mcp-servers/"+mcpCreated.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/mcp-servers/%s = %d", mcpCreated.ID, rr.Code)
	}
}

func TestWaveB_ChatForkExportSearchBtwAndUsage(t *testing.T) {
	srv, store, _ := newTestServer(t, true)
	ctx := context.Background()

	ag := &db.Agent{
		Name:         "WaveB Agent",
		Provider:     "mock",
		Model:        "mock-model-1",
		SystemPrompt: "Be helpful.",
	}
	if err := store.CreateAgent(ctx, ag); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	sess := &db.ChatSession{
		Title:   "Original Session",
		AgentID: ag.ID,
	}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	m1 := &db.ChatMessage{SessionID: sess.ID, Role: "user", Content: "Tell me about kestrel architecture"}
	m2 := &db.ChatMessage{SessionID: sess.ID, Role: "assistant", Content: "Kestrel uses SQLite and Go."}
	m3 := &db.ChatMessage{SessionID: sess.ID, Role: "user", Content: "Second question"}
	for _, m := range []*db.ChatMessage{m1, m2, m3} {
		if err := store.AddMessage(ctx, m); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}

	// /btw side question
	rr := doReq(t, srv, http.MethodPost, "/api/sessions/"+sess.ID+"/btw", map[string]any{
		"question": "Quick side question?",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/sessions/{id}/btw = %d: %s", rr.Code, rr.Body.String())
	}
	var btwResp struct {
		Answer string `json:"answer"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &btwResp)
	if btwResp.Answer == "" {
		t.Fatalf("expected non-empty btw answer")
	}

	// Fork up to m2
	rr = doReq(t, srv, http.MethodPost, "/api/sessions/"+sess.ID+"/fork", map[string]any{
		"up_to_message_id": m2.ID,
		"title":            "Branched",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/sessions/{id}/fork = %d: %s", rr.Code, rr.Body.String())
	}
	var forked db.ChatSession
	_ = json.Unmarshal(rr.Body.Bytes(), &forked)
	if forked.ID == "" || forked.Title != "Branched" {
		t.Fatalf("unexpected forked session: %+v", forked)
	}
	forkedMsgs, err := store.ListMessages(ctx, forked.ID)
	if err != nil || len(forkedMsgs) != 2 {
		t.Fatalf("expected 2 forked messages, got %d (err=%v)", len(forkedMsgs), err)
	}

	// Export markdown
	rr = doReq(t, srv, http.MethodGet, "/api/sessions/"+sess.ID+"/export", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/sessions/{id}/export = %d: %s", rr.Code, rr.Body.String())
	}
	var expResp struct {
		Markdown string `json:"markdown"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &expResp)
	if !strings.Contains(expResp.Markdown, "Original Session") || !strings.Contains(expResp.Markdown, "Kestrel uses SQLite and Go.") {
		t.Fatalf("unexpected markdown export: %s", expResp.Markdown)
	}

	// Search messages
	rr = doReq(t, srv, http.MethodGet, "/api/messages/search?q=SQLite&limit=10", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/messages/search = %d: %s", rr.Code, rr.Body.String())
	}
	var searchResp struct {
		Hits []map[string]any `json:"hits"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &searchResp)
	if len(searchResp.Hits) < 1 {
		t.Fatalf("expected at least 1 search hit")
	}

	// Record usage and fetch /api/usage
	if err := srv.agent.RecordUsage(ctx, sess.ID, "", ag.ID, "mock", "mock-model-1", 10, 20, 42); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	rr = doReq(t, srv, http.MethodGet, "/api/usage", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/usage = %d: %s", rr.Code, rr.Body.String())
	}
	var usageResp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &usageResp)
	if usageResp["total_tokens"] != float64(30) {
		t.Fatalf("total_tokens = %v, want 30", usageResp["total_tokens"])
	}
}

func TestWaveB_WorkflowsCRUDAndRun(t *testing.T) {
	srv, store, _ := newTestServer(t, true)
	ctx := context.Background()

	ag := &db.Agent{
		Name:     "WF Agent",
		Provider: "mock",
		Model:    "mock-model-1",
	}
	if err := store.CreateAgent(ctx, ag); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	rr := doReq(t, srv, http.MethodPost, "/api/workflows", map[string]any{
		"name":        "summarize-flow",
		"description": "Two-step prompt flow",
		"nodes": []workflows.Node{
			{ID: "step1", Kind: workflows.NodePrompt, AgentID: ag.ID, Prompt: "Say hello to {{input.topic}}"},
			{ID: "step2", Kind: workflows.NodePrompt, AgentID: ag.ID, Prompt: "Refine: {{step1}}"},
		},
		"edges": []workflows.Edge{
			{From: "step1", To: "step2"},
		},
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/workflows = %d: %s", rr.Code, rr.Body.String())
	}
	var wf workflows.Workflow
	_ = json.Unmarshal(rr.Body.Bytes(), &wf)
	if wf.ID == "" {
		t.Fatalf("expected workflow ID")
	}

	// List workflows
	rr = doReq(t, srv, http.MethodGet, "/api/workflows", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/workflows = %d", rr.Code)
	}

	// Run workflow
	rr = doReq(t, srv, http.MethodPost, "/api/workflows/"+wf.ID+"/run", map[string]any{
		"input": map[string]any{"topic": "Kestrel"},
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/workflows/{id}/run = %d: %s", rr.Code, rr.Body.String())
	}
	var run workflows.WorkflowRun
	_ = json.Unmarshal(rr.Body.Bytes(), &run)
	if run.Status != "completed" || run.Outputs["step2"] == "" {
		t.Fatalf("unexpected workflow run: %+v", run)
	}

	// Delete workflow
	rr = doReq(t, srv, http.MethodDelete, "/api/workflows/"+wf.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/workflows/{id} = %d", rr.Code)
	}
}

func TestWaveB_MemoryTrashGraphQuestionsPeopleAndImport(t *testing.T) {
	srv, store, _ := newTestServer(t, true)
	ctx := context.Background()

	// Save a memory and link entities
	saved, err := srv.mem.Save(ctx, memory.SaveRequest{
		DrawerKind:  "people",
		DrawerKey:   "alice",
		TopicKey:    "role",
		Layer:       "factual",
		Content:     "Alice leads the Kestrel team with @bob",
		Importance:  7,
		Source:      "owner",
		Trust:       "verified",
		ForceDirect: true,
	})
	if err != nil {
		t.Fatalf("mem.Save: %v", err)
	}
	if err := srv.mem.ExtractAndLinkEntities(ctx, saved.Memory); err != nil {
		t.Fatalf("ExtractAndLinkEntities: %v", err)
	}

	// Graph
	rr := doReq(t, srv, http.MethodGet, "/api/memories/graph", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/memories/graph = %d: %s", rr.Code, rr.Body.String())
	}
	var graph map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &graph)
	if graph["edge_count"] == float64(0) {
		t.Fatalf("expected non-zero edge_count in graph: %+v", graph)
	}

	// Soft-delete -> trash -> restore -> soft-delete -> purge
	if err := store.DeleteMemory(ctx, saved.Memory.ID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	rr = doReq(t, srv, http.MethodGet, "/api/memories/trash", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/memories/trash = %d", rr.Code)
	}
	var trashResp struct {
		Memories []db.Memory `json:"memories"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &trashResp)
	if len(trashResp.Memories) != 1 {
		t.Fatalf("expected 1 memory in trash, got %d", len(trashResp.Memories))
	}

	rr = doReq(t, srv, http.MethodPost, "/api/memories/"+saved.Memory.ID+"/restore", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/memories/{id}/restore = %d: %s", rr.Code, rr.Body.String())
	}

	// Export person before forgetting
	rr = doReq(t, srv, http.MethodGet, "/api/memories/people/alice/export", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/memories/people/alice/export = %d", rr.Code)
	}
	rr = doReq(t, srv, http.MethodDelete, "/api/memories/people/alice", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/memories/people/alice = %d", rr.Code)
	}

	// Purge another memory
	saved2, err := srv.mem.Save(ctx, memory.SaveRequest{
		DrawerKind:  "owner",
		TopicKey:    "temp",
		Layer:       "factual",
		Content:     "Temporary note to purge",
		ForceDirect: true,
	})
	if err != nil {
		t.Fatalf("mem.Save 2: %v", err)
	}
	rr = doReq(t, srv, http.MethodDelete, "/api/memories/"+saved2.Memory.ID+"/purge", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/memories/{id}/purge = %d: %s", rr.Code, rr.Body.String())
	}

	// Open questions
	rr = doReq(t, srv, http.MethodPost, "/api/memories/questions", map[string]any{
		"project_id": "proj-1",
		"question":   "Which port does Kestrel listen on?",
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/memories/questions = %d: %s", rr.Code, rr.Body.String())
	}
	var qCreated struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &qCreated)

	rr = doReq(t, srv, http.MethodGet, "/api/memories/questions", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/memories/questions = %d", rr.Code)
	}
	rr = doReq(t, srv, http.MethodPost, "/api/memories/questions/"+qCreated.ID+"/answer", map[string]any{
		"answer": "Port 41522",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/memories/questions/{id}/answer = %d: %s", rr.Code, rr.Body.String())
	}

	// Import coding history
	jsonl := `{"role":"user","content":"We standardized all Kestrel services on Go 1.23 and SQLite WAL mode."}` + "\n"
	rr = doReq(t, srv, http.MethodPost, "/api/memories/import-history", map[string]any{
		"drawer_kind": "project",
		"drawer_key":  "proj-1",
		"format":      "claude-code",
		"data":        jsonl,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/memories/import-history = %d: %s", rr.Code, rr.Body.String())
	}
	var rep memory.ImportReport
	_ = json.Unmarshal(rr.Body.Bytes(), &rep)
	if rep.ProposalsCreated != 1 {
		t.Fatalf("ProposalsCreated = %d, want 1", rep.ProposalsCreated)
	}
}
