package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/sandbox"
)

type mockSandbox struct {
	lastReq sandbox.ExecRequest
	result  *sandbox.ExecResult
	err     error
}

func (m *mockSandbox) Available(ctx context.Context) bool { return true }

func (m *mockSandbox) Exec(ctx context.Context, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	m.lastReq = req
	if m.err != nil {
		return nil, m.err
	}
	if m.result != nil {
		return m.result, nil
	}
	return &sandbox.ExecResult{Stdout: "ok", ExitCode: 0}, nil
}

type mockMemory struct {
	recalledQuery string
}

func (m *mockMemory) Recall(ctx context.Context, query, projectID, taskID string, isLocal bool, limit int) (any, error) {
	m.recalledQuery = query
	return []map[string]any{{"query": query, "project_id": projectID, "limit": limit}}, nil
}

func (m *mockMemory) Save(ctx context.Context, drawerKind, drawerKey, topicKey, content string, importance int, source string) (any, error) {
	return map[string]any{"saved": true, "topic_key": topicKey}, nil
}

func (m *mockMemory) Supersede(ctx context.Context, memoryID, newContent, changedBy, reason string) (any, error) {
	return map[string]any{"superseded": memoryID}, nil
}

func (m *mockMemory) Propose(ctx context.Context, drawerKind, drawerKey, topicKey, content, reason, source string) (any, error) {
	return map[string]any{"proposed": true}, nil
}

func (m *mockMemory) WriteHandoff(ctx context.Context, scopeKind, scopeID, agentID string, done, left, next, blockers, files, questions []string) (any, error) {
	return map[string]any{"handoff": true, "scope_id": scopeID}, nil
}

func (m *mockMemory) WhereAppears(ctx context.Context, projectID, memoryID string) (any, error) {
	return []string{projectID}, nil
}

func setupTestEnv(t *testing.T) (*db.Store, *Registry, *mockSandbox, *mockMemory, string, string) {
	t.Helper()
	key := []byte("01234567890123456789012345678901")
	store, err := db.Open(":memory:", key)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	parent := &db.Agent{ID: "parent-agent", Name: "Parent"}
	if err := store.CreateAgent(ctx, parent); err != nil {
		t.Fatalf("CreateAgent parent: %v", err)
	}
	child := &db.Agent{ID: "child-agent", Name: "Child"}
	if err := store.CreateAgent(ctx, child); err != nil {
		t.Fatalf("CreateAgent child: %v", err)
	}

	sb := &mockSandbox{}
	mem := &mockMemory{}
	reg := NewRegistry(store, sb, mem)
	return store, reg, sb, mem, parent.ID, child.ID
}

func TestGrantIntersectionAndListLLMTools(t *testing.T) {
	store, reg, _, _, parentID, childID := setupTestEnv(t)
	ctx := context.Background()

	// Unknown tool is always fail-closed deny.
	mode, err := reg.EffectiveMode(ctx, childID, "", "nonexistent_tool")
	if err != nil {
		t.Fatalf("EffectiveMode unknown: %v", err)
	}
	if mode != ModeDeny {
		t.Fatalf("expected deny for unknown tool, got %q", mode)
	}

	// Child has allow for shell_exec and file_write, but parent has ask/deny.
	if err := store.SetToolGrants(ctx, parentID, []db.AgentToolGrant{
		{ToolName: "shell_exec", Mode: ModeDeny},
		{ToolName: "file_write", Mode: ModeAsk},
		{ToolName: "file_read", Mode: ModeAllow},
	}); err != nil {
		t.Fatalf("SetToolGrants parent: %v", err)
	}
	if err := store.SetToolGrants(ctx, childID, []db.AgentToolGrant{
		{ToolName: "shell_exec", Mode: ModeAllow},
		{ToolName: "file_write", Mode: ModeAllow},
		{ToolName: "file_read", Mode: ModeAsk},
	}); err != nil {
		t.Fatalf("SetToolGrants child: %v", err)
	}

	// Parent deny + Child allow => deny
	mode, err = reg.EffectiveMode(ctx, childID, parentID, "shell_exec")
	if err != nil {
		t.Fatalf("EffectiveMode shell_exec: %v", err)
	}
	if mode != ModeDeny {
		t.Fatalf("expected deny when parent is deny and child is allow, got %q", mode)
	}

	// Parent ask + Child allow => ask
	mode, err = reg.EffectiveMode(ctx, childID, parentID, "file_write")
	if err != nil {
		t.Fatalf("EffectiveMode file_write: %v", err)
	}
	if mode != ModeAsk {
		t.Fatalf("expected ask when parent is ask and child is allow, got %q", mode)
	}

	// Parent allow + Child ask => ask
	mode, err = reg.EffectiveMode(ctx, childID, parentID, "file_read")
	if err != nil {
		t.Fatalf("EffectiveMode file_read: %v", err)
	}
	if mode != ModeAsk {
		t.Fatalf("expected ask when parent is allow and child is ask, got %q", mode)
	}

	// ListLLMTools must exclude shell_exec (effective deny) and include file_write & file_read.
	defs, err := reg.ListLLMTools(ctx, childID, parentID)
	if err != nil {
		t.Fatalf("ListLLMTools: %v", err)
	}
	seen := make(map[string]bool)
	for _, d := range defs {
		seen[d.Name] = true
	}
	if seen["shell_exec"] {
		t.Fatalf("expected shell_exec to be excluded from ListLLMTools")
	}
	if !seen["file_write"] || !seen["file_read"] {
		t.Fatalf("expected file_write and file_read in ListLLMTools")
	}

	// Invoking denied tool must fail with permission error.
	_, err = reg.Invoke(ctx, ExecContext{AgentID: childID, ParentAgentID: parentID}, "shell_exec", json.RawMessage(`{"command":"ls"}`))
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected permission denied error, got %v", err)
	}
}

