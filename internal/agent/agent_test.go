package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/sandbox"
	"github.com/ericcao/kestrel/internal/tools"
)

type mockProvider struct {
	name    string
	isLocal bool

	mu    sync.Mutex
	calls []llm.ChatRequest
	fn    func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error)
}

func (m *mockProvider) Name() string  { return m.name }
func (m *mockProvider) IsLocal() bool { return m.isLocal }
func (m *mockProvider) ListModels(ctx context.Context) ([]string, error) {
	return []string{"mock-model"}, nil
}
func (m *mockProvider) StreamChat(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
	m.mu.Lock()
	m.calls = append(m.calls, req)
	m.mu.Unlock()
	return m.fn(ctx, req, onEvent)
}
func (m *mockProvider) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

type mockSandbox struct {
	mu   sync.Mutex
	reqs []sandbox.ExecRequest
}

func (s *mockSandbox) Available(ctx context.Context) bool { return true }
func (s *mockSandbox) Exec(ctx context.Context, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	return &sandbox.ExecResult{
		Stdout:   "sandbox-ok: " + req.Command,
		ExitCode: 0,
	}, nil
}

func newTestEnv(t *testing.T, prov *mockProvider, sb sandbox.Runner) (*db.Store, *memory.Engine, *Engine, string) {
	t.Helper()
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	memEng, err := memory.NewEngine(store, nil)
	if err != nil {
		t.Fatalf("memory.NewEngine: %v", err)
	}

	router := llm.NewRouter("", "", "", "")
	if prov != nil {
		router.Register(prov)
	}

	reg := tools.NewRegistry(store, sb, NewMemoryAdapter(memEng))
	eng := NewEngine(store, router, memEng, reg)

	projDir := t.TempDir()
	return store, memEng, eng, projDir
}

