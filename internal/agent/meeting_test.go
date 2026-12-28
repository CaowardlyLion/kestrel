package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
)

func newMeetingTestEnv(t *testing.T, prov *mockProvider) (*db.Store, *MeetingService) {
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

	svc := NewMeetingService(store, router, memEng)
	return store, svc
}

func TestMeetingServiceCRUD(t *testing.T) {
	store, svc := newMeetingTestEnv(t, nil)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "   ", "topic", "", nil); err == nil {
		t.Fatal("expected error for empty meeting title")
	}

	proj := &db.Project{Name: "Proj1", Slug: "proj-1", RootPath: t.TempDir()}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	m1, err := svc.Create(ctx, "Architecture Sync", "Storage layer", proj.ID, []string{"a1", "a2"})
	if err != nil {
		t.Fatalf("Create m1: %v", err)
	}
	if m1.ID == "" || m1.Status != "open" {
		t.Fatalf("unexpected created meeting: %+v", m1)
	}

	m2, err := svc.Create(ctx, "Security Review", "Auth", "", nil)
	if err != nil {
		t.Fatalf("Create m2: %v", err)
	}

	got, err := svc.Get(ctx, m1.ID)
	if err != nil {
		t.Fatalf("Get m1: %v", err)
	}
	if got.Title != "Architecture Sync" || len(got.ParticipantIDs) != 2 {
		t.Fatalf("unexpected Get result: %+v", got)
	}

	list, err := svc.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 meetings, got %d", len(list))
	}

	if err := svc.Delete(ctx, m2.ID); err != nil {
		t.Fatalf("Delete m2: %v", err)
	}
	if _, err := svc.Get(ctx, m2.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := svc.Delete(ctx, "missing-id"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound deleting missing meeting, got %v", err)
	}
}

func TestMeetingServiceRunRoundAndPromoteDecision(t *testing.T) {
	var callIdx int
	prov := &mockProvider{
		name:    "mock-meeting",
		isLocal: true,
		fn: func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
			callIdx++
			transcript := req.Messages[0].Content
			if callIdx == 1 {
				if !strings.Contains(req.SystemPrompt, "Pragmatic systems architect") {
					t.Errorf("expected agent 1 personality in system prompt, got:\n%s", req.SystemPrompt)
				}
				if !strings.Contains(transcript, "How should we design storage?") {
					t.Errorf("expected user prompt in transcript, got:\n%s", transcript)
				}
				return &llm.ChatResponse{
					Content: "We should use SQLite with WAL mode for concurrency.\nDECISION: Enable WAL mode in db.Open",
				}, nil
			}
			if !strings.Contains(req.SystemPrompt, "Strict security reviewer") {
				t.Errorf("expected agent 2 personality in system prompt, got:\n%s", req.SystemPrompt)
			}
			if !strings.Contains(transcript, "Enable WAL mode in db.Open") {
				t.Errorf("expected agent 1 message in agent 2 transcript, got:\n%s", transcript)
			}
			return &llm.ChatResponse{
				Content: "Agreed, and validate all inputs.\n- [decision] Add strict input validation",
			}, nil
		},
	}

	store, svc := newMeetingTestEnv(t, prov)
	ctx := context.Background()

	proj := &db.Project{
		Name:     "Kestrel",
		Slug:     "kestrel",
		RootPath: t.TempDir(),
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	ag1 := &db.Agent{
		ID:          "agent-arch",
		Name:        "Architect",
		Role:        "architect",
		Personality: "Pragmatic systems architect",
		Provider:    "mock-meeting",
		Model:       "mock-model",
	}
	ag2 := &db.Agent{
		ID:          "agent-sec",
		Name:        "Security",
		Role:        "reviewer",
		Personality: "Strict security reviewer",
		Provider:    "mock-meeting",
		Model:       "mock-model",
	}
	if err := store.CreateAgent(ctx, ag1); err != nil {
		t.Fatalf("CreateAgent ag1: %v", err)
	}
	if err := store.CreateAgent(ctx, ag2); err != nil {
		t.Fatalf("CreateAgent ag2: %v", err)
	}

	meeting, err := svc.Create(ctx, "Storage Design", "SQLite concurrency and safety", proj.ID, []string{ag1.ID, ag2.ID})
	if err != nil {
		t.Fatalf("Create meeting: %v", err)
	}

	updated, err := svc.RunRound(ctx, meeting.ID, "How should we design storage?")
	if err != nil {
		t.Fatalf("RunRound: %v", err)
	}
	if prov.CallCount() != 2 {
		t.Fatalf("expected 2 LLM calls, got %d", prov.CallCount())
	}

	if len(updated.Messages) != 3 {
		t.Fatalf("expected 3 messages (user + 2 agents), got %d", len(updated.Messages))
	}
	if updated.Messages[0].SpeakerType != "user" || updated.Messages[1].AgentID != ag1.ID || updated.Messages[2].AgentID != ag2.ID {
		t.Fatalf("unexpected message order/speakers: %+v", updated.Messages)
	}

	if len(updated.Decisions) != 2 {
		t.Fatalf("expected 2 extracted decisions, got %d: %+v", len(updated.Decisions), updated.Decisions)
	}
	if updated.Decisions[0].Text != "Enable WAL mode in db.Open" || updated.Decisions[0].Status != "open" {
		t.Fatalf("unexpected decision 0: %+v", updated.Decisions[0])
	}
	if updated.Decisions[1].Text != "Add strict input validation" || updated.Decisions[1].Status != "open" {
		t.Fatalf("unexpected decision 1: %+v", updated.Decisions[1])
	}

	// Promote first decision to a task on the board.
	task, err := svc.PromoteDecisionToTask(ctx, meeting.ID, updated.Decisions[0].ID, ag1.ID)
	if err != nil {
		t.Fatalf("PromoteDecisionToTask: %v", err)
	}
	if task.ID == "" || task.Code == "" {
		t.Fatalf("expected generated task ID and code, got %+v", task)
	}
	if task.Title != "Enable WAL mode in db.Open" || task.ProjectID != proj.ID || task.AgentID != ag1.ID {
		t.Fatalf("unexpected promoted task fields: %+v", task)
	}

	storedTask, err := store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if storedTask.Title != task.Title {
		t.Fatalf("stored task mismatch: %+v", storedTask)
	}

	reloaded, err := svc.Get(ctx, meeting.ID)
	if err != nil {
		t.Fatalf("Get meeting after promote: %v", err)
	}
	if reloaded.Decisions[0].TaskID != task.ID || reloaded.Decisions[0].Status != "promoted" {
		t.Fatalf("expected decision 0 linked to task %s, got %+v", task.ID, reloaded.Decisions[0])
	}

	// Promoting the same decision again should fail.
	if _, err := svc.PromoteDecisionToTask(ctx, meeting.ID, updated.Decisions[0].ID, ag1.ID); err == nil {
		t.Fatal("expected error promoting already-promoted decision")
	}
}