func TestApprovalGateAndSingleUseExecution(t *testing.T) {
	store, reg, _, _, _, childID := setupTestEnv(t)
	ctx := context.Background()
	root := t.TempDir()

	execCtx := ExecContext{
		AgentID:     childID,
		ProjectRoot: root,
		RunID:       "run-1",
		SessionID:   "sess-1",
	}
	args := json.RawMessage(`{"path":"notes/hello.txt","content":"hello kestrel"}`)

	// First call without ApprovedID pauses with ErrApprovalRequired.
	_, err := reg.Invoke(ctx, execCtx, "file_write", args)
	var apprErr *ErrApprovalRequired
	if !errors.As(err, &apprErr) {
		t.Fatalf("expected ErrApprovalRequired, got %v", err)
	}
	if apprErr.Approval == nil || apprErr.Approval.Status != "pending" {
		t.Fatalf("unexpected approval struct: %+v", apprErr.Approval)
	}
	exp, err := parseTimestamp(apprErr.Approval.ExpiresAt)
	if err != nil {
		t.Fatalf("parse ExpiresAt: %v", err)
	}
	if time.Until(exp) < 23*time.Hour {
		t.Fatalf("expected ~24h expiry, got %v", time.Until(exp))
	}

	// Using pending approval must fail.
	execCtx.ApprovedID = apprErr.Approval.ID
	if _, err := reg.Invoke(ctx, execCtx, "file_write", args); err == nil {
		t.Fatalf("expected error when approval is still pending")
	}

	// Approve it.
	if err := store.DecideApproval(ctx, apprErr.Approval.ID, "approved"); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}

	// Mismatched agent or tool must fail.
	if _, err := reg.Invoke(ctx, ExecContext{AgentID: "parent-agent", ProjectRoot: root, ApprovedID: apprErr.Approval.ID}, "file_write", args); err == nil {
		t.Fatalf("expected error for mismatched agent")
	}
	if _, err := reg.Invoke(ctx, execCtx, "shell_exec", json.RawMessage(`{"command":"ls"}`)); err == nil {
		t.Fatalf("expected error for mismatched tool")
	}

	// Valid approved execution succeeds.
	out, err := reg.Invoke(ctx, execCtx, "file_write", args)
	if err != nil {
		t.Fatalf("approved Invoke failed: %v", err)
	}
	if !strings.Contains(out, "notes/hello.txt") {
		t.Fatalf("unexpected output: %s", out)
	}

	data, err := os.ReadFile(filepath.Join(root, "notes", "hello.txt"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "hello kestrel" {
		t.Fatalf("unexpected file content: %q", string(data))
	}

	// Approval is now marked executed and cannot be reused.
	gotAppr, err := store.GetApproval(ctx, apprErr.Approval.ID)
	if err != nil {
		t.Fatalf("GetApproval: %v", err)
	}
	if gotAppr.Status != "executed" {
		t.Fatalf("expected executed status, got %q", gotAppr.Status)
	}
	if _, err := reg.Invoke(ctx, execCtx, "file_write", args); err == nil {
		t.Fatalf("expected error when reusing executed approval")
	}
}

func TestScopedFileToolsRejectTraversalAndSymlinks(t *testing.T) {
	_, reg, _, _, _, childID := setupTestEnv(t)
	ctx := context.Background()

	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("line1\nline2\nline3"), 0o644); err != nil {
		t.Fatalf("write ok.txt: %v", err)
	}
	// Create symlink inside root pointing outside.
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	execCtx := ExecContext{AgentID: childID, ProjectRoot: root}

	// Path traversal rejected on file_read.
	if _, err := reg.Invoke(ctx, execCtx, "file_read", json.RawMessage(`{"path":"../secret.txt"}`)); err == nil {
		t.Fatalf("expected traversal error for ../secret.txt")
	}
	// Absolute path rejected.
	if _, err := reg.Invoke(ctx, execCtx, "file_read", json.RawMessage(`{"path":"/etc/passwd"}`)); err == nil {
		t.Fatalf("expected error for absolute path")
	}
	// Symlink rejected on file_read.
	if _, err := reg.Invoke(ctx, execCtx, "file_read", json.RawMessage(`{"path":"link.txt"}`)); err == nil {
		t.Fatalf("expected error for symlink file_read")
	}

	// Path traversal & symlink rejected on file_write (allow via grant to test Execute directly).
	if err := reg.store.SetToolGrants(ctx, childID, []db.AgentToolGrant{
		{ToolName: "file_write", Mode: ModeAllow},
	}); err != nil {
		t.Fatalf("SetToolGrants: %v", err)
	}
	if _, err := reg.Invoke(ctx, execCtx, "file_write", json.RawMessage(`{"path":"../escape.txt","content":"bad"}`)); err == nil {
		t.Fatalf("expected traversal error for file_write")
	}
	if _, err := reg.Invoke(ctx, execCtx, "file_write", json.RawMessage(`{"path":"link.txt","content":"bad"}`)); err == nil {
		t.Fatalf("expected symlink error for file_write")
	}

	// Valid file_read with offset/limit, file_list, file_search.
	readOut, err := reg.Invoke(ctx, execCtx, "file_read", json.RawMessage(`{"path":"ok.txt","offset":2,"limit":1}`))
	if err != nil {
		t.Fatalf("file_read: %v", err)
	}
	if readOut != "line2" {
		t.Fatalf("expected line2, got %q", readOut)
	}

	listOut, err := reg.Invoke(ctx, execCtx, "file_list", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("file_list: %v", err)
	}
	if !strings.Contains(listOut, "ok.txt") || strings.Contains(listOut, "link.txt") {
		t.Fatalf("unexpected file_list output: %s", listOut)
	}

	searchOut, err := reg.Invoke(ctx, execCtx, "file_search", json.RawMessage(`{"pattern":"line2"}`))
	if err != nil {
		t.Fatalf("file_search: %v", err)
	}
	if !strings.Contains(searchOut, "ok.txt") {
		t.Fatalf("unexpected file_search output: %s", searchOut)
	}
}

