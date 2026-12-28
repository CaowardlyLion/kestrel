package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/google/uuid"
)

var (
	followUpCueWords = map[string]bool{
		"it": true, "its": true, "that": true, "this": true, "they": true,
		"them": true, "their": true, "there": true, "more": true, "details": true,
		"why": true, "how": true, "when": true, "where": true, "status": true,
		"update": true, "next": true, "else": true, "about": true,
	}

	entityStopwords = map[string]bool{
		"The": true, "This": true, "That": true, "These": true, "Those": true,
		"What": true, "Which": true, "Who": true, "How": true, "Why": true,
		"When": true, "Where": true, "Can": true, "Could": true, "Would": true,
		"Should": true, "Will": true, "Does": true, "Did": true, "Is": true,
		"Are": true, "Was": true, "Were": true, "Have": true, "Has": true,
		"Had": true, "Please": true, "Thanks": true, "Thank": true, "Hello": true,
		"Hi": true, "Hey": true, "Yes": true, "No": true, "Ok": true,
		"In": true, "On": true, "At": true, "For": true, "With": true,
		"From": true, "By": true, "To": true, "Of": true, "And": true,
		"Or": true, "But": true, "If": true, "As": true, "We": true,
		"You": true, "It": true, "They": true, "He": true, "She": true,
		"Using": true, "Use": true, "Need": true, "Want": true, "Let": true,
	}

	pastTemporalPhrases = []string{
		"last year", "last month", "last week", "previously", "used to",
		"before", "earlier", "formerly", "historically", "back in",
		"in january", "in february", "in march", "in april", "in may", "in june",
		"in july", "in august", "in september", "in october", "in november", "in december",
	}

	currentTemporalPhrases = []string{
		"now", "currently", "today", "presently", "latest", "right now",
	}

	identifierRe = regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9]*(?:[-_][a-zA-Z0-9]+)+\b`)
	mentionRe    = regexp.MustCompile(`@[a-zA-Z0-9_-]{2,}`)
)

// RewriteFollowUpQuery enriches short follow-up queries with recent project or
// entity nouns extracted from recent user turns in history.
func (e *Engine) RewriteFollowUpQuery(history []string, query string) string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || len(history) == 0 {
		return trimmed
	}

	words := strings.Fields(trimmed)
	isFollowUp := len(words) <= 6
	if !isFollowUp && len(words) <= 10 {
		for _, w := range words {
			clean := strings.Trim(strings.ToLower(w), ".,?!:;\"'()[]{}")
			if followUpCueWords[clean] {
				isFollowUp = true
				break
			}
		}
	}
	if !isFollowUp {
		return trimmed
	}

	queryLower := strings.ToLower(trimmed)
	seen := make(map[string]bool)
	var additions []string

	// Scan most recent turns first (up to last 4 turns).
	start := len(history) - 4
	if start < 0 {
		start = 0
	}
	for i := len(history) - 1; i >= start; i-- {
		for _, ent := range extractCandidateEntities(history[i]) {
			low := strings.ToLower(ent)
			if seen[low] || strings.Contains(queryLower, low) {
				continue
			}
			seen[low] = true
			additions = append(additions, ent)
			if len(additions) >= 5 {
				break
			}
		}
		if len(additions) >= 5 {
			break
		}
	}

	if len(additions) == 0 {
		return trimmed
	}
	return trimmed + " " + strings.Join(additions, " ")
}

// TemporalRankBoost detects past-time cues ("in January", "last year",
// "previously", "used to", "before") versus current cues ("now", "currently")
// and adjusts ranking between active and replaced memories.
func (e *Engine) TemporalRankBoost(query string, mem *db.Memory) float64 {
	if mem == nil {
		return 0
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}

	hasPast := false
	for _, phrase := range pastTemporalPhrases {
		if containsWordOrPhrase(q, phrase) {
			hasPast = true
			break
		}
	}

	hasCurrent := false
	for _, phrase := range currentTemporalPhrases {
		if containsWordOrPhrase(q, phrase) {
			hasCurrent = true
			break
		}
	}

	if hasPast && !hasCurrent {
		switch mem.Status {
		case "replaced":
			return 0.25
		case "active":
			return -0.05
		default:
			return 0
		}
	}

	if hasCurrent && !hasPast {
		switch mem.Status {
		case "active":
			return 0.20
		case "replaced":
			return -0.20
		default:
			return 0
		}
	}

	return 0
}

func containsWordOrPhrase(text, phrase string) bool {
	idx := strings.Index(text, phrase)
	if idx < 0 {
		return false
	}
	if idx > 0 {
		prev := rune(text[idx-1])
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return false
		}
	}
	end := idx + len(phrase)
	if end < len(text) {
		next := rune(text[end])
		if unicode.IsLetter(next) || unicode.IsDigit(next) {
			return false
		}
	}
	return true
}

// ListTrash returns all soft-deleted memories (status = "deleted").
func (e *Engine) ListTrash(ctx context.Context) ([]db.Memory, error) {
	return e.store.ListMemories(ctx, "", "", "deleted")
}

// RestoreFromTrash restores a soft-deleted memory back to active status and re-indexes it.
func (e *Engine) RestoreFromTrash(ctx context.Context, id string) error {
	mem, err := e.store.GetMemory(ctx, id)
	if err != nil {
		return err
	}
	if mem.Status != "deleted" {
		return fmt.Errorf("memory %s is not in trash (status=%s)", id, mem.Status)
	}
	mem.Status = "active"
	mem.ValidTo = ""
	if err := e.store.UpdateMemory(ctx, mem); err != nil {
		return err
	}
	e.index.Upsert(mem, DecodeVector(mem.Embedding))
	return nil
}

// PurgeMemory permanently deletes a memory, its version history, and any graph edges.
func (e *Engine) PurgeMemory(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("memory id is required")
	}
	e.index.Remove(id)

	sqlDB := e.store.DB()
	if _, err := sqlDB.ExecContext(ctx, `DELETE FROM memory_versions WHERE memory_id = ?`, id); err != nil {
		return fmt.Errorf("delete memory versions: %w", err)
	}
	// Clean up graph edges if the table has been initialized.
	_, _ = sqlDB.ExecContext(ctx, `DELETE FROM memory_graph_edges WHERE source_id = ?`, id)

	res, err := sqlDB.ExecContext(ctx, `DELETE FROM memories WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