func TestBuildSystemPrompt(t *testing.T) {
	prov := &mockProvider{name: "ollama", isLocal: true}
	store, memEng, _, projDir := newTestEnv(t, prov, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}
	if err := store.UpsertAgentSkill(ctx, &db.AgentSkill{
		AgentID:     ag.ID,
		Name:        "go-testing",
		Description: "Run Go unit tests cleanly.",
		Body:        "Use go test -race ./...",
		ContentHash: "abc123",
	}); err != nil {
		t.Fatalf("UpsertAgentSkill: %v", err)
	}

	proj := &db.Project{
		Name:      "TestProj",
		Slug:      "testproj",
		RootPath:  projDir,
		LocalOnly: true,
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if err := store.UpsertPinnedFact(ctx, &db.PinnedFact{
		ScopeKind: "global",
		Content:   "Always prefer simple Go stdlib.",
	}); err != nil {
		t.Fatalf("UpsertPinnedFact global: %v", err)
	}
	if err := store.UpsertPinnedFact(ctx, &db.PinnedFact{
		ScopeKind: "project",
		ScopeKey:  proj.ID,
		Content:   "Secret local project fact.",
	}); err != nil {
		t.Fatalf("UpsertPinnedFact project: %v", err)
	}
	if _, err := memEng.Save(ctx, memory.SaveRequest{
		DrawerKind: "project",
		DrawerKey:  proj.ID,
		Content:    "Database uses SQLite WAL mode.",
		Source:     "owner",
	}); err != nil {
		t.Fatalf("memEng.Save: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "README.md"), []byte("# Architecture\n\nKestrel uses SQLite WAL mode and local embeddings.\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	if _, err := memEng.IndexProjectDocs(ctx, proj.ID); err != nil {
		t.Fatalf("IndexProjectDocs: %v", err)
	}

	// Local model sees project facts, recalled memories, and project doc chunks.
	promptLocal, recalledLocal, err := BuildSystemPrompt(ctx, store, memEng, ag, proj.ID, "", true, "SQLite WAL")
	if err != nil {
		t.Fatalf("BuildSystemPrompt local: %v", err)
	}
	if !strings.Contains(promptLocal, "Core Safety & Workspace Rules") {
		t.Fatalf("missing core safety rules")
	}
	if !strings.Contains(promptLocal, "guide_read") || !strings.Contains(promptLocal, "go-testing") {
		t.Fatalf("missing skill index")
	}
	if !strings.Contains(promptLocal, "<memory-data>") || !strings.Contains(promptLocal, "Secret local project fact.") {
		t.Fatalf("missing local project fact in <memory-data>")
	}
	if !strings.Contains(promptLocal, "### Project Documents") || !strings.Contains(promptLocal, "[README.md | Architecture]") {
		t.Fatalf("missing project document chunks in <memory-data>, got:\n%s", promptLocal)
	}
	if len(recalledLocal) == 0 {
		t.Fatalf("expected recalled memories for local model")
	}

	// Cloud model (!isLocal) must NOT see local_only project facts, memories, or doc chunks.
	promptCloud, recalledCloud, err := BuildSystemPrompt(ctx, store, memEng, ag, proj.ID, "", false, "SQLite WAL")
	if err != nil {
		t.Fatalf("BuildSystemPrompt cloud: %v", err)
	}
	if strings.Contains(promptCloud, "Secret local project fact.") {
		t.Fatalf("cloud prompt leaked local-only project fact")
	}
	if strings.Contains(promptCloud, "### Project Documents") {
		t.Fatalf("cloud prompt leaked local-only project doc chunks")
	}
	if !strings.Contains(promptCloud, "Always prefer simple Go stdlib.") {
		t.Fatalf("cloud prompt missing global pinned fact")
	}
	if len(recalledCloud) != 0 {
		t.Fatalf("expected 0 recalled local-only memories for cloud model, got %d", len(recalledCloud))
	}
}

func TestRunChatTurn_ToolCallAndApproval(t *testing.T) {
	var step int
	prov := &mockProvider{
		name:    "ollama",
		isLocal: true,
	}
	prov.fn = func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
		step++
		switch step {
		case 1:
			return &llm.ChatResponse{
				ToolCalls: []llm.ToolCall{{
					ID:        "call-1",
					Name:      "file_read",
					Arguments: json.RawMessage(`{"path":"hello.txt"}`),
				}},
			}, nil
		case 2:
			onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "File says: "})
			onEvent(llm.StreamEvent{Type: llm.EventDelta, Delta: "world"})
			return &llm.ChatResponse{Content: "File says: world"}, nil
		case 3:
			return &llm.ChatResponse{
				ToolCalls: []llm.ToolCall{{
					ID:        "call-2",
					Name:      "shell_exec",
					Arguments: json.RawMessage(`{"command":"echo hi"}`),
				}},
			}, nil
		default:
			return &llm.ChatResponse{Content: "unexpected"}, nil
		}
	}

	sb := &mockSandbox{}
	store, _, eng, projDir := newTestEnv(t, prov, sb)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(projDir, "hello.txt"), []byte("world"), 0o644); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}

	proj := &db.Project{Name: "ChatProj", Slug: "chatproj", RootPath: projDir}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	sess := &db.ChatSession{Title: "Test", AgentID: "default", ProjectID: proj.ID}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	var events []ChatEvent
	if err := eng.RunChatTurn(ctx, sess.ID, "read hello.txt", func(e ChatEvent) {
		events = append(events, e)
	}); err != nil {
		t.Fatalf("RunChatTurn 1: %v", err)
	}

	var sawDelta, sawToolResult, sawDone bool
	for _, e := range events {
		switch e.Type {
		case "delta":
			sawDelta = true
		case "tool_result":
			sawToolResult = true
		case "done":
			sawDone = true
		}
	}
	if !sawDelta || !sawToolResult || !sawDone {
		t.Fatalf("expected delta, tool_result, done events; got %+v", events)
	}

	// Turn 2: run_command requires approval ("ask").
	events = nil
	if err := eng.RunChatTurn(ctx, sess.ID, "run echo", func(e ChatEvent) {
		events = append(events, e)
	}); err != nil {
		t.Fatalf("RunChatTurn 2: %v", err)
	}

	var apprID string
	for _, e := range events {
		if e.Type == "approval_required" {
			if a, ok := e.Data["approval"].(*db.ToolApproval); ok && a != nil {
				apprID = a.ID
			}
		}
	}
	if apprID == "" {
		t.Fatalf("expected approval_required event, got %+v", events)
	}

	if err := store.DecideApproval(ctx, apprID, "approved"); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}

	out, err := eng.ExecuteApprovedChatTool(ctx, apprID)
	if err != nil {
		t.Fatalf("ExecuteApprovedChatTool: %v", err)
	}
	if !strings.Contains(out, "sandbox-ok: echo hi") {
		t.Fatalf("unexpected tool output: %q", out)
	}

	msgs, err := store.ListMessages(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	last := msgs[len(msgs)-1]
	if last.Role != "tool" || last.ToolCallID != "call-2" {
		t.Fatalf("expected last message to be tool result for call-2, got %+v", last)
	}
}