func TestShellExecCallsSandboxRunner(t *testing.T) {
	store, reg, sb, _, _, childID := setupTestEnv(t)
	ctx := context.Background()
	root := t.TempDir()

	// Default mode for shell_exec is ask.
	_, err := reg.Invoke(ctx, ExecContext{AgentID: childID, ProjectRoot: root}, "shell_exec", json.RawMessage(`{"command":"echo hi"}`))
	var apprErr *ErrApprovalRequired
	if !errors.As(err, &apprErr) {
		t.Fatalf("expected ErrApprovalRequired for shell_exec, got %v", err)
	}

	// Grant allow and test read-only default + writable=true.
	if err := store.SetToolGrants(ctx, childID, []db.AgentToolGrant{
		{ToolName: "shell_exec", Mode: ModeAllow},
	}); err != nil {
		t.Fatalf("SetToolGrants: %v", err)
	}

	sb.result = &sandbox.ExecResult{Stdout: "hi\n", ExitCode: 0}
	out, err := reg.Invoke(ctx, ExecContext{AgentID: childID, ProjectRoot: root}, "shell_exec", json.RawMessage(`{"command":"echo hi"}`))
	if err != nil {
		t.Fatalf("shell_exec: %v", err)
	}
	if !strings.Contains(out, "hi") {
		t.Fatalf("unexpected shell_exec output: %s", out)
	}
	if !sb.lastReq.ReadOnly || sb.lastReq.ProjectRoot != root || sb.lastReq.Command != "echo hi" {
		t.Fatalf("unexpected sandbox request: %+v", sb.lastReq)
	}

	_, err = reg.Invoke(ctx, ExecContext{AgentID: childID, ProjectRoot: root}, "shell_exec", json.RawMessage(`{"command":"touch a","writable":true,"timeout_seconds":5}`))
	if err != nil {
		t.Fatalf("shell_exec writable: %v", err)
	}
	if sb.lastReq.ReadOnly || sb.lastReq.Timeout != 5*time.Second {
		t.Fatalf("expected ReadOnly=false and Timeout=5s, got %+v", sb.lastReq)
	}
}

