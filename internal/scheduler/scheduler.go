package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/robfig/cron/v3"
)

// Scheduler manages recurring cron-triggered task runs.
type Scheduler struct {
	store *db.Store
	cron  *cron.Cron

	mu       sync.Mutex
	entryIDs []cron.EntryID
	baseCtx  context.Context
}

// New creates a Scheduler backed by store.
func New(store *db.Store) *Scheduler {
	return &Scheduler{
		store:   store,
		cron:    cron.New(),
		baseCtx: context.Background(),
	}
}

// Start loads all enabled cron tasks and starts the underlying cron runner.
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	if ctx != nil {
		s.baseCtx = ctx
	}
	s.mu.Unlock()

	if err := s.Reload(ctx); err != nil {
		return err
	}
	s.cron.Start()
	return nil
}

// Stop halts the cron scheduler and waits for running jobs to finish.
func (s *Scheduler) Stop() {
	ctx := s.cron.Stop()
	<-ctx.Done()
}

// Reload refreshes scheduled cron entries from tasks where cron_enabled = 1 and cron_expr != "".
func (s *Scheduler) Reload(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	tasks, err := s.store.ListTasks(ctx, "", "")
	if err != nil {
		return fmt.Errorf("list tasks: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, id := range s.entryIDs {
		s.cron.Remove(id)
	}
	s.entryIDs = nil

	for _, t := range tasks {
		if !t.CronEnabled || strings.TrimSpace(t.CronExpr) == "" {
			continue
		}
		taskID := t.ID
		entryID, err := s.cron.AddFunc(t.CronExpr, func() {
			s.enqueueTask(taskID)
		})
		if err != nil {
			return fmt.Errorf("schedule task %s (%q): %w", t.Code, t.CronExpr, err)
		}
		s.entryIDs = append(s.entryIDs, entryID)
	}
	return nil
}

func (s *Scheduler) enqueueTask(taskID string) {
	s.mu.Lock()
	ctx := s.baseCtx
	s.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}

	t, err := s.store.GetTask(ctx, taskID)
	if err != nil || !t.CronEnabled {
		return
	}

	runs, err := s.store.ListTaskRuns(ctx, taskID)
	if err != nil {
		return
	}
	for _, r := range runs {
		if r.Status == "queued" || r.Status == "running" {
			return
		}
	}

	agentID := t.AgentID
	if agentID == "" {
		def, err := s.store.GetDefaultAgent(ctx)
		if err != nil || def == nil {
			return
		}
		agentID = def.ID
	}

	_ = s.store.CreateTaskRun(ctx, &db.TaskRun{
		TaskID:  t.ID,
		AgentID: agentID,
		Status:  "queued",
	})
}
