package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

const defaultNightCronExpr = "0 3 * * *"

// ProjectDocIndexer indexes project documentation files and returns the number of chunks indexed.
type ProjectDocIndexer interface {
	IndexProjectDocs(ctx context.Context, projectID string) (int, error)
}

// RecallTester runs a nightly self-test over answered questions and returns passed/total counts.
type RecallTester interface {
	TestAnsweredQuestions(ctx context.Context) (passed, total int)
}

// NightReport summarizes a single nightly maintenance run.
type NightReport struct {
	StartedAt         string   `json:"started_at"`
	FinishedAt        string   `json:"finished_at"`
	ProjectsIndexed   int      `json:"projects_indexed"`
	ChunksIndexed     int      `json:"chunks_indexed"`
	SummariesWritten  int      `json:"summaries_written"`
	DuplicateMemories int      `json:"duplicate_memories"`
	SelfTestsPassed   int      `json:"self_tests_passed"`
	SelfTestsTotal    int      `json:"self_tests_total"`
	Errors            []string `json:"errors,omitempty"`
}

// NightRunner executes periodic or on-demand nightly maintenance:
// doc indexing, deterministic daily project summaries, and read-only duplicate memory counting.
type NightRunner struct {
	store   *db.Store
	indexer ProjectDocIndexer

	mu         sync.Mutex
	tester     RecallTester
	cron       *cron.Cron
	baseCtx    context.Context
	lastReport *NightReport
}

// SetRecallTester configures an optional RecallTester for nightly recall self-tests.
func (r *NightRunner) SetRecallTester(t RecallTester) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tester = t
}

// NewNightRunner creates a NightRunner backed by store and an optional ProjectDocIndexer.
func NewNightRunner(store *db.Store, indexer ProjectDocIndexer) *NightRunner {
	return &NightRunner{
		store:   store,
		indexer: indexer,
		baseCtx: context.Background(),
	}
}

// RunNow executes the nightly maintenance pass synchronously and records the resulting report.
func (r *NightRunner) RunNow(ctx context.Context) (*NightReport, error) {
	if r.store == nil {
		return nil, errors.New("scheduler: store is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	now := time.Now().UTC()
	report := &NightReport{
		StartedAt: now.Format(time.RFC3339Nano),
	}

	if err := r.ensureProjectSummariesTable(ctx); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("ensure project_summaries: %v", err))
	}

	projects, err := r.store.ListProjects(ctx)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("list projects: %v", err))
		report.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		r.setLastReport(report)
		return cloneNightReport(report), err
	}

	summaryDate := now.Format("2006-01-02")

	for _, p := range projects {
		if ctx.Err() != nil {
			report.Errors = append(report.Errors, ctx.Err().Error())
			break
		}

		// (a) Index project docs if root_path is configured and an indexer is provided.
		if strings.TrimSpace(p.RootPath) != "" && r.indexer != nil {
			chunks, err := r.indexer.IndexProjectDocs(ctx, p.ID)
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("index project %s: %v", p.ID, err))
			} else {
				report.ProjectsIndexed++
				report.ChunksIndexed += chunks
			}
		}

		// (b) Build and store deterministic daily summary of recent handoffs + active memories.
		summary, err := r.buildProjectSummary(ctx, p, summaryDate)
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("build summary %s: %v", p.ID, err))
			continue
		}
		if err := r.insertProjectSummary(ctx, p.ID, summary); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("insert summary %s: %v", p.ID, err))
			continue
		}
		report.SummariesWritten++
	}

	// (c) Read-only duplicate count on active memories (never auto-deletes).
	dups, err := r.countDuplicateActiveMemories(ctx)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("count duplicate memories: %v", err))
	} else {
		report.DuplicateMemories = dups
	}

	// (d) Optional recall self-test.
	r.mu.Lock()
	tester := r.tester
	r.mu.Unlock()
	if tester != nil {
		passed, total := tester.TestAnsweredQuestions(ctx)
		report.SelfTestsPassed = passed
		report.SelfTestsTotal = total
	}

	report.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.setLastReport(report)
	return cloneNightReport(report), nil
}

// LastReport returns a copy of the most recent NightReport, or nil if RunNow has not run yet.
func (r *NightRunner) LastReport() *NightReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneNightReport(r.lastReport)
}