func TestGuideReadAndDelegationAndMemory(t *testing.T) {
	store, reg, _, mem, parentID, childID := setupTestEnv(t)
	ctx := context.Background()

	if err := store.UpsertAgentSkill(ctx, &db.AgentSkill{
		AgentID:     childID,
		Name:        "go-testing",
		Description: "How to write Go tests",
		Body:        "Always run go test -race.",
		ContentHash: "abc123",
	}); err != nil {
		t.Fatalf("UpsertAgentSkill: %v", err)
	}

	body, err := reg.Invoke(ctx, ExecContext{AgentID: childID}, "guide_read", json.RawMessage(`{"name":"go-testing"}`))
	if err != nil {
		t.Fatalf("guide_read: %v", err)
	}
	if body != "Always run go test -race." {
		t.Fatalf("unexpected guide body: %q", body)
	}
	if _, err := reg.Invoke(ctx, ExecContext{AgentID: childID}, "guide_read", json.RawMessage(`{"name":"missing"}`)); err == nil {
		t.Fatalf("expected error for missing skill")
	}

	// Memory recall
	memOut, err := reg.Invoke(ctx, ExecContext{AgentID: childID, ProjectID: "proj-1"}, "memory_recall", json.RawMessage(`{"query":"auth flow"}`))
	if err != nil {
		t.Fatalf("memory_recall: %v", err)
	}
	if mem.recalledQuery != "auth flow" || !strings.Contains(memOut, "proj-1") {
		t.Fatalf("unexpected memory_recall result: %s", memOut)
	}

	// Delegate to agent (grant allow to parent for test)
	if err := store.SetToolGrants(ctx, parentID, []db.AgentToolGrant{
		{ToolName: "delegate_to_agent", Mode: ModeAllow},
	}); err != nil {
		t.Fatalf("SetToolGrants: %v", err)
	}
	delOut, err := reg.Invoke(ctx, ExecContext{AgentID: parentID, TaskID: "parent-task-1"}, "delegate_to_agent", json.RawMessage(`{"agent_id":"child-agent","title":"Subtask","description":"Do work"}`))
	if err != nil {
		t.Fatalf("delegate_to_agent: %v", err)
	}
	if !strings.Contains(delOut, "child-agent") || !strings.Contains(delOut, "parent-task-1") {
		t.Fatalf("unexpected delegate_to_agent output: %s", delOut)
	}
}

type mockExternalMCPPort struct {
	defs     []llm.ToolDef
	lastName string
	lastArgs map[string]any
	result   string
	err      error
}

func (m *mockExternalMCPPort) ToolDefs() []llm.ToolDef {
	return m.defs
}

func (m *mockExternalMCPPort) CallTool(ctx context.Context, fullName string, args map[string]any) (string, error) {
	m.lastName = fullName
	m.lastArgs = args
	if m.err != nil {
		return "", m.err
	}
	return m.result, nil
}

