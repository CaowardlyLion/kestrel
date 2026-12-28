package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/audit"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/workflows"
)

func TestWave3_DelegationTreeParentTaskID(t *testing.T) {
	srv, _, _ := newTestServer(t, true)
	ctx := context.Background()

	parent := &db.Task{
		Title:       "Parent task",
		Description: "Top-level goal",
	}
	if err := srv.store.CreateTask(ctx, parent); err != nil {
		t.Fatalf("CreateTask parent: %v", err)
	}

	child := &db.Task{
		Title:        "Child task",
		Description:  "Subtask",
		ParentTaskID: parent.ID,
	}
	if err := srv.store.CreateTask(ctx, child); err != nil {
		t.Fatalf("CreateTask child: %v", err)
	}

	got, err := srv.store.GetTask(ctx, child.ID)
	if err != nil {
		t.Fatalf("GetTask child: %v", err)
	}
	if got.ParentTaskID != parent.ID {
		t.Fatalf("GetTask ParentTaskID = %q, want %q", got.ParentTaskID, parent.ID)
	}

	listed, err := srv.store.ListTasks(ctx, "", "")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	var found bool
	for _, tk := range listed {
		if tk.ID == child.ID {
			found = true
			if tk.ParentTaskID != parent.ID {
				t.Fatalf("ListTasks ParentTaskID = %q, want %q", tk.ParentTaskID, parent.ID)
			}
		}
	}
	if !found {
		t.Fatalf("child task %q not found in ListTasks", child.ID)
	}

	otherParent := &db.Task{Title: "Other parent"}
	if err := srv.store.CreateTask(ctx, otherParent); err != nil {
		t.Fatalf("CreateTask otherParent: %v", err)
	}
	got.ParentTaskID = otherParent.ID
	if err := srv.store.UpdateTask(ctx, got); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	updated, err := srv.store.GetTask(ctx, child.ID)
	if err != nil {
		t.Fatalf("GetTask after update: %v", err)
	}
	if updated.ParentTaskID != otherParent.ID {
		t.Fatalf("updated ParentTaskID = %q, want %q", updated.ParentTaskID, otherParent.ID)
	}
}