// ExportPerson exports all memories associated with a personKey in the people drawer.
func (e *Engine) ExportPerson(ctx context.Context, personKey string) (map[string]any, error) {
	personKey = strings.TrimSpace(personKey)
	if personKey == "" {
		return nil, errors.New("personKey is required")
	}
	mems, err := e.store.ListMemories(ctx, "people", personKey, "")
	if err != nil {
		return nil, err
	}
	if mems == nil {
		mems = []db.Memory{}
	}
	return map[string]any{
		"person_key":  personKey,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"count":       len(mems),
		"memories":    mems,
	}, nil
}

// ForgetPerson permanently purges all memories, proposals, and pinned facts for personKey.
func (e *Engine) ForgetPerson(ctx context.Context, personKey string) (int, error) {
	personKey = strings.TrimSpace(personKey)
	if personKey == "" {
		return 0, errors.New("personKey is required")
	}
	mems, err := e.store.ListMemories(ctx, "people", personKey, "")
	if err != nil {
		return 0, err
	}

	purged := 0
	for i := range mems {
		if err := e.PurgeMemory(ctx, mems[i].ID); err != nil {
			if !errors.Is(err, db.ErrNotFound) {
				return purged, err
			}
			continue
		}
		purged++
	}

	sqlDB := e.store.DB()
	if _, err := sqlDB.ExecContext(ctx,
		`DELETE FROM memory_proposals WHERE drawer_kind = 'people' AND drawer_key = ?`, personKey,
	); err != nil {
		return purged, fmt.Errorf("delete person proposals: %w", err)
	}
	return purged, nil
}