func TestWorkerPool_DurableRunApprovalPauseResumeAndStepReplay(t *testing.T) {
	var mu sync.Mutex
	llmCalls := 0
	prov := &mockProvider{
		name:    "ollama",
		isLocal: true,
	}
	prov.fn = func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
		if len(req.Messages) > 0 && strings.Contains(req.Messages[0].Content, "Stale") {
			return &llm.ChatResponse{Content: "Stale recovered."}, nil
		}

		mu.Lock()
		llmCalls++
		callNum := llmCalls
		mu.Unlock()

		if callNum == 1 {
			return &llm.ChatResponse{
				ToolCalls: []llm.ToolCall{{
					ID:        "task-call-1",
					Name:      "shell_exec",
					Arguments: json.RawMessage(`{"command":"go test ./..."}`),
				}},
			}, nil
		}
		// Second LLM call happens after approval & resume, with replayed tool result in req.Messages.
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == llm.RoleTool && m.ToolCallID == "task-call-1" && strings.Contains(m.Content, "sandbox-ok: go test ./...") {
				hasToolResult = true
			}
		}
		if !hasToolResult {
			t.Errorf("expected replayed tool result in LLM messages on resume")
		}
		return &llm.ChatResponse{Content: "All tests passed."}, nil
	}

	sb := &mockSandbox{}
	store, _, eng, projDir := newTestEnv(t, prov, sb)
	ctx := context.Background()

	proj := &db.Project{Name: "WorkerProj", Slug: "workerproj", RootPath: projDir}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	task := &db.Task{
		ProjectID:   proj.ID,
		AgentID:     "default",
		Title:       "Run suite",
		Description: "Execute unit tests",
		Status:      "todo",
	}
	if err := store.CreateTask(ctx, task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	run := &db.TaskRun{
		TaskID:  task.ID,
		AgentID: "default",
		Status:  "queued",
	}
	if err := store.CreateTaskRun(ctx, run); err != nil {
		t.Fatalf("CreateTaskRun: %v", err)
	}

	// Also insert a stale running run to verify RecoverStaleRuns on Start.
	staleTask := &db.Task{ProjectID: proj.ID, AgentID: "default", Title: "Stale", Status: "in_progress"}
	if err := store.CreateTask(ctx, staleTask); err != nil {
		t.Fatalf("CreateTask stale: %v", err)
	}
	staleRun := &db.TaskRun{
		TaskID:         staleTask.ID,
		AgentID:        "default",
		Status:         "running",
		LeaseOwner:     "dead-worker",
		LeaseExpiresAt: time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339Nano),
	}
	if err := store.CreateTaskRun(ctx, staleRun); err != nil {
		t.Fatalf("CreateTaskRun stale: %v", err)
	}

	ch, unsub := eng.Broker().Subscribe(run.ID)
	defer unsub()

	pool := NewWorkerPool(eng, 1)
	pool.Start(ctx)
	defer pool.Stop()

	// Wait for approval_required event.
	var apprID string
	deadline := time.After(5 * time.Second)
	for apprID == "" {
		select {
		case evt := <-ch:
			if evt.Type == "approval_required" {
				if a, ok := evt.Data["approval"].(*db.ToolApproval); ok && a != nil {
					apprID = a.ID
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for approval_required")
		}
	}

	gotRun, err := store.GetTaskRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetTaskRun: %v", err)
	}
	if gotRun.Status != "waiting_approval" {
		t.Fatalf("expected waiting_approval, got %q", gotRun.Status)
	}

	if err := store.DecideApproval(ctx, apprID, "approved"); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}
	if err := pool.ResumeRun(ctx, run.ID); err != nil {
		t.Fatalf("ResumeRun: %v", err)
	}

	// Wait for done event.
	var doneEvt *ChatEvent
	deadline = time.After(5 * time.Second)
	for doneEvt == nil {
		select {
		case evt := <-ch:
			if evt.Type == "done" {
				e := evt
				doneEvt = &e
			} else if evt.Type == "error" {
				t.Fatalf("unexpected error event: %+v", evt.Data)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for done")
		}
	}

	gotRun, err = store.GetTaskRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetTaskRun after done: %v", err)
	}
	if gotRun.Status != "completed" || gotRun.ResultText != "All tests passed." {
		t.Fatalf("unexpected completed run: %+v", gotRun)
	}

	gotTask, err := store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if gotTask.Status != "done" {
		t.Fatalf("expected task status done, got %q", gotTask.Status)
	}

	steps, err := store.ListTaskRunSteps(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListTaskRunSteps: %v", err)
	}
	if len(steps) != 3 {
		t.Fatalf("expected 3 steps (model, tool, model), got %d", len(steps))
	}

	handoffs, err := store.ListHandoffs(ctx, "task", task.ID)
	if err != nil {
		t.Fatalf("ListHandoffs: %v", err)
	}
	if len(handoffs) == 0 {
		t.Fatalf("expected task handoff to be created")
	}

	// Verify stale run was recovered and completed too.
	deadline = time.After(5 * time.Second)
	for {
		sr, err := store.GetTaskRun(ctx, staleRun.ID)
		if err == nil && sr.Status == "completed" {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for stale run recovery")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestRunChatTurn_OnDemandToolLoadImagesAndCancel(t *testing.T) {
	var step int
	prov := &mockProvider{
		name:    "ollama",
		isLocal: true,
	}
	prov.fn = func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
		step++
		switch step {
		case 1:
			if !strings.Contains(req.SystemPrompt, "## On-Demand Tools") {
				t.Errorf("expected On-Demand Tools index in system prompt")
			}
			hasToolLoad := false
			hasFileRead := false
			for _, td := range req.Tools {
				if td.Name == tools.ToolLoadName {
					hasToolLoad = true
				}
				if td.Name == "file_read" {
					hasFileRead = true
				}
			}
			if !hasToolLoad || hasFileRead {
				t.Errorf("expected tool_load=true and file_read=false initially, got tool_load=%v file_read=%v", hasToolLoad, hasFileRead)
			}
			lastMsg := req.Messages[len(req.Messages)-1]
			if len(lastMsg.Images) != 1 || lastMsg.Images[0] != "img-base64-data" {
				t.Errorf("expected 1 image on final user message, got %+v", lastMsg.Images)
			}
			return &llm.ChatResponse{
				ToolCalls: []llm.ToolCall{{
					ID:        "load-1",
					Name:      tools.ToolLoadName,
					Arguments: json.RawMessage(`{"name":"file_read"}`),
				}},
			}, nil
		case 2:
			hasFileRead := false
			for _, td := range req.Tools {
				if td.Name == "file_read" {
					hasFileRead = true
				}
			}
			if !hasFileRead {
				t.Errorf("expected file_read to appear in req.Tools after tool_load")
			}
			return &llm.ChatResponse{Content: "Loaded file_read."}, nil
		default:
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}

	store, _, eng, projDir := newTestEnv(t, prov, &mockSandbox{})
	ctx := context.Background()

	proj := &db.Project{Name: "OnDemandProj", Slug: "ondemandproj", RootPath: projDir}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	sess := &db.ChatSession{Title: "OnDemand", AgentID: "default", ProjectID: proj.ID}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := eng.RunChatTurnWithImages(ctx, sess.ID, "inspect image", []string{"img-base64-data"}, nil); err != nil {
		t.Fatalf("RunChatTurnWithImages: %v", err)
	}

	msgs, err := store.ListMessages(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if !strings.Contains(msgs[0].MetadataJSON, `"image_count":1`) {
		t.Errorf("expected image_count in metadata_json, got %s", msgs[0].MetadataJSON)
	}

	// Verify clean cancellation mid-stream without emitting an error event.
	cancelCtx, cancel := context.WithCancel(ctx)
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	var cancelEvents []ChatEvent
	if err := eng.RunChatTurnWithImages(cancelCtx, sess.ID, "cancelled turn", nil, func(e ChatEvent) {
		cancelEvents = append(cancelEvents, e)
	}); err != nil {
		t.Fatalf("expected nil error on cancelled context, got %v", err)
	}
	for _, ev := range cancelEvents {
		if ev.Type == "error" {
			t.Fatalf("unexpected error event on cancelled context: %+v", ev)
		}
	}
}
