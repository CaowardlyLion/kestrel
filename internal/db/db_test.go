package db

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "kestrel.db")
	key := bytes.Repeat([]byte{0x1a}, 32)
	s, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenIdempotentAndSeeded(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "kestrel.db")
	key := bytes.Repeat([]byte{0x2b}, 32)

	s1, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("first Open() error: %v", err)
	}
	ctx := context.Background()

	def, err := s1.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent() error: %v", err)
	}
	if def.ID != "default" || def.Name != "Kestrel" || def.Role != "Lead Assistant" {
		t.Errorf("unexpected default agent: %+v", def)
	}
	grants, err := s1.ListToolGrants(ctx, "default")
	if err != nil {
		t.Fatalf("ListToolGrants() error: %v", err)
	}
	if len(grants) == 0 {
		t.Fatal("expected seeded tool grants for default agent")
	}

	// Verify people drawer default privacy setting from 001_init.sql
	mps, err := s1.GetMemoryPlaceSetting(ctx, "people", "")
	if err != nil {
		t.Fatalf("GetMemoryPlaceSetting(people) error: %v", err)
	}
	if !mps.LocalOnly {
		t.Errorf("expected people drawer local_only=true")
	}

	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open must be idempotent
	s2, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("second Open() error: %v", err)
	}
	defer s2.Close()

	agents, err := s2.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 1 {
		t.Errorf("agents count = %d, want 1", len(agents))
	}
}