func TestExternalMCPPortGrantsAndInvoke(t *testing.T) {
	store, reg, _, _, parentID, childID := setupTestEnv(t)
	ctx := context.Background()

	mcp := &mockExternalMCPPort{
		defs: []llm.ToolDef{
			{Name: "mcp__demo__echo", Description: "Echo text", Parameters: map[string]any{"type": "object"}},
			{Name: "mcp__demo__drop", Description: "Drop data", Parameters: map[string]any{"type": "object"}},
		},
		result: `{"echoed":"hi"}`,
	}
	reg.SetMCPManager(mcp)

	// Deny mcp__demo__drop for child; leave mcp__demo__echo at default ("ask").
	if err := store.SetToolGrants(ctx, childID, []db.AgentToolGrant{
		{ToolName: "mcp__demo__drop", Mode: ModeDeny},
	}); err != nil {
		t.Fatalf("SetToolGrants: %v", err)
	}

	defs, err := reg.ListLLMTools(ctx, childID, "")
	if err != nil {
		t.Fatalf("ListLLMTools: %v", err)
	}
	hasEcho, hasDrop := false, false
	for _, d := range defs {
		if d.Name == "mcp__demo__echo" {
			hasEcho = true
		}
		if d.Name == "mcp__demo__drop" {
			hasDrop = true
		}
	}
	if !hasEcho {
		t.Fatalf("expected mcp__demo__echo in ListLLMTools")
	}
	if hasDrop {
		t.Fatalf("did not expect denied mcp__demo__drop in ListLLMTools")
	}

	// Denied MCP tool must be refused.
	if _, err := reg.Invoke(ctx, ExecContext{AgentID: childID}, "mcp__demo__drop", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected permission denied for mcp__demo__drop, got %v", err)
	}

	// Default "ask" MCP tool must trigger approval gate.
	_, err = reg.Invoke(ctx, ExecContext{AgentID: childID, RunID: "run-mcp", SessionID: "sess-mcp"}, "mcp__demo__echo", json.RawMessage(`{"text":"hi"}`))
	var apprErr *ErrApprovalRequired
	if !errors.As(err, &apprErr) {
		t.Fatalf("expected ErrApprovalRequired for mcp__demo__echo, got %v", err)
	}

	// Approve and re-invoke with ApprovedID.
	if err := store.DecideApproval(ctx, apprErr.Approval.ID, "approved"); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}
	out, err := reg.Invoke(ctx, ExecContext{AgentID: childID, ApprovedID: apprErr.Approval.ID}, "mcp__demo__echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("approved mcp__demo__echo failed: %v", err)
	}
	if out != `{"echoed":"hi"}` || mcp.lastName != "mcp__demo__echo" || mcp.lastArgs["text"] != "hi" {
		t.Fatalf("unexpected mcp CallTool result: out=%q name=%q args=%+v", out, mcp.lastName, mcp.lastArgs)
	}

	// Grant allow on child, but parent has default "ask" -> parent intersection keeps "ask".
	if err := store.SetToolGrants(ctx, childID, []db.AgentToolGrant{
		{ToolName: "mcp__demo__echo", Mode: ModeAllow},
	}); err != nil {
		t.Fatalf("SetToolGrants allow: %v", err)
	}
	mode, err := reg.EffectiveMode(ctx, childID, parentID, "mcp__demo__echo")
	if err != nil || mode != ModeAsk {
		t.Fatalf("expected intersected mode ask, got %q (err=%v)", mode, err)
	}
	// Without parent, child's allow executes directly.
	out, err = reg.Invoke(ctx, ExecContext{AgentID: childID}, "mcp__demo__echo", json.RawMessage(`{"text":"direct"}`))
	if err != nil || mcp.lastArgs["text"] != "direct" {
		t.Fatalf("direct allow mcp__demo__echo failed: out=%q err=%v args=%+v", out, err, mcp.lastArgs)
	}
}

func TestHandleToolLoadPartialUnknownReturnsWarning(t *testing.T) {
	all := sampleToolDefs()
	loaded := map[string]bool{}

	out, err := HandleToolLoad(all, loaded, json.RawMessage(`{"names":["file_read","missing_tool"]}`))
	if err != nil {
		t.Fatalf("HandleToolLoad partial: %v", err)
	}
	if !loaded["file_read"] {
		t.Fatalf("expected valid tool file_read to be marked loaded")
	}
	var resp struct {
		Tools   []llm.ToolDef `json:"tools"`
		Warning string        `json:"warning"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("unmarshal partial response: %v (raw=%s)", err, out)
	}
	if len(resp.Tools) != 1 || resp.Tools[0].Name != "file_read" {
		t.Fatalf("unexpected tools in partial response: %+v", resp.Tools)
	}
	if !strings.Contains(resp.Warning, "missing_tool") {
		t.Fatalf("expected warning mentioning missing_tool, got %q", resp.Warning)
	}
}
