package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/scheduler"
)

type decisionMockLLM struct{}

func (m *decisionMockLLM) Name() string  { return "mock-meeting" }
func (m *decisionMockLLM) IsLocal() bool { return true }
func (m *decisionMockLLM) ListModels(ctx context.Context) ([]string, error) {
	return []string{"mock-model"}, nil
}
func (m *decisionMockLLM) StreamChat(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
	return &llm.ChatResponse{
		Content: "Let's ship the API docs.\nDECISION: Add OpenAPI examples for all endpoints",
	}, nil
}

func TestDocsAndNightEndpoints(t *testing.T) {
	srv, store, _ := newTestServer(t, true)
	ctx := context.Background()

	projRoot := t.TempDir()
	docPath := filepath.Join(projRoot, "README.md")
	if err := os.WriteFile(docPath, []byte("# Architecture\n\nKestrel uses SQLite WAL and hybrid search for docs.\n"), 0o600); err != nil {
		t.Fatalf("write doc: %v", err)
	}

	proj := &db.Project{
		Name:      "Docs Project",
		Slug:      "docs-project",
		RootPath:  projRoot,
		LocalOnly: true,
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// 1. Index project docs
	rr := doReq(t, srv, http.MethodPost, "/api/projects/"+proj.ID+"/index-docs", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /index-docs = %d: %s", rr.Code, rr.Body.String())
	}
	var idxRep memory.DocIndexReport
	if err := json.Unmarshal(rr.Body.Bytes(), &idxRep); err != nil {
		t.Fatalf("decode index report: %v", err)
	}
	if idxRep.FilesIndexed != 1 || idxRep.ChunksStored == 0 {
		t.Fatalf("unexpected DocIndexReport: %+v", idxRep)
	}

	// 2. List project docs
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/docs", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /docs = %d: %s", rr.Code, rr.Body.String())
	}
	var docsResp struct {
		Docs []map[string]any `json:"docs"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &docsResp); err != nil {
		t.Fatalf("decode docsResp: %v", err)
	}
	if len(docsResp.Docs) != 1 {
		t.Fatalf("expected 1 doc, got %d", len(docsResp.Docs))
	}

	// 3. Search project docs
	rr = doReq(t, srv, http.MethodPost, "/api/projects/"+proj.ID+"/docs/search", map[string]any{
		"query":      "hybrid search SQLite",
		"limit":      5,
		"local_only": false,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /docs/search = %d: %s", rr.Code, rr.Body.String())
	}
	var searchResp struct {
		Hits []memory.DocChunkHit `json:"hits"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode searchResp: %v", err)
	}
	if len(searchResp.Hits) == 0 {
		t.Fatalf("expected at least 1 doc search hit")
	}

	// 4. Night status before run
	rr = doReq(t, srv, http.MethodGet, "/api/night/status", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/night/status = %d: %s", rr.Code, rr.Body.String())
	}
	var statusBefore struct {
		LastReport *scheduler.NightReport `json:"last_report"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &statusBefore); err != nil {
		t.Fatalf("decode statusBefore: %v", err)
	}
	if statusBefore.LastReport != nil {
		t.Fatalf("expected nil last_report before run, got %+v", statusBefore.LastReport)
	}

	// 5. Trigger night run
	rr = doReq(t, srv, http.MethodPost, "/api/night/run", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/night/run = %d: %s", rr.Code, rr.Body.String())
	}
	var nightRep scheduler.NightReport
	if err := json.Unmarshal(rr.Body.Bytes(), &nightRep); err != nil {
		t.Fatalf("decode nightRep: %v", err)
	}
	if nightRep.ProjectsIndexed < 1 || nightRep.SummariesWritten < 1 {
		t.Fatalf("unexpected night report: %+v", nightRep)
	}

	// 6. Night status after run
	rr = doReq(t, srv, http.MethodGet, "/api/night/status", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/night/status after = %d: %s", rr.Code, rr.Body.String())
	}
	var statusAfter struct {
		LastReport *scheduler.NightReport `json:"last_report"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &statusAfter); err != nil {
		t.Fatalf("decode statusAfter: %v", err)
	}
	if statusAfter.LastReport == nil || statusAfter.LastReport.SummariesWritten < 1 {
		t.Fatalf("expected populated last_report, got %+v", statusAfter.LastReport)
	}

	// 7. Project summaries
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/summaries", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /summaries = %d: %s", rr.Code, rr.Body.String())
	}
	var sumResp struct {
		Summaries []projectSummaryItem `json:"summaries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode sumResp: %v", err)
	}
	if len(sumResp.Summaries) == 0 {
		t.Fatalf("expected at least 1 project summary")
	}
}

func TestMCPInstallAndNotesImportEndpoints(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	srv, store, _ := newTestServer(t, true)
	ctx := context.Background()

	proj := &db.Project{
		Name: "MCP Project",
		Slug: "mcp-project",
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// 1. Install MCP with auto-minted capability
	rr := doReq(t, srv, http.MethodPost, "/api/projects/"+proj.ID+"/mcp/install", map[string]any{
		"client": "claude-code",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /mcp/install = %d: %s", rr.Code, rr.Body.String())
	}
	var installResp struct {
		ConfigPath string `json:"config_path"`
		Token      string `json:"token"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &installResp); err != nil {
		t.Fatalf("decode installResp: %v", err)
	}
	if !strings.HasPrefix(installResp.ConfigPath, fakeHome) {
		t.Fatalf("expected config_path under %q, got %q", fakeHome, installResp.ConfigPath)
	}
	if !strings.HasPrefix(installResp.Token, "kcap_") {
		t.Fatalf("expected minted kcap_ token, got %q", installResp.Token)
	}
	if _, err := os.Stat(installResp.ConfigPath); err != nil {
		t.Fatalf("expected installed config file at %q: %v", installResp.ConfigPath, err)
	}

	// 2. Import notes to proposals
	rr = doReq(t, srv, http.MethodPost, "/api/memories/import", map[string]any{
		"drawer_kind": "project",
		"drawer_key":  proj.ID,
		"source":      "obsidian-notes",
		"text":        "# Decisions\n\nAlways validate capability tokens before executing MCP tools, and never log sk-1234567890abcdef1234567890abcdef.",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/memories/import = %d: %s", rr.Code, rr.Body.String())
	}
	var importRep memory.ImportReport
	if err := json.Unmarshal(rr.Body.Bytes(), &importRep); err != nil {
		t.Fatalf("decode importRep: %v", err)
	}
	if importRep.ProposalsCreated != 1 || importRep.SecretsRedacted < 1 {
		t.Fatalf("unexpected ImportReport: %+v", importRep)
	}
}

