package workflows

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type mockPromptRunner struct {
	mu      sync.Mutex
	prompts []string
	fn      func(ctx context.Context, agentID, prompt string) (string, error)
}

func (m *mockPromptRunner) RunPrompt(ctx context.Context, agentID, prompt string) (string, error) {
	m.mu.Lock()
	m.prompts = append(m.prompts, fmt.Sprintf("%s:%s", agentID, prompt))
	m.mu.Unlock()
	return m.fn(ctx, agentID, prompt)
}

func TestWorkflowDAGPromptAndConditionBranching(t *testing.T) {
	runner := &mockPromptRunner{
		fn: func(ctx context.Context, agentID, prompt string) (string, error) {
			if strings.Contains(prompt, "Summarize") {
				return "READY: summary of Go", nil
			}
			return "Executed: " + prompt, nil
		},
	}

	eng := NewEngine(nil, runner)
	ctx := context.Background()

	wf := Workflow{
		ID:      "wf-branch",
		Name:    "Branching Flow",
		Enabled: true,
		Nodes: []Node{
			{ID: "draft", Kind: NodePrompt, AgentID: "writer", Prompt: "Summarize {{input.topic}}"},
			{ID: "check", Kind: NodeCondition, Expr: "{{draft.output}} contains READY"},
			{ID: "publish", Kind: NodePrompt, AgentID: "publisher", Prompt: "Publish: {{draft.output}}"},
			{ID: "fallback", Kind: NodePrompt, AgentID: "writer", Prompt: "Retry: {{draft.output}}"},
		},
		Edges: []Edge{
			{From: "draft", To: "check"},
			{From: "check", To: "publish", Condition: "true"},
			{From: "check", To: "fallback", Condition: "false"},
		},
	}

	if err := eng.Register(ctx, wf); err != nil {
		t.Fatalf("Register: %v", err)
	}

	run, err := eng.Run(ctx, "wf-branch", map[string]any{"topic": "Go"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if run.Status != "completed" {
		t.Fatalf("run status = %q, want completed", run.Status)
	}
	if run.NodeResults["publish"].Status != "completed" {
		t.Errorf("publish status = %q, want completed", run.NodeResults["publish"].Status)
	}
	if run.NodeResults["fallback"].Status != "skipped" {
		t.Errorf("fallback status = %q, want skipped", run.NodeResults["fallback"].Status)
	}
	if !strings.Contains(run.Outputs["publish"], "Publish: READY: summary of Go") {
		t.Errorf("unexpected publish output: %q", run.Outputs["publish"])
	}
}

func TestWorkflowDelayAndContextCancel(t *testing.T) {
	runner := &mockPromptRunner{
		fn: func(ctx context.Context, agentID, prompt string) (string, error) {
			return "done", nil
		},
	}
	eng := NewEngine(nil, runner)
	ctx := context.Background()

	wf := Workflow{
		ID:      "wf-delay",
		Name:    "Delay Flow",
		Enabled: true,
		Nodes: []Node{
			{ID: "wait", Kind: NodeDelay, DelayMs: 15},
			{ID: "after", Kind: NodePrompt, AgentID: "a1", Prompt: "hi"},
		},
		Edges: []Edge{{From: "wait", To: "after"}},
	}
	if err := eng.Register(ctx, wf); err != nil {
		t.Fatalf("Register: %v", err)
	}

	run, err := eng.Run(ctx, "wf-delay", nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if run.NodeResults["wait"].Status != "completed" || run.NodeResults["after"].Status != "completed" {
		t.Fatalf("unexpected node results: %+v", run.NodeResults)
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	wfLong := Workflow{
		ID:      "wf-long-delay",
		Name:    "Long Delay",
		Enabled: true,
		Nodes: []Node{
			{ID: "wait", Kind: NodeDelay, DelayMs: 500},
		},
	}
	if err := eng.Register(ctx, wfLong); err != nil {
		t.Fatalf("Register long: %v", err)
	}
	if _, err := eng.Run(cancelCtx, "wf-long-delay", nil); err == nil {
		t.Fatal("expected context deadline exceeded error")
	}
}

func TestWorkflowCycleDetection(t *testing.T) {
	eng := NewEngine(nil, nil)
	err := eng.Register(context.Background(), Workflow{
		ID:   "wf-cycle",
		Name: "Cycle",
		Nodes: []Node{
			{ID: "a", Kind: NodeDelay, DelayMs: 1},
			{ID: "b", Kind: NodeDelay, DelayMs: 1},
		},
		Edges: []Edge{
			{From: "a", To: "b"},
			{From: "b", To: "a"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestWorkflowSQLitePersistence(t *testing.T) {
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer sqlDB.Close()

	runner := &mockPromptRunner{
		fn: func(ctx context.Context, agentID, prompt string) (string, error) {
			return "persisted-ok", nil
		},
	}
	ctx := context.Background()

	eng1 := NewEngine(sqlDB, runner)
	wf := Workflow{
		ID:      "wf-db",
		Name:    "DB Workflow",
		Enabled: true,
		Nodes: []Node{
			{ID: "n1", Kind: NodePrompt, AgentID: "default", Prompt: "hello"},
		},
	}
	if err := eng1.Register(ctx, wf); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// New Engine sharing the same SQLite DB should load the workflow from DB.
	eng2 := NewEngine(sqlDB, runner)
	run, err := eng2.Run(ctx, "wf-db", nil)
	if err != nil {
		t.Fatalf("Run from DB: %v", err)
	}
	if run.Outputs["n1"] != "persisted-ok" {
		t.Errorf("n1 output = %q, want persisted-ok", run.Outputs["n1"])
	}

	var runCount int
	if err := sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_runs WHERE workflow_id = ?`, "wf-db").Scan(&runCount); err != nil {
		t.Fatalf("query workflow_runs: %v", err)
	}
	if runCount != 1 {
		t.Fatalf("expected 1 persisted workflow_run, got %d", runCount)
	}

	// Delete should remove from both SQLite and in-memory map.
	if err := eng1.Delete(ctx, "wf-db"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := eng1.Get(ctx, "wf-db"); err == nil {
		t.Fatalf("expected error getting deleted workflow from eng1")
	}
	eng3 := NewEngine(sqlDB, runner)
	if _, err := eng3.Get(ctx, "wf-db"); err == nil {
		t.Fatalf("expected error getting deleted workflow from fresh eng3")
	}
}