func TestSettingsEncryptionAndMasking(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if err := s.SetSetting(ctx, "theme", "dark", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "openai_api_key", "sk-secret-123", true); err != nil {
		t.Fatal(err)
	}

	// Verify raw DB value is encrypted (not plaintext)
	var raw string
	if err := s.DB().QueryRow(`SELECT value FROM settings WHERE key = 'openai_api_key'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "sk-secret-123" {
		t.Fatal("encrypted setting stored in plaintext")
	}

	got, err := s.GetSetting(ctx, "openai_api_key")
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "sk-secret-123" || !got.Encrypted {
		t.Errorf("GetSetting = %+v", got)
	}

	list, err := s.ListSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("ListSettings len = %d, want 2", len(list))
	}
	for _, st := range list {
		if st.Key == "openai_api_key" && st.Value != maskedSecretValue {
			t.Errorf("expected masked value, got %q", st.Value)
		}
		if st.Key == "theme" && st.Value != "dark" {
			t.Errorf("expected dark, got %q", st.Value)
		}
	}
}

func TestProjectsAgentsSkillsSessions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	p := &Project{Name: "Kestrel", Slug: "kestrel", RootPath: "/tmp/kestrel", SyncFiles: true}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	gotP, err := s.GetProject(ctx, p.ID)
	if err != nil || gotP.Name != "Kestrel" || !gotP.SyncFiles {
		t.Fatalf("GetProject = %+v, err=%v", gotP, err)
	}
	p.Description = "updated"
	if err := s.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}

	a := &Agent{Name: "Coder", Role: "Engineer", Provider: "anthropic", Model: "claude-sonnet-4-6", IsDefault: true}
	if err := s.CreateAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	def, err := s.GetDefaultAgent(ctx)
	if err != nil || def.ID != a.ID {
		t.Fatalf("GetDefaultAgent = %+v, err=%v", def, err)
	}

	sk := &AgentSkill{AgentID: a.ID, Name: "go-test", Description: "Run go tests", Body: "go test ./...", ContentHash: "abc123"}
	if err := s.UpsertAgentSkill(ctx, sk); err != nil {
		t.Fatal(err)
	}
	skills, err := s.ListAgentSkills(ctx, a.ID)
	if err != nil || len(skills) != 1 {
		t.Fatalf("ListAgentSkills = %+v, err=%v", skills, err)
	}
	if err := s.DeleteAgentSkill(ctx, a.ID, "go-test"); err != nil {
		t.Fatal(err)
	}

	cs := &ChatSession{Title: "Design", AgentID: a.ID, ProjectID: p.ID}
	if err := s.CreateSession(ctx, cs); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMessage(ctx, &ChatMessage{SessionID: cs.ID, Role: "user", Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.ListMessages(ctx, cs.ID)
	if err != nil || len(msgs) != 1 || msgs[0].Content != "hello" {
		t.Fatalf("ListMessages = %+v, err=%v", msgs, err)
	}

	if err := s.DeleteSession(ctx, cs.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAgent(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTasksRunsAndApprovals(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	t1 := &Task{Title: "Low priority", Priority: 3, AgentID: "default"}
	t2 := &Task{Title: "High priority", Priority: 1, AgentID: "default"}
	if err := s.CreateTask(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTask(ctx, t2); err != nil {
		t.Fatal(err)
	}
	if t1.Code != "T-1" || t2.Code != "T-2" {
		t.Fatalf("codes = %q, %q; want T-1, T-2", t1.Code, t2.Code)
	}

	r1 := &TaskRun{TaskID: t1.ID, AgentID: "default"}
	r2 := &TaskRun{TaskID: t2.ID, AgentID: "default"}
	if err := s.CreateTaskRun(ctx, r1); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTaskRun(ctx, r2); err != nil {
		t.Fatal(err)
	}

	// ClaimNextTaskRun should pick r2 first because t2 has priority 1
	claimed, err := s.ClaimNextTaskRun(ctx, "worker-1", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if claimed == nil || claimed.ID != r2.ID || claimed.Status != "running" {
		t.Fatalf("claimed = %+v, want %s", claimed, r2.ID)
	}

	if err := s.RenewTaskRunLease(ctx, r2.ID, "worker-1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTaskRunStep(ctx, &TaskRunStep{RunID: r2.ID, StepIndex: 0, Kind: "model", Name: "qwen3:8b", DurationMs: 42}); err != nil {
		t.Fatal(err)
	}
	steps, err := s.ListTaskRunSteps(ctx, r2.ID)
	if err != nil || len(steps) != 1 {
		t.Fatalf("ListTaskRunSteps = %+v, err=%v", steps, err)
	}

	// Simulate lease expiry and recover
	recovered, err := s.RecoverStaleRuns(ctx, time.Now().UTC().Add(5*time.Minute))
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverStaleRuns = %d, err=%v", recovered, err)
	}
	gotR2, err := s.GetTaskRun(ctx, r2.ID)
	if err != nil || gotR2.Status != "queued" {
		t.Fatalf("after recover: %+v, err=%v", gotR2, err)
	}

	if err := s.UpdateTaskRunStatus(ctx, r2.ID, "completed", "done", "", 2); err != nil {
		t.Fatal(err)
	}

	// Approvals
	ap := &ToolApproval{
		RunID:     r2.ID,
		AgentID:   "default",
		ToolName:  "run_command",
		ExpiresAt: time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	}
	if err := s.CreateApproval(ctx, ap); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideApproval(ctx, ap.ID, "approved"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkApprovalExecuted(ctx, ap.ID); err != nil {
		t.Fatal(err)
	}
	gotAp, err := s.GetApproval(ctx, ap.ID)
	if err != nil || gotAp.Status != "executed" {
		t.Fatalf("GetApproval = %+v, err=%v", gotAp, err)
	}
}

func TestMemoryAndRelatedTables(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	m := &Memory{
		DrawerKind: "owner",
		TopicKey:   "preferences",
		Content:    "Prefers Go over Python for CLI tools",
		Importance: 8,
	}
	if err := s.CreateMemory(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMemoryVersion(ctx, &MemoryVersion{MemoryID: m.ID, Version: 1, Content: m.Content}); err != nil {
		t.Fatal(err)
	}
	versions, err := s.ListMemoryVersions(ctx, m.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("ListMemoryVersions = %+v, err=%v", versions, err)
	}

	pf := &PinnedFact{ScopeKind: "global", Content: "Always run go test before commit"}
	if err := s.UpsertPinnedFact(ctx, pf); err != nil {
		t.Fatal(err)
	}
	facts, err := s.ListPinnedFacts(ctx, "global", "")
	if err != nil || len(facts) != 1 {
		t.Fatalf("ListPinnedFacts = %+v, err=%v", facts, err)
	}
	if err := s.DeletePinnedFact(ctx, pf.ID); err != nil {
		t.Fatal(err)
	}

	prop := &MemoryProposal{DrawerKind: "owner", Content: "Uses macOS"}
	if err := s.CreateMemoryProposal(ctx, prop); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideMemoryProposal(ctx, prop.ID, "approved"); err != nil {
		t.Fatal(err)
	}

	h := &Handoff{ScopeKind: "conversation", ScopeID: "sess-1", DoneJSON: `["init"]`}
	if err := s.CreateHandoff(ctx, h); err != nil {
		t.Fatal(err)
	}
	handoffs, err := s.ListHandoffs(ctx, "conversation", "sess-1")
	if err != nil || len(handoffs) != 1 {
		t.Fatalf("ListHandoffs = %+v, err=%v", handoffs, err)
	}

	p := &Project{Name: "CapProj", Slug: "cap-proj"}
	if err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	sc := &SessionCapability{
		TokenHash: "sha256:deadbeef",
		ProjectID: p.ID,
		ExpiresAt: time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	}
	if err := s.CreateSessionCapability(ctx, sc); err != nil {
		t.Fatal(err)
	}
	gotSC, err := s.GetSessionCapabilityByHash(ctx, "sha256:deadbeef")
	if err != nil || gotSC.ID != sc.ID {
		t.Fatalf("GetSessionCapabilityByHash = %+v, err=%v", gotSC, err)
	}
	if err := s.RevokeSessionCapability(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteMemory(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	gotM, err := s.GetMemory(ctx, m.ID)
	if err != nil || gotM.Status != "deleted" {
		t.Fatalf("GetMemory after delete = %+v, err=%v", gotM, err)
	}

	if err := s.DeleteProject(ctx, "nonexistent"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}
