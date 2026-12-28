package scheduler

import (
	"context"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func TestScheduler_ReloadAndEnqueue(t *testing.T) {
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()

	enabledTask := &db.Task{
		AgentID:     "default",
		Title:       "Hourly check",
		Status:      "todo",
		CronExpr:    "0 * * * *",
		CronEnabled: true,
	}
	if err := store.CreateTask(ctx, enabledTask); err != nil {
		t.Fatalf("CreateTask enabled: %v", err)
	}

	disabledTask := &db.Task{
		AgentID:     "default",
		Title:       "Disabled check",
		Status:      "todo",
		CronExpr:    "0 * * * *",
		CronEnabled: false,
	}
	if err := store.CreateTask(ctx, disabledTask); err != nil {
		t.Fatalf("CreateTask disabled: %v", err)
	}

	sched := New(store)
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sched.Stop()

	if len(sched.entryIDs) != 1 {
		t.Fatalf("expected 1 scheduled entry, got %d", len(sched.entryIDs))
	}

	// Trigger enqueue directly and verify deduplication when a run is already queued.
	sched.enqueueTask(enabledTask.ID)
	sched.enqueueTask(enabledTask.ID)

	runs, err := store.ListTaskRuns(ctx, enabledTask.ID)
	if err != nil {
		t.Fatalf("ListTaskRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 queued run (no duplicate), got %d", len(runs))
	}
	if runs[0].Status != "queued" {
		t.Fatalf("expected queued status, got %q", runs[0].Status)
	}

	// Enable the second task and reload.
	disabledTask.CronEnabled = true
	if err := store.UpdateTask(ctx, disabledTask); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if err := sched.Reload(ctx); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(sched.entryIDs) != 2 {
		t.Fatalf("expected 2 scheduled entries after reload, got %d", len(sched.entryIDs))
	}
}