func (e *Engine) ensureGraphTable(ctx context.Context) error {
	_, err := e.store.DB().ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS memory_graph_edges (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			target_entity TEXT NOT NULL,
			relation TEXT NOT NULL DEFAULT 'mentions',
			weight REAL NOT NULL DEFAULT 1.0,
			created_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_memory_graph_edges_source ON memory_graph_edges(source_id);
		CREATE INDEX IF NOT EXISTS idx_memory_graph_edges_entity ON memory_graph_edges(target_entity);
	`)
	return err
}

// ExtractAndLinkEntities extracts lightweight entity mentions from mem and
// stores edges in memory_graph_edges.
func (e *Engine) ExtractAndLinkEntities(ctx context.Context, mem *db.Memory) error {
	if mem == nil || strings.TrimSpace(mem.ID) == "" {
		return errors.New("memory with non-empty ID is required")
	}
	if err := e.ensureGraphTable(ctx); err != nil {
		return fmt.Errorf("ensure memory_graph_edges: %w", err)
	}

	entities := extractCandidateEntities(mem.Content)
	if mem.DrawerKind == "people" && mem.DrawerKey != "" {
		entities = appendUniqueEntity(entities, mem.DrawerKey)
	}

	sqlDB := e.store.DB()
	if _, err := sqlDB.ExecContext(ctx, `DELETE FROM memory_graph_edges WHERE source_id = ?`, mem.ID); err != nil {
		return fmt.Errorf("clear existing graph edges: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, ent := range entities {
		if _, err := sqlDB.ExecContext(ctx, `
			INSERT INTO memory_graph_edges (id, source_id, target_entity, relation, weight, created_at)
			VALUES (?, ?, ?, 'mentions', 1.0, ?)
		`, uuid.NewString(), mem.ID, ent, now); err != nil {
			return fmt.Errorf("insert graph edge: %w", err)
		}
	}
	return nil
}

// GetMemoryGraph returns all memory-to-entity nodes and edges from memory_graph_edges.
func (e *Engine) GetMemoryGraph(ctx context.Context) (map[string]any, error) {
	if err := e.ensureGraphTable(ctx); err != nil {
		return nil, fmt.Errorf("ensure memory_graph_edges: %w", err)
	}

	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT id, source_id, target_entity, relation, weight, created_at
		FROM memory_graph_edges
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	nodeSet := make(map[string]bool)
	nodes := make([]map[string]any, 0)
	edges := make([]map[string]any, 0)

	addNode := func(id, kind, label string) {
		key := kind + ":" + id
		if nodeSet[key] {
			return
		}
		nodeSet[key] = true
		nodes = append(nodes, map[string]any{
			"id":    id,
			"type":  kind,
			"label": label,
		})
	}

	for rows.Next() {
		var id, sourceID, targetEntity, relation, createdAt string
		var weight float64
		if err := rows.Scan(&id, &sourceID, &targetEntity, &relation, &weight, &createdAt); err != nil {
			return nil, err
		}
		addNode(sourceID, "memory", sourceID)
		addNode(targetEntity, "entity", targetEntity)
		edges = append(edges, map[string]any{
			"id":        id,
			"source":    sourceID,
			"target":    targetEntity,
			"relation":  relation,
			"weight":    weight,
			"created_at": createdAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return map[string]any{
		"nodes":      nodes,
		"edges":      edges,
		"node_count": len(nodes),
		"edge_count": len(edges),
	}, nil
}

func (e *Engine) ensureOpenQuestionsTable(ctx context.Context) error {
	_, err := e.store.DB().ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS memory_open_questions (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL DEFAULT '',
			question TEXT NOT NULL,
			answer TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'open',
			memory_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			answered_at TEXT NOT NULL DEFAULT ''
		);
	`)
	return err
}

// RecordOpenQuestion records an unresolved question for a project in memory_open_questions.
func (e *Engine) RecordOpenQuestion(ctx context.Context, projectID, question string) (string, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return "", errors.New("question is required")
	}
	if err := e.ensureOpenQuestionsTable(ctx); err != nil {
		return "", fmt.Errorf("ensure memory_open_questions: %w", err)
	}

	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := e.store.DB().ExecContext(ctx, `
		INSERT INTO memory_open_questions (id, project_id, question, status, created_at)
		VALUES (?, ?, ?, 'open', ?)
	`, id, strings.TrimSpace(projectID), question, now)
	if err != nil {
		return "", fmt.Errorf("insert open question: %w", err)
	}
	return id, nil
}

// ListOpenQuestions returns all open (unanswered) questions from memory_open_questions.
func (e *Engine) ListOpenQuestions(ctx context.Context) ([]map[string]any, error) {
	if err := e.ensureOpenQuestionsTable(ctx); err != nil {
		return nil, fmt.Errorf("ensure memory_open_questions: %w", err)
	}

	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT id, project_id, question, status, created_at
		FROM memory_open_questions
		WHERE status = 'open'
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, projectID, question, status, createdAt string
		if err := rows.Scan(&id, &projectID, &question, &status, &createdAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":         id,
			"project_id": projectID,
			"question":   question,
			"status":     status,
			"created_at": createdAt,
		})
	}
	return out, rows.Err()
}