func TestWave3_AgentExportImport(t *testing.T) {
	srv, _, _ := newTestServer(t, true)
	ctx := context.Background()

	ag := &db.Agent{
		Name:         "Researcher",
		Role:         "analyst",
		Description:  "Finds facts",
		Personality:  "concise",
		SystemPrompt: "Be thorough.",
		Provider:     "openai",
		Model:        "gpt-4o",
		Temperature:  0.2,
		MaxTokens:    2048,
	}
	if err := srv.store.CreateAgent(ctx, ag); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if err := srv.store.UpsertAgentSkill(ctx, &db.AgentSkill{
		AgentID:     ag.ID,
		Name:        "summarize",
		Description: "Summarize docs",
		Body:        "Keep it short.",
		ContentHash: sha256Hex("Keep it short."),
	}); err != nil {
		t.Fatalf("UpsertAgentSkill: %v", err)
	}
	if err := srv.store.SetToolGrants(ctx, ag.ID, []db.AgentToolGrant{
		{AgentID: ag.ID, ToolName: "shell", Mode: "allow", ConfigJSON: `{"secret":"nope"}`},
	}); err != nil {
		t.Fatalf("SetToolGrants: %v", err)
	}

	// Export
	rr := doReq(t, srv, http.MethodGet, "/api/agents/"+ag.ID+"/export", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/agents/%s/export = %d: %s", ag.ID, rr.Code, rr.Body.String())
	}
	rawBody := rr.Body.String()
	if strings.Contains(rawBody, "grants") || strings.Contains(rawBody, "shell") || strings.Contains(rawBody, "nope") {
		t.Fatalf("export leaked grants/secrets: %s", rawBody)
	}

	var bundle agentExportBundle
	if err := json.Unmarshal(rr.Body.Bytes(), &bundle); err != nil {
		t.Fatalf("decode export bundle: %v", err)
	}
	if bundle.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", bundle.SchemaVersion)
	}
	if bundle.Agent.Name != "Researcher" || bundle.Agent.MaxTokens != 2048 {
		t.Fatalf("unexpected exported agent: %+v", bundle.Agent)
	}
	if len(bundle.Skills) != 1 || bundle.Skills[0].Name != "summarize" {
		t.Fatalf("unexpected exported skills: %+v", bundle.Skills)
	}

	// First import -> should rename to "Researcher (imported)"
	rr = doReq(t, srv, http.MethodPost, "/api/agents/import", bundle, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/agents/import #1 = %d: %s", rr.Code, rr.Body.String())
	}
	var imp1 db.Agent
	if err := json.Unmarshal(rr.Body.Bytes(), &imp1); err != nil {
		t.Fatalf("decode imported agent #1: %v", err)
	}
	if imp1.Name != "Researcher (imported)" {
		t.Fatalf("imported #1 name = %q, want %q", imp1.Name, "Researcher (imported)")
	}
	skills1, err := srv.store.ListAgentSkills(ctx, imp1.ID)
	if err != nil || len(skills1) != 1 || skills1[0].Name != "summarize" {
		t.Fatalf("imported #1 skills = %+v, err=%v", skills1, err)
	}

	// Second import -> should rename to "Researcher (imported 2)"
	rr = doReq(t, srv, http.MethodPost, "/api/agents/import", bundle, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/agents/import #2 = %d: %s", rr.Code, rr.Body.String())
	}
	var imp2 db.Agent
	if err := json.Unmarshal(rr.Body.Bytes(), &imp2); err != nil {
		t.Fatalf("decode imported agent #2: %v", err)
	}
	if imp2.Name != "Researcher (imported 2)" {
		t.Fatalf("imported #2 name = %q, want %q", imp2.Name, "Researcher (imported 2)")
	}

	// Audit log recorded import
	rr = doReq(t, srv, http.MethodGet, "/api/audit?category=agent&limit=10", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/audit = %d: %s", rr.Code, rr.Body.String())
	}
	var auditResp struct {
		Entries []audit.Entry `json:"entries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &auditResp); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	var sawImport bool
	for _, e := range auditResp.Entries {
		if e.Action == "import" && e.TargetID == imp1.ID {
			sawImport = true
		}
	}
	if !sawImport {
		t.Fatalf("expected agent import audit entry for %s", imp1.ID)
	}
}

func TestWave3_ProjectTreeFileAndGitDiff(t *testing.T) {
	srv, _, _ := newTestServer(t, true)
	ctx := context.Background()

	// Project with empty RootPath -> rejected
	emptyProj := &db.Project{Name: "NoRoot", Slug: "noroot", RootPath: ""}
	if err := srv.store.CreateProject(ctx, emptyProj); err != nil {
		t.Fatalf("CreateProject empty: %v", err)
	}
	rr := doReq(t, srv, http.MethodGet, "/api/projects/"+emptyProj.ID+"/tree", nil, nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("empty root_path tree = %d, want 400", rr.Code)
	}

	// Project with real temp directory
	root := t.TempDir()
	outside := t.TempDir()
	outsideSecret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}

	for _, dir := range []string{".git", "node_modules", "src", "docs"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatalf("write .git/HEAD: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg.js"), []byte("module.exports={}"), 0o600); err != nil {
		t.Fatalf("write node_modules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Kestrel\n"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "binary.bin"), []byte{0x00, 0x01, 0x02}, 0o600); err != nil {
		t.Fatalf("write binary.bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "huge.txt"), bytes.Repeat([]byte("a"), maxProjectFileBytes+10), 0o600); err != nil {
		t.Fatalf("write huge.txt: %v", err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(root, "escape-link.txt")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape-dir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}

	proj := &db.Project{Name: "Repo", Slug: "repo", RootPath: root}
	if err := srv.store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// Tree root: skips .git, node_modules, escaping symlinks; dirs first then files alphabetically
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/tree", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET tree = %d: %s", rr.Code, rr.Body.String())
	}
	var treeResp struct {
		Path    string             `json:"path"`
		Entries []projectTreeEntry `json:"entries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &treeResp); err != nil {
		t.Fatalf("decode tree: %v", err)
	}
	var names []string
	for _, e := range treeResp.Entries {
		names = append(names, e.Name)
		if e.Name == ".git" || e.Name == "node_modules" || e.Name == "escape-link.txt" || e.Name == "escape-dir" {
			t.Fatalf("unexpected entry %q in tree", e.Name)
		}
	}
	wantOrder := []string{"docs", "src", "binary.bin", "huge.txt", "README.md"}
	if strings.Join(names, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("tree order = %v, want %v", names, wantOrder)
	}

	// Tree subdir
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/tree?path=src", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET tree?path=src = %d: %s", rr.Code, rr.Body.String())
	}

	// Read valid UTF-8 file
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/file?path=src/main.go", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET file = %d: %s", rr.Code, rr.Body.String())
	}
	var fileResp struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Size    int    `json:"size"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &fileResp); err != nil {
		t.Fatalf("decode file: %v", err)
	}
	if fileResp.Path != "src/main.go" || fileResp.Content != "package main\n" || fileResp.Size != 13 {
		t.Fatalf("unexpected file response: %+v", fileResp)
	}

	// Reject binary & oversized files
	if rr := doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/file?path=binary.bin", nil, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("binary file = %d, want 400", rr.Code)
	}
	if rr := doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/file?path=huge.txt", nil, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("huge file = %d, want 400", rr.Code)
	}

	// Traversal, absolute path, and symlink escape rejection
	for _, badPath := range []string{"../secret.txt", "src/../../secret.txt", "/etc/passwd", "escape-link.txt", "escape-dir"} {
		if rr := doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/file?path="+badPath, nil, nil); rr.Code < 400 {
			t.Fatalf("file badPath=%q got %d, want >= 400", badPath, rr.Code)
		}
		if rr := doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/tree?path="+badPath, nil, nil); rr.Code < 400 {
			t.Fatalf("tree badPath=%q got %d, want >= 400", badPath, rr.Code)
		}
	}

	// Git diff on non-git dir (remove fake .git dir first)
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatalf("remove fake .git: %v", err)
	}
	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/git-diff", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET git-diff (non-git) = %d: %s", rr.Code, rr.Body.String())
	}
	var diffResp struct {
		IsGit  bool   `json:"is_git"`
		Status string `json:"status"`
		Diff   string `json:"diff"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &diffResp); err != nil {
		t.Fatalf("decode git-diff: %v", err)
	}
	if diffResp.IsGit {
		t.Fatalf("expected is_git=false for non-git dir")
	}

	// Initialize git repo, commit README.md, then modify it
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Kestrel Updated\n"), 0o600); err != nil {
		t.Fatalf("modify README.md: %v", err)
	}

	rr = doReq(t, srv, http.MethodGet, "/api/projects/"+proj.ID+"/git-diff", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET git-diff (git) = %d: %s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &diffResp); err != nil {
		t.Fatalf("decode git-diff: %v", err)
	}
	if !diffResp.IsGit || !strings.Contains(diffResp.Status, "README.md") || !strings.Contains(diffResp.Diff, "Kestrel Updated") {
		t.Fatalf("unexpected git-diff response: %+v", diffResp)
	}
}

func TestWave3_WorkflowsListParsedNodesAndEdges(t *testing.T) {
	srv, _, _ := newTestServer(t, true)

	createBody := map[string]any{
		"name":        "wave3-wf",
		"description": "Two-step workflow",
		"nodes": []workflows.Node{
			{ID: "n1", Kind: workflows.NodeDelay, Name: "wait", DelayMs: 1},
			{ID: "n2", Kind: workflows.NodeDelay, Name: "wait2", DelayMs: 1},
		},
		"edges": []workflows.Edge{
			{From: "n1", To: "n2"},
		},
	}
	rr := doReq(t, srv, http.MethodPost, "/api/workflows", createBody, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/workflows = %d: %s", rr.Code, rr.Body.String())
	}

	rr = doReq(t, srv, http.MethodGet, "/api/workflows", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/workflows = %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Workflows []workflows.Workflow `json:"workflows"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode workflows: %v", err)
	}
	if len(resp.Workflows) != 1 || len(resp.Workflows[0].Nodes) != 2 || len(resp.Workflows[0].Edges) != 1 {
		t.Fatalf("unexpected workflows response: %+v", resp.Workflows)
	}
}
