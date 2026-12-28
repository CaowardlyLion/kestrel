package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func TestSyncTasksFile_TwoWaySyncAndValidation(t *testing.T) {
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	projRoot := t.TempDir()
	proj := &db.Project{Name: "SyncProj", Slug: "sync-proj", RootPath: projRoot}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// Validation: empty projectRoot rejected.
	if _, err := SyncTasksFile(ctx, store, proj.ID, ""); err == nil {
		t.Fatalf("expected error for empty projectRoot")
	}

	// Seed DB tasks: one todo, one already done.
	tOpen := &db.Task{ProjectID: proj.ID, Title: "Write docs", Status: "todo"}
	tDone := &db.Task{ProjectID: proj.ID, Title: "Init repo", Status: "done"}
	if err := store.CreateTask(ctx, tOpen); err != nil {
		t.Fatalf("CreateTask tOpen: %v", err)
	}
	if err := store.CreateTask(ctx, tDone); err != nil {
		t.Fatalf("CreateTask tDone: %v", err)
	}

	// First sync when .kestrel/tasks.md does not exist yet: exports both tasks.
	rep1, err := SyncTasksFile(ctx, store, proj.ID, projRoot)
	if err != nil {
		t.Fatalf("SyncTasksFile initial: %v", err)
	}
	wantPath := filepath.Join(projRoot, ".kestrel", "tasks.md")
	if rep1.FilePath != wantPath {
		t.Fatalf("FilePath: got %q, want %q", rep1.FilePath, wantPath)
	}
	if rep1.Exported != 2 || rep1.Imported != 0 || rep1.Updated != 0 {
		t.Fatalf("unexpected initial report: %+v", rep1)
	}

	content1, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("ReadFile tasks.md: %v", err)
	}
	s1 := string(content1)
	if !strings.Contains(s1, "## Open\n") || !strings.Contains(s1, "## Done\n") {
		t.Fatalf("expected Open and Done sections:\n%s", s1)
	}
	if !strings.Contains(s1, "- [ ] "+tOpen.Code+": Write docs <!-- kestrel:t="+tOpen.ID+" -->") {
		t.Fatalf("expected open task line in:\n%s", s1)
	}
	if !strings.Contains(s1, "- [x] "+tDone.Code+": Init repo <!-- kestrel:t="+tDone.ID+" -->") {
		t.Fatalf("expected done task line in:\n%s", s1)
	}

	// Simulate user editing .kestrel/tasks.md:
	// 1. Check off tOpen ([x] with marker)
	// 2. Add two new unmarked tasks (one todo, one done)
	// 3. Include an empty unmarked line (should be ignored) and an unknown marker (should not crash or import)
	edited := strings.Join([]string{
		"## Open",
		"- [x] " + tOpen.Code + ": Write docs <!-- kestrel:t=" + tOpen.ID + " -->",
		"- [ ] Add integration tests",
		"- [ ]   ",
		"- [x] Unknown marker task <!-- kestrel:t=nonexistent-id -->",
		"",
		"## Done",
		"- [x] " + tDone.Code + ": Init repo <!-- kestrel:t=" + tDone.ID + " -->",
		"- [x] Configure CI",
		"",
	}, "\n")
	if err := os.WriteFile(wantPath, []byte(edited), 0o644); err != nil {
		t.Fatalf("WriteFile edited tasks.md: %v", err)
	}

	rep2, err := SyncTasksFile(ctx, store, proj.ID, projRoot)
	if err != nil {
		t.Fatalf("SyncTasksFile second: %v", err)
	}
	if rep2.Imported != 2 || rep2.Updated != 1 || rep2.Exported != 4 {
		t.Fatalf("unexpected second report: %+v", rep2)
	}

	// Verify tOpen is now done in DB.
	gotOpen, err := store.GetTask(ctx, tOpen.ID)
	if err != nil {
		t.Fatalf("GetTask tOpen: %v", err)
	}
	if gotOpen.Status != "done" {
		t.Fatalf("expected tOpen status=done, got %q", gotOpen.Status)
	}

	// Verify imported tasks exist in DB with expected statuses.
	all, err := store.ListTasks(ctx, proj.ID, "")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("expected 4 tasks in DB, got %d", len(all))
	}
	statusByTitle := map[string]string{}
	for _, task := range all {
		statusByTitle[task.Title] = task.Status
	}
	if statusByTitle["Add integration tests"] != "todo" {
		t.Fatalf("expected imported todo task, got %q", statusByTitle["Add integration tests"])
	}
	if statusByTitle["Configure CI"] != "done" {
		t.Fatalf("expected imported done task, got %q", statusByTitle["Configure CI"])
	}

	// Verify re-rendered file has moved tOpen under ## Done and assigned markers to imported tasks.
	content2, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("ReadFile tasks.md after second sync: %v", err)
	}
	s2 := string(content2)
	doneIdx := strings.Index(s2, "## Done")
	openLineIdx := strings.Index(s2, "Write docs <!-- kestrel:t="+tOpen.ID+" -->")
	if doneIdx < 0 || openLineIdx < doneIdx {
		t.Fatalf("expected Write docs to be rendered under ## Done:\n%s", s2)
	}
	if !strings.Contains(s2, "Add integration tests <!-- kestrel:t=") {
		t.Fatalf("expected imported task to have marker in re-rendered file:\n%s", s2)
	}
}
