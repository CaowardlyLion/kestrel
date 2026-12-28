package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ericcao/kestrel/internal/db"
)

var taskMarkerPattern = regexp.MustCompile(`<!--\s*kestrel:t=([^\s>]+)\s*-->`)

// TaskSyncReport summarizes a two-way sync between the database and .kestrel/tasks.md.
type TaskSyncReport struct {
	FilePath string `json:"file_path"`
	Exported int    `json:"exported"`
	Imported int    `json:"imported"`
	Updated  int    `json:"updated"`
}

// SyncTasksFile performs a two-way sync between project tasks in store and <projectRoot>/.kestrel/tasks.md.
func SyncTasksFile(ctx context.Context, store *db.Store, projectID, projectRoot string) (*TaskSyncReport, error) {
	if store == nil {
		return nil, errors.New("memory: store is required")
	}
	if strings.TrimSpace(projectID) == "" {
		return nil, errors.New("memory: projectID is required")
	}
	if strings.TrimSpace(projectRoot) == "" {
		return nil, errors.New("memory: projectRoot is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	relPath := filepath.Join(".kestrel", "tasks.md")
	fullPath := filepath.Join(projectRoot, relPath)
	report := &TaskSyncReport{
		FilePath: fullPath,
	}

	existingTasks, err := store.ListTasks(ctx, projectID, "")
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	byID := make(map[string]db.Task, len(existingTasks))
	for _, t := range existingTasks {
		byID[t.ID] = t
	}

	raw, readErr := os.ReadFile(fullPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", fullPath, readErr)
	}
	if readErr == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			checked, title, taskID, ok := parseTaskMarkdownLine(line)
			if !ok {
				continue
			}
			if taskID == "" {
				if title == "" {
					continue
				}
				status := "todo"
				if checked {
					status = "done"
				}
				created := &db.Task{
					ProjectID: projectID,
					Title:     title,
					Status:    status,
				}
				if err := store.CreateTask(ctx, created); err != nil {
					return nil, fmt.Errorf("create task %q: %w", title, err)
				}
				report.Imported++
				continue
			}

			existing, found := byID[taskID]
			if found && checked && existing.Status != "done" {
				existing.Status = "done"
				if err := store.UpdateTask(ctx, &existing); err != nil {
					return nil, fmt.Errorf("update task %s: %w", taskID, err)
				}
				byID[taskID] = existing
				report.Updated++
			}
		}
	}

	allTasks, err := store.ListTasks(ctx, projectID, "")
	if err != nil {
		return nil, fmt.Errorf("list tasks after sync: %w", err)
	}

	var openTasks, doneTasks []db.Task
	for _, t := range allTasks {
		if t.Status == "done" {
			doneTasks = append(doneTasks, t)
		} else {
			openTasks = append(openTasks, t)
		}
	}

	rendered := renderTasksMarkdown(openTasks, doneTasks)
	if err := SafeWriteFile(projectRoot, relPath, []byte(rendered)); err != nil {
		return nil, fmt.Errorf("write %s: %w", relPath, err)
	}
	report.Exported = len(allTasks)
	return report, nil
}

func parseTaskMarkdownLine(line string) (checked bool, title, taskID string, ok bool) {
	trimmed := strings.TrimSpace(line)
	var rest string
	switch {
	case strings.HasPrefix(trimmed, "- [ ] "):
		checked = false
		rest = strings.TrimSpace(trimmed[len("- [ ] "):])
	case strings.HasPrefix(trimmed, "- [x] "), strings.HasPrefix(trimmed, "- [X] "):
		checked = true
		rest = strings.TrimSpace(trimmed[len("- [x] "):])
	default:
		return false, "", "", false
	}

	if m := taskMarkerPattern.FindStringSubmatchIndex(rest); m != nil {
		taskID = rest[m[2]:m[3]]
		rest = strings.TrimSpace(rest[:m[0]] + " " + rest[m[1]:])
	}
	return checked, rest, taskID, true
}

func renderTasksMarkdown(openTasks, doneTasks []db.Task) string {
	var b strings.Builder
	b.WriteString("## Open\n")
	for _, t := range openTasks {
		writeTaskMarkdownLine(&b, " ", t)
	}
	b.WriteString("\n## Done\n")
	for _, t := range doneTasks {
		writeTaskMarkdownLine(&b, "x", t)
	}
	return b.String()
}

func writeTaskMarkdownLine(b *strings.Builder, mark string, t db.Task) {
	if t.Code != "" {
		fmt.Fprintf(b, "- [%s] %s: %s <!-- kestrel:t=%s -->\n", mark, t.Code, t.Title, t.ID)
		return
	}
	fmt.Fprintf(b, "- [%s] %s <!-- kestrel:t=%s -->\n", mark, t.Title, t.ID)
}