// AnswerOpenQuestion resolves an open question and saves the Q&A as an active memory.
func (e *Engine) AnswerOpenQuestion(ctx context.Context, id, answer string) (*db.Memory, error) {
	id = strings.TrimSpace(id)
	answer = strings.TrimSpace(answer)
	if id == "" || answer == "" {
		return nil, errors.New("question id and answer are required")
	}
	if err := e.ensureOpenQuestionsTable(ctx); err != nil {
		return nil, fmt.Errorf("ensure memory_open_questions: %w", err)
	}

	var projectID, question, status string
	err := e.store.DB().QueryRowContext(ctx, `
		SELECT project_id, question, status FROM memory_open_questions WHERE id = ?
	`, id).Scan(&projectID, &question, &status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, db.ErrNotFound
		}
		return nil, err
	}

	drawerKind := "owner"
	drawerKey := ""
	if projectID != "" {
		drawerKind = "project"
		drawerKey = projectID
	}

	topicSuffix := id
	if len(topicSuffix) > 8 {
		topicSuffix = topicSuffix[:8]
	}

	res, err := e.Save(ctx, SaveRequest{
		DrawerKind:  drawerKind,
		DrawerKey:   drawerKey,
		TopicKey:    "qa_" + topicSuffix,
		Layer:       "factual",
		Content:     fmt.Sprintf("Q: %s\nA: %s", question, answer),
		Importance:  6,
		Source:      "owner",
		Trust:       "verified",
		ForceDirect: true,
		Reason:      "Answered open question",
	})
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := e.store.DB().ExecContext(ctx, `
		UPDATE memory_open_questions
		SET answer = ?, status = 'answered', memory_id = ?, answered_at = ?
		WHERE id = ?
	`, answer, res.Memory.ID, now, id); err != nil {
		return nil, fmt.Errorf("update open question: %w", err)
	}

	return res.Memory, nil
}

// TestAnsweredQuestions verifies that answered open questions still recall their
// saved memory within the top 3 results (used by NightRunner self-tests).
func (e *Engine) TestAnsweredQuestions(ctx context.Context) (passed, total int) {
	if e == nil || e.store == nil || e.store.DB() == nil {
		return 0, 0
	}
	if err := e.ensureOpenQuestionsTable(ctx); err != nil {
		return 0, 0
	}
	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT project_id, question, memory_id
		FROM memory_open_questions
		WHERE status = 'answered' AND memory_id != ''
		ORDER BY answered_at DESC
		LIMIT 50
	`)
	if err != nil {
		return 0, 0
	}
	type item struct {
		projectID string
		question  string
		memoryID  string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.projectID, &it.question, &it.memoryID); err == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()

	for _, it := range items {
		total++
		results, err := e.Recall(ctx, RecallRequest{
			Query:        it.question,
			ProjectID:    it.projectID,
			IsLocalModel: true,
			Limit:        3,
		})
		if err != nil {
			continue
		}
		for _, r := range results {
			if r.Memory != nil && r.Memory.ID == it.memoryID {
				passed++
				break
			}
		}
	}
	return passed, total
}

func extractCandidateEntities(text string) []string {
	var entities []string

	for _, m := range mentionRe.FindAllString(text, -1) {
		entities = appendUniqueEntity(entities, strings.TrimPrefix(m, "@"))
	}
	for _, m := range identifierRe.FindAllString(text, -1) {
		entities = appendUniqueEntity(entities, m)
	}

	for _, rawWord := range strings.Fields(text) {
		clean := strings.Trim(rawWord, ".,?!:;\"'()[]{}<>")
		if len(clean) < 2 {
			continue
		}
		if entityStopwords[clean] {
			continue
		}
		r := rune(clean[0])
		if unicode.IsUpper(r) {
			entities = appendUniqueEntity(entities, clean)
		}
	}
	return entities
}

func appendUniqueEntity(list []string, candidate string) []string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return list
	}
	low := strings.ToLower(candidate)
	for _, existing := range list {
		if strings.ToLower(existing) == low {
			return list
		}
	}
	return append(list, candidate)
}