func TestMeetingEndpoints(t *testing.T) {
	srv, store, router := newTestServer(t, true)
	router.Register(&decisionMockLLM{})
	ctx := context.Background()

	proj := &db.Project{
		Name: "Meeting Project",
		Slug: "meeting-project",
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	ag := &db.Agent{
		Name:     "Planner",
		Role:     "architect",
		Provider: "mock-meeting",
		Model:    "mock-model",
	}
	if err := store.CreateAgent(ctx, ag); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	// 1. Create meeting
	rr := doReq(t, srv, http.MethodPost, "/api/meetings", map[string]any{
		"title":           "API Design Review",
		"topic":           "Finalize REST endpoints",
		"project_id":      proj.ID,
		"participant_ids": []string{ag.ID},
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/meetings = %d: %s", rr.Code, rr.Body.String())
	}
	var created agent.Meeting
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created meeting: %v", err)
	}
	if created.ID == "" {
		t.Fatalf("expected meeting ID")
	}

	// 2. List meetings
	rr = doReq(t, srv, http.MethodGet, "/api/meetings", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/meetings = %d: %s", rr.Code, rr.Body.String())
	}
	var list []agent.Meeting
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode meetings list: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("unexpected meetings list: %+v", list)
	}

	// 3. Get meeting
	rr = doReq(t, srv, http.MethodGet, "/api/meetings/"+created.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/meetings/{id} = %d: %s", rr.Code, rr.Body.String())
	}

	// 4. Run round
	rr = doReq(t, srv, http.MethodPost, "/api/meetings/"+created.ID+"/round", map[string]any{
		"prompt": "What should we do next?",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/meetings/{id}/round = %d: %s", rr.Code, rr.Body.String())
	}
	var afterRound agent.Meeting
	if err := json.Unmarshal(rr.Body.Bytes(), &afterRound); err != nil {
		t.Fatalf("decode afterRound: %v", err)
	}
	if len(afterRound.Decisions) == 0 {
		t.Fatalf("expected extracted decision after round, got %+v", afterRound)
	}
	decID := afterRound.Decisions[0].ID

	// 5. Promote decision to task
	rr = doReq(t, srv, http.MethodPost, "/api/meetings/"+created.ID+"/decisions/"+decID+"/promote", map[string]any{
		"agent_id": ag.ID,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /promote = %d: %s", rr.Code, rr.Body.String())
	}
	var task db.Task
	if err := json.Unmarshal(rr.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode promoted task: %v", err)
	}
	if task.ID == "" || task.AgentID != ag.ID {
		t.Fatalf("unexpected promoted task: %+v", task)
	}

	// 6. Delete meeting
	rr = doReq(t, srv, http.MethodDelete, "/api/meetings/"+created.ID, nil, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/meetings/{id} = %d: %s", rr.Code, rr.Body.String())
	}
	rr = doReq(t, srv, http.MethodGet, "/api/meetings/"+created.ID, nil, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", rr.Code)
	}
}