// StartDaily schedules RunNow to execute on cronExpr (defaults to "0 3 * * *" if empty).
func (r *NightRunner) StartDaily(ctx context.Context, cronExpr string) error {
	if r.store == nil {
		return errors.New("scheduler: store is required")
	}
	if strings.TrimSpace(cronExpr) == "" {
		cronExpr = defaultNightCronExpr
	}
	if ctx == nil {
		ctx = context.Background()
	}

	c := cron.New()
	if _, err := c.AddFunc(cronExpr, func() {
		r.mu.Lock()
		runCtx := r.baseCtx
		r.mu.Unlock()
		if runCtx == nil {
			runCtx = context.Background()
		}
		if runCtx.Err() != nil {
			return
		}
		_, _ = r.RunNow(runCtx)
	}); err != nil {
		return fmt.Errorf("schedule daily night runner (%q): %w", cronExpr, err)
	}

	r.mu.Lock()
	oldCron := r.cron
	r.baseCtx = ctx
	r.cron = c
	r.mu.Unlock()

	if oldCron != nil {
		stopCtx := oldCron.Stop()
		<-stopCtx.Done()
	}
	c.Start()
	return nil
}

// Stop halts the daily cron schedule and waits for any in-flight run to finish.
func (r *NightRunner) Stop() {
	r.mu.Lock()
	c := r.cron
	r.cron = nil
	r.mu.Unlock()

	if c != nil {
		stopCtx := c.Stop()
		<-stopCtx.Done()
	}
}

func (r *NightRunner) ensureProjectSummariesTable(ctx context.Context) error {
	_, err := r.store.DB().ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS project_summaries (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK(kind IN ('daily', 'manual')),
			summary TEXT NOT NULL,
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_project_summaries_project_created ON project_summaries(project_id, created_at);
	`)
	return err
}

func (r *NightRunner) insertProjectSummary(ctx context.Context, projectID, summary string) error {
	_, err := r.store.DB().ExecContext(ctx, `
		INSERT INTO project_summaries (id, project_id, kind, summary, created_at)
		VALUES (?, ?, 'daily', ?, ?)
	`, uuid.NewString(), projectID, summary, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (r *NightRunner) buildProjectSummary(ctx context.Context, p db.Project, summaryDate string) (string, error) {
	handoffs, err := r.store.ListHandoffs(ctx, "project", p.ID)
	if err != nil {
		return "", err
	}
	memories, err := r.store.ListMemories(ctx, "project", p.ID, "active")
	if err != nil {
		return "", err
	}

	const maxHandoffs = 5
	const maxMemories = 10

	if len(handoffs) > maxHandoffs {
		handoffs = handoffs[:maxHandoffs]
	}
	if len(memories) > maxMemories {
		memories = memories[:maxMemories]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s (%s)\nDate: %s\n", p.Name, p.ID, summaryDate)

	fmt.Fprintf(&b, "\nRecent Handoffs (%d):\n", len(handoffs))
	if len(handoffs) == 0 {
		b.WriteString("- none\n")
	} else {
		for _, h := range handoffs {
			fmt.Fprintf(&b, "- [%s] source=%s done=%s next=%s blockers=%s\n",
				h.CreatedAt,
				h.Source,
				compactJSONArray(h.DoneJSON),
				compactJSONArray(h.NextJSON),
				compactJSONArray(h.BlockersJSON),
			)
		}
	}

	fmt.Fprintf(&b, "\nActive Memories (%d):\n", len(memories))
	if len(memories) == 0 {
		b.WriteString("- none\n")
	} else {
		for _, m := range memories {
			topic := strings.TrimSpace(m.TopicKey)
			if topic == "" {
				topic = "general"
			}
			fmt.Fprintf(&b, "- [%s] (imp=%d) %s\n", topic, m.Importance, truncateText(m.Content, 160))
		}
	}

	return b.String(), nil
}

func (r *NightRunner) countDuplicateActiveMemories(ctx context.Context) (int, error) {
	var count int
	err := r.store.DB().QueryRowContext(ctx, `
		SELECT COALESCE(SUM(cnt - 1), 0)
		FROM (
			SELECT COUNT(1) AS cnt
			FROM memories
			WHERE status = 'active'
			GROUP BY drawer_kind, drawer_key, LOWER(TRIM(content))
			HAVING cnt > 1
		)
	`).Scan(&count)
	return count, err
}

func (r *NightRunner) setLastReport(rep *NightReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastReport = cloneNightReport(rep)
}

func cloneNightReport(rep *NightReport) *NightReport {
	if rep == nil {
		return nil
	}
	cp := *rep
	if len(rep.Errors) > 0 {
		cp.Errors = make([]string, len(rep.Errors))
		copy(cp.Errors, rep.Errors)
	}
	return &cp
}

func compactJSONArray(raw string) string {
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil || len(items) == 0 {
		return "[]"
	}
	return strings.Join(items, "; ")
}

func truncateText(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
