package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

type mockDocIndexer struct {
	chunksByProject map[string]int
	errByProject    map[string]error
	called          []string
}

func (m *mockDocIndexer) IndexProjectDocs(_ context.Context, projectID string) (int, error) {
	m.called = append(m.called, projectID)
	if err, ok := m.errByProject[projectID]; ok {
		return 0, err
	}
	return m.chunksByProject[projectID], nil
}

type mockRecallTester struct {
	passed int
	total  int
	calls  int
}

func (m *mockRecallTester) TestAnsweredQuestions(_ context.Context) (int, int) {
	m.calls++
	return m.passed, m.total
}

func TestNightRunner_RunNow(t *testing.T) {
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()

	p1 := &db.Project{Name: "Alpha", Slug: "alpha", RootPath: t.TempDir()}
	p2 := &db.Project{Name: "Beta", Slug: "beta", RootPath: ""}
	p3 := &db.Project{Name: "Gamma", Slug: "gamma", RootPath: t.TempDir()}
	for _, p := range []*db.Project{p1, p2, p3} {
		if err := store.CreateProject(ctx, p); err != nil {
			t.Fatalf("CreateProject %s: %v", p.Name, err)
		}
	}

	if err := store.CreateHandoff(ctx, &db.Handoff{
		ScopeKind: "project",
		ScopeID:   p1.ID,
		Source:    "claude-code",
		DoneJSON:  `["implemented schema"]`,
		NextJSON:  `["add unit tests"]`,
	}); err != nil {
		t.Fatalf("CreateHandoff: %v", err)
	}

	// Active memories: two duplicates for p1, one unique for p1, plus one deleted duplicate that should not count.
	for _, m := range []*db.Memory{
		{DrawerKind: "project", DrawerKey: p1.ID, TopicKey: "db", Content: "Use SQLite WAL mode for local state.", Importance: 8, Status: "active"},
		{DrawerKind: "project", DrawerKey: p1.ID, TopicKey: "db", Content: "  use sqlite wal mode for local state. ", Importance: 7, Status: "active"},
		{DrawerKind: "project", DrawerKey: p1.ID, TopicKey: "api", Content: "Serve HTTP API on localhost.", Importance: 6, Status: "active"},
		{DrawerKind: "project", DrawerKey: p1.ID, TopicKey: "api", Content: "Serve HTTP API on localhost.", Importance: 6, Status: "deleted"},
	} {
		if err := store.CreateMemory(ctx, m); err != nil {
			t.Fatalf("CreateMemory: %v", err)
		}
	}

	indexer := &mockDocIndexer{
		chunksByProject: map[string]int{p1.ID: 7},
		errByProject:    map[string]error{p3.ID: errors.New("disk read failed")},
	}

	runner := NewNightRunner(store, indexer)
	tester := &mockRecallTester{passed: 4, total: 5}
	runner.SetRecallTester(tester)
	if runner.LastReport() != nil {
		t.Fatalf("expected nil LastReport before first run")
	}

	rep, err := runner.RunNow(ctx)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	if rep.StartedAt == "" || rep.FinishedAt == "" {
		t.Fatalf("expected non-empty timestamps, got %+v", rep)
	}
	if rep.ProjectsIndexed != 1 {
		t.Fatalf("expected ProjectsIndexed=1, got %d", rep.ProjectsIndexed)
	}
	if rep.ChunksIndexed != 7 {
		t.Fatalf("expected ChunksIndexed=7, got %d", rep.ChunksIndexed)
	}
	if rep.SummariesWritten != 3 {
		t.Fatalf("expected SummariesWritten=3, got %d", rep.SummariesWritten)
	}
	if rep.DuplicateMemories != 1 {
		t.Fatalf("expected DuplicateMemories=1, got %d", rep.DuplicateMemories)
	}
	if rep.SelfTestsPassed != 4 || rep.SelfTestsTotal != 5 || tester.calls != 1 {
		t.Fatalf("expected self tests 4/5 (calls=1), got %d/%d (calls=%d)", rep.SelfTestsPassed, rep.SelfTestsTotal, tester.calls)
	}
	if len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "disk read failed") {
		t.Fatalf("expected 1 indexer error, got %v", rep.Errors)
	}
	if len(indexer.called) != 2 {
		t.Fatalf("expected indexer called for 2 projects with RootPath, got %d", len(indexer.called))
	}

	// Verify active memories were not deleted.
	active, err := store.ListMemories(ctx, "project", p1.ID, "active")
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if len(active) != 3 {
		t.Fatalf("expected 3 active memories untouched, got %d", len(active))
	}

	// Verify project_summaries row for p1 contains deterministic handoff and memory content.
	var summaryContent string
	err = store.DB().QueryRowContext(ctx,
		`SELECT summary FROM project_summaries WHERE project_id = ? LIMIT 1`, p1.ID,
	).Scan(&summaryContent)
	if err != nil {
		t.Fatalf("query project_summaries: %v", err)
	}
	if !strings.Contains(summaryContent, "implemented schema") || !strings.Contains(summaryContent, "Use SQLite WAL mode") {
		t.Fatalf("unexpected summary content:\n%s", summaryContent)
	}

	last := runner.LastReport()
	if last == nil || last.SummariesWritten != rep.SummariesWritten || last.DuplicateMemories != rep.DuplicateMemories {
		t.Fatalf("LastReport mismatch: %+v vs %+v", last, rep)
	}
}

func TestNightRunner_NilIndexerAndStartStop(t *testing.T) {
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runner := NewNightRunner(store, nil)
	rep, err := runner.RunNow(ctx)
	if err != nil {
		t.Fatalf("RunNow nil indexer: %v", err)
	}
	if rep.ProjectsIndexed != 0 || rep.SelfTestsPassed != 0 || rep.SelfTestsTotal != 0 || len(rep.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	if err := runner.StartDaily(ctx, "invalid cron"); err == nil {
		t.Fatalf("expected error for invalid cron expression")
	}
	if err := runner.StartDaily(ctx, ""); err != nil {
		t.Fatalf("StartDaily default cron: %v", err)
	}
	runner.Stop()
}
