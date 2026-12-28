package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/config"
	"github.com/google/uuid"
)

const maskedSecretValue = "********"

// --- Settings ---

// GetSetting retrieves a setting by key, transparently decrypting it if encrypted=true.
func (s *Store) GetSetting(ctx context.Context, key string) (*Setting, error) {
	var st Setting
	var encInt int
	err := s.db.QueryRowContext(ctx,
		`SELECT key, value, encrypted, updated_at FROM settings WHERE key = ?`, key,
	).Scan(&st.Key, &st.Value, &encInt, &st.UpdatedAt)
	if err != nil {
		return nil, err
	}
	st.Encrypted = encInt != 0
	if st.Encrypted && st.Value != "" {
		dec, err := config.DecryptSecret(s.masterKey, "setting:"+key, st.Value)
		if err != nil {
			return nil, fmt.Errorf("decrypt setting %q: %w", key, err)
		}
		st.Value = dec
	}
	return &st, nil
}

// SetSetting upserts a setting, transparently encrypting value if encrypted=true.
func (s *Store) SetSetting(ctx context.Context, key, value string, encrypted bool) error {
	storedVal := value
	if encrypted && value != "" {
		enc, err := config.EncryptSecret(s.masterKey, "setting:"+key, value)
		if err != nil {
			return fmt.Errorf("encrypt setting %q: %w", key, err)
		}
		storedVal = enc
	}
	now := nowRFC3339()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, encrypted, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			encrypted = excluded.encrypted,
			updated_at = excluded.updated_at
	`, key, storedVal, boolToInt(encrypted), now)
	return err
}

// ListSettings returns all settings with encrypted values masked.
func (s *Store) ListSettings(ctx context.Context) ([]Setting, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value, encrypted, updated_at FROM settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Setting
	for rows.Next() {
		var st Setting
		var encInt int
		if err := rows.Scan(&st.Key, &st.Value, &encInt, &st.UpdatedAt); err != nil {
			return nil, err
		}
		st.Encrypted = encInt != 0
		if st.Encrypted && st.Value != "" {
			st.Value = maskedSecretValue
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// --- Projects ---

func (s *Store) CreateProject(ctx context.Context, p *Project) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	now := nowRFC3339()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	p.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO projects (id, name, slug, root_path, description, sync_files, local_only, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, p.ID, p.Name, p.Slug, p.RootPath, p.Description, boolToInt(p.SyncFiles), boolToInt(p.LocalOnly), p.CreatedAt, p.UpdatedAt)
	return err
}

func (s *Store) GetProject(ctx context.Context, id string) (*Project, error) {
	var p Project
	var syncInt, localInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, slug, root_path, description, sync_files, local_only, created_at, updated_at
		FROM projects WHERE id = ?
	`, id).Scan(&p.ID, &p.Name, &p.Slug, &p.RootPath, &p.Description, &syncInt, &localInt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	p.SyncFiles = syncInt != 0
	p.LocalOnly = localInt != 0
	return &p, nil
}

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, slug, root_path, description, sync_files, local_only, created_at, updated_at
		FROM projects ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Project
	for rows.Next() {
		var p Project
		var syncInt, localInt int
		if err := rows.Scan(&p.ID, &p.Name, &p.Slug, &p.RootPath, &p.Description, &syncInt, &localInt, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.SyncFiles = syncInt != 0
		p.LocalOnly = localInt != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	p.UpdatedAt = nowRFC3339()
	res, err := s.db.ExecContext(ctx, `
		UPDATE projects
		SET name = ?, slug = ?, root_path = ?, description = ?, sync_files = ?, local_only = ?, updated_at = ?
		WHERE id = ?
	`, p.Name, p.Slug, p.RootPath, p.Description, boolToInt(p.SyncFiles), boolToInt(p.LocalOnly), p.UpdatedAt, p.ID)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

// --- Agents ---

func (s *Store) CreateAgent(ctx context.Context, a *Agent) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.Role == "" {
		a.Role = "assistant"
	}
	if a.Provider == "" {
		a.Provider = "ollama"
	}
	if a.Model == "" {
		a.Model = "qwen3:8b"
	}
	if a.MaxTokens == 0 {
		a.MaxTokens = 4096
	}
	now := nowRFC3339()
	if a.CreatedAt == "" {
		a.CreatedAt = now
	}
	a.UpdatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if a.IsDefault {
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET is_default = 0`); err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO agents (
			id, name, role, description, personality, system_prompt,
			provider, model, temperature, max_tokens, is_default, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, a.ID, a.Name, a.Role, a.Description, a.Personality, a.SystemPrompt,
		a.Provider, a.Model, a.Temperature, a.MaxTokens, boolToInt(a.IsDefault), a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetAgent(ctx context.Context, id string) (*Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `
		SELECT id, name, role, description, personality, system_prompt,
			provider, model, temperature, max_tokens, is_default, created_at, updated_at
		FROM agents WHERE id = ?
	`, id))
}

func (s *Store) GetDefaultAgent(ctx context.Context) (*Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `
		SELECT id, name, role, description, personality, system_prompt,
			provider, model, temperature, max_tokens, is_default, created_at, updated_at
		FROM agents WHERE is_default = 1 LIMIT 1
	`))
}

func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, role, description, personality, system_prompt,
			provider, model, temperature, max_tokens, is_default, created_at, updated_at
		FROM agents ORDER BY is_default DESC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAgent(ctx context.Context, a *Agent) error {
	a.UpdatedAt = nowRFC3339()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if a.IsDefault {
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET is_default = 0 WHERE id != ?`, a.ID); err != nil {
			return err
		}
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE agents
		SET name = ?, role = ?, description = ?, personality = ?, system_prompt = ?,
			provider = ?, model = ?, temperature = ?, max_tokens = ?, is_default = ?, updated_at = ?
		WHERE id = ?
	`, a.Name, a.Role, a.Description, a.Personality, a.SystemPrompt,
		a.Provider, a.Model, a.Temperature, a.MaxTokens, boolToInt(a.IsDefault), a.UpdatedAt, a.ID)
	if err != nil {
		return err
	}
	if err := checkRowsAffected(res); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAgent(rs rowScanner) (*Agent, error) {
	var a Agent
	var defInt int
	err := rs.Scan(
		&a.ID, &a.Name, &a.Role, &a.Description, &a.Personality, &a.SystemPrompt,
		&a.Provider, &a.Model, &a.Temperature, &a.MaxTokens, &defInt, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	a.IsDefault = defInt != 0
	return &a, nil
}

// --- Agent Skills ---

func (s *Store) ListAgentSkills(ctx context.Context, agentID string) ([]AgentSkill, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, agent_id, name, description, body, content_hash, created_at
		FROM agent_skills WHERE agent_id = ? ORDER BY name ASC
	`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AgentSkill
	for rows.Next() {
		var sk AgentSkill
		if err := rows.Scan(&sk.ID, &sk.AgentID, &sk.Name, &sk.Description, &sk.Body, &sk.ContentHash, &sk.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

func (s *Store) UpsertAgentSkill(ctx context.Context, sk *AgentSkill) error {
	if sk.ID == "" {
		sk.ID = uuid.NewString()
	}
	if sk.CreatedAt == "" {
		sk.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_skills (id, agent_id, name, description, body, content_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(agent_id, name) DO UPDATE SET
			description = excluded.description,
			body = excluded.body,
			content_hash = excluded.content_hash
	`, sk.ID, sk.AgentID, sk.Name, sk.Description, sk.Body, sk.ContentHash, sk.CreatedAt)
	return err
}

func (s *Store) DeleteAgentSkill(ctx context.Context, agentID, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_skills WHERE agent_id = ? AND name = ?`, agentID, name)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

// --- Tool Grants ---

func (s *Store) ListToolGrants(ctx context.Context, agentID string) ([]AgentToolGrant, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT agent_id, tool_name, mode, config_json
		FROM agent_tool_grants WHERE agent_id = ? ORDER BY tool_name ASC
	`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AgentToolGrant
	for rows.Next() {
		var g AgentToolGrant
		if err := rows.Scan(&g.AgentID, &g.ToolName, &g.Mode, &g.ConfigJSON); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) SetToolGrants(ctx context.Context, agentID string, grants []AgentToolGrant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_tool_grants WHERE agent_id = ?`, agentID); err != nil {
		return err
	}
	for _, g := range grants {
		cfg := g.ConfigJSON
		if cfg == "" {
			cfg = "{}"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agent_tool_grants (agent_id, tool_name, mode, config_json)
			VALUES (?, ?, ?, ?)
		`, agentID, g.ToolName, g.Mode, cfg); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Chat Sessions & Messages ---

func (s *Store) CreateSession(ctx context.Context, cs *ChatSession) error {
	if cs.ID == "" {
		cs.ID = uuid.NewString()
	}
	if cs.Title == "" {
		cs.Title = "New Chat"
	}
	now := nowRFC3339()
	if cs.CreatedAt == "" {
		cs.CreatedAt = now
	}
	cs.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chat_sessions (id, title, agent_id, project_id, pinned, archived, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, cs.ID, cs.Title, cs.AgentID, nullIfEmpty(cs.ProjectID), boolToInt(cs.Pinned), boolToInt(cs.Archived), cs.CreatedAt, cs.UpdatedAt)
	return err
}

func (s *Store) GetSession(ctx context.Context, id string) (*ChatSession, error) {
	var cs ChatSession
	var projID sql.NullString
	var pinnedInt, archivedInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, title, agent_id, project_id, pinned, archived, created_at, updated_at
		FROM chat_sessions WHERE id = ?
	`, id).Scan(&cs.ID, &cs.Title, &cs.AgentID, &projID, &pinnedInt, &archivedInt, &cs.CreatedAt, &cs.UpdatedAt)
	if err != nil {
		return nil, err
	}
	cs.ProjectID = projID.String
	cs.Pinned = pinnedInt != 0
	cs.Archived = archivedInt != 0
	return &cs, nil
}

func (s *Store) UpdateSession(ctx context.Context, id, title, agentID, projectID string) (*ChatSession, error) {
	return s.UpdateSessionMeta(ctx, id, &title, &agentID, &projectID, nil, nil)
}

// UpdateSessionMeta updates optional metadata fields on a chat session.
func (s *Store) UpdateSessionMeta(ctx context.Context, id string, title, agentID, projectID *string, pinned, archived *bool) (*ChatSession, error) {
	existing, err := s.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}

	nextTitle := existing.Title
	if title != nil {
		nextTitle = *title
	}
	nextAgentID := existing.AgentID
	if agentID != nil {
		nextAgentID = *agentID
	}
	nextProjectID := existing.ProjectID
	if projectID != nil {
		nextProjectID = *projectID
	}
	nextPinned := existing.Pinned
	if pinned != nil {
		nextPinned = *pinned
	}
	nextArchived := existing.Archived
	if archived != nil {
		nextArchived = *archived
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE chat_sessions
		SET title = ?, agent_id = ?, project_id = ?, pinned = ?, archived = ?, updated_at = ?
		WHERE id = ?
	`, nextTitle, nextAgentID, nullIfEmpty(nextProjectID), boolToInt(nextPinned), boolToInt(nextArchived), nowRFC3339(), id)
	if err != nil {
		return nil, err
	}
	if err := checkRowsAffected(res); err != nil {
		return nil, err
	}
	return s.GetSession(ctx, id)
}

func (s *Store) ListSessions(ctx context.Context, projectID string) ([]ChatSession, error) {
	query := `SELECT id, title, agent_id, project_id, pinned, archived, created_at, updated_at FROM chat_sessions`
	var args []any
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY pinned DESC, updated_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ChatSession
	for rows.Next() {
		var cs ChatSession
		var projID sql.NullString
		var pinnedInt, archivedInt int
		if err := rows.Scan(&cs.ID, &cs.Title, &cs.AgentID, &projID, &pinnedInt, &archivedInt, &cs.CreatedAt, &cs.UpdatedAt); err != nil {
			return nil, err
		}
		cs.ProjectID = projID.String
		cs.Pinned = pinnedInt != 0
		cs.Archived = archivedInt != 0
		out = append(out, cs)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) AddMessage(ctx context.Context, m *ChatMessage) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.ToolCallsJSON == "" {
		m.ToolCallsJSON = "[]"
	}
	if m.MetadataJSON == "" {
		m.MetadataJSON = "{}"
	}
	now := nowRFC3339()
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_messages (id, session_id, role, content, tool_calls_json, tool_call_id, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, m.ID, m.SessionID, m.Role, m.Content, m.ToolCallsJSON, m.ToolCallID, m.MetadataJSON, m.CreatedAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, now, m.SessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListMessages(ctx context.Context, sessionID string) ([]ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, role, content, tool_calls_json, tool_call_id, metadata_json, created_at
		FROM chat_messages WHERE session_id = ? ORDER BY created_at ASC, rowid ASC
	`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.ToolCallsJSON, &m.ToolCallID, &m.MetadataJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMessage deletes a single message from a chat session.
func (s *Store) DeleteMessage(ctx context.Context, sessionID, messageID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_messages WHERE id = ? AND session_id = ?`, messageID, sessionID)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

// DeleteMessagesFrom deletes messages in a session starting from target messageID
// (inclusive if inclusive is true, or strictly after it if false), ordered by (created_at, rowid).
func (s *Store) DeleteMessagesFrom(ctx context.Context, sessionID, messageID string, inclusive bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var targetRowID int64
	var targetCreatedAt string
	err = tx.QueryRowContext(ctx, `
		SELECT rowid, created_at
		FROM chat_messages
		WHERE id = ? AND session_id = ?
	`, messageID, sessionID).Scan(&targetRowID, &targetCreatedAt)
	if err != nil {
		return err
	}

	op := ">"
	if inclusive {
		op = ">="
	}
	query := fmt.Sprintf(`
		DELETE FROM chat_messages
		WHERE session_id = ?
		  AND (created_at > ? OR (created_at = ? AND rowid %s ?))
	`, op)
	if _, err := tx.ExecContext(ctx, query, sessionID, targetCreatedAt, targetCreatedAt, targetRowID); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Tasks ---

// CreateTask creates a task and auto-generates a sequential code (T-1, T-2, ...) if t.Code is empty.
func (s *Store) CreateTask(ctx context.Context, t *Task) error {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	if t.Status == "" {
		t.Status = "todo"
	}
	if t.Priority == 0 {
		t.Priority = 2
	}
	now := nowRFC3339()
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	t.UpdatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if t.Code == "" {
		var maxNum int
		err := tx.QueryRowContext(ctx, `
			SELECT COALESCE(MAX(CAST(SUBSTR(code, 3) AS INTEGER)), 0)
			FROM tasks WHERE code GLOB 'T-[0-9]*'
		`).Scan(&maxNum)
		if err != nil {
			return err
		}
		t.Code = fmt.Sprintf("T-%d", maxNum+1)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO tasks (
			id, code, project_id, agent_id, parent_task_id, title, description,
			status, priority, cron_expr, cron_enabled, last_run_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, t.ID, t.Code, nullIfEmpty(t.ProjectID), nullIfEmpty(t.AgentID), t.ParentTaskID, t.Title, t.Description,
		t.Status, t.Priority, t.CronExpr, boolToInt(t.CronEnabled), t.LastRunID, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetTask(ctx context.Context, id string) (*Task, error) {
	return scanTask(s.db.QueryRowContext(ctx, `
		SELECT id, code, project_id, agent_id, parent_task_id, title, description,
			status, priority, cron_expr, cron_enabled, last_run_id, created_at, updated_at
		FROM tasks WHERE id = ?
	`, id))
}

func (s *Store) ListTasks(ctx context.Context, projectID, status string) ([]Task, error) {
	var conds []string
	var args []any
	if projectID != "" {
		conds = append(conds, "project_id = ?")
		args = append(args, projectID)
	}
	if status != "" {
		conds = append(conds, "status = ?")
		args = append(args, status)
	}
	query := `
		SELECT id, code, project_id, agent_id, parent_task_id, title, description,
			status, priority, cron_expr, cron_enabled, last_run_id, created_at, updated_at
		FROM tasks`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY priority ASC, created_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTask(ctx context.Context, t *Task) error {
	t.UpdatedAt = nowRFC3339()
	res, err := s.db.ExecContext(ctx, `
		UPDATE tasks
		SET project_id = ?, agent_id = ?, parent_task_id = ?, title = ?, description = ?,
			status = ?, priority = ?, cron_expr = ?, cron_enabled = ?, last_run_id = ?, updated_at = ?
		WHERE id = ?
	`, nullIfEmpty(t.ProjectID), nullIfEmpty(t.AgentID), t.ParentTaskID, t.Title, t.Description,
		t.Status, t.Priority, t.CronExpr, boolToInt(t.CronEnabled), t.LastRunID, t.UpdatedAt, t.ID)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func scanTask(rs rowScanner) (*Task, error) {
	var t Task
	var projID, agentID sql.NullString
	var cronInt int
	err := rs.Scan(
		&t.ID, &t.Code, &projID, &agentID, &t.ParentTaskID, &t.Title, &t.Description,
		&t.Status, &t.Priority, &t.CronExpr, &cronInt, &t.LastRunID, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	t.ProjectID = projID.String
	t.AgentID = agentID.String
	t.CronEnabled = cronInt != 0
	return &t, nil
}

// --- Task Runs & Steps ---

func (s *Store) CreateTaskRun(ctx context.Context, r *TaskRun) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Status == "" {
		r.Status = "queued"
	}
	if r.CreatedAt == "" {
		r.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task_runs (
			id, task_id, agent_id, status, lease_owner, lease_expires_at,
			iteration, result_text, error_text, started_at, finished_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.TaskID, r.AgentID, r.Status, r.LeaseOwner, r.LeaseExpiresAt,
		r.Iteration, r.ResultText, r.ErrorText, r.StartedAt, r.FinishedAt, r.CreatedAt)
	return err
}

func (s *Store) GetTaskRun(ctx context.Context, id string) (*TaskRun, error) {
	return scanTaskRun(s.db.QueryRowContext(ctx, `
		SELECT id, task_id, agent_id, status, lease_owner, lease_expires_at,
			iteration, result_text, error_text, started_at, finished_at, created_at
		FROM task_runs WHERE id = ?
	`, id))
}

func (s *Store) ListTaskRuns(ctx context.Context, taskID string) ([]TaskRun, error) {
	query := `
		SELECT id, task_id, agent_id, status, lease_owner, lease_expires_at,
			iteration, result_text, error_text, started_at, finished_at, created_at
		FROM task_runs`
	var args []any
	if taskID != "" {
		query += ` WHERE task_id = ?`
		args = append(args, taskID)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TaskRun
	for rows.Next() {
		r, err := scanTaskRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ClaimNextTaskRun atomically claims the highest-priority queued run.
// Returns (nil, nil) if no queued run is available.
func (s *Store) ClaimNextTaskRun(ctx context.Context, leaseOwner string, leaseTTL time.Duration) (*TaskRun, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var runID string
	err = tx.QueryRowContext(ctx, `
		SELECT tr.id
		FROM task_runs tr
		JOIN tasks t ON t.id = tr.task_id
		WHERE tr.status = 'queued'
		ORDER BY t.priority ASC, tr.created_at ASC
		LIMIT 1
	`).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	expStr := now.Add(leaseTTL).Format(time.RFC3339Nano)

	res, err := tx.ExecContext(ctx, `
		UPDATE task_runs
		SET status = 'running',
			lease_owner = ?,
			lease_expires_at = ?,
			started_at = CASE WHEN started_at = '' THEN ? ELSE started_at END
		WHERE id = ? AND status = 'queued'
	`, leaseOwner, expStr, nowStr, runID)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}

	run, err := scanTaskRun(tx.QueryRowContext(ctx, `
		SELECT id, task_id, agent_id, status, lease_owner, lease_expires_at,
			iteration, result_text, error_text, started_at, finished_at, created_at
		FROM task_runs WHERE id = ?
	`, runID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return run, nil
}

func (s *Store) RenewTaskRunLease(ctx context.Context, runID, leaseOwner string, leaseTTL time.Duration) error {
	expStr := time.Now().UTC().Add(leaseTTL).Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE task_runs
		SET lease_expires_at = ?
		WHERE id = ? AND lease_owner = ? AND status = 'running'
	`, expStr, runID, leaseOwner)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) UpdateTaskRunStatus(ctx context.Context, runID, status, resultText, errorText string, iteration int) error {
	var finishedAt string
	if status == "completed" || status == "failed" || status == "cancelled" {
		finishedAt = nowRFC3339()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE task_runs
		SET status = ?,
			result_text = ?,
			error_text = ?,
			iteration = ?,
			finished_at = CASE WHEN ? != '' THEN ? ELSE finished_at END,
			lease_owner = CASE WHEN ? IN ('completed', 'failed', 'cancelled', 'waiting_approval') THEN '' ELSE lease_owner END,
			lease_expires_at = CASE WHEN ? IN ('completed', 'failed', 'cancelled', 'waiting_approval') THEN '' ELSE lease_expires_at END
		WHERE id = ?
	`, status, resultText, errorText, iteration, finishedAt, finishedAt, status, status, runID)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) AddTaskRunStep(ctx context.Context, step *TaskRunStep) error {
	if step.ID == "" {
		step.ID = uuid.NewString()
	}
	if step.InputJSON == "" {
		step.InputJSON = "{}"
	}
	if step.OutputJSON == "" {
		step.OutputJSON = "{}"
	}
	if step.CreatedAt == "" {
		step.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task_run_steps (id, run_id, step_index, kind, name, input_json, output_json, error_text, duration_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, step.ID, step.RunID, step.StepIndex, step.Kind, step.Name, step.InputJSON, step.OutputJSON, step.ErrorText, step.DurationMs, step.CreatedAt)
	return err
}

func (s *Store) ListTaskRunSteps(ctx context.Context, runID string) ([]TaskRunStep, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, run_id, step_index, kind, name, input_json, output_json, error_text, duration_ms, created_at
		FROM task_run_steps WHERE run_id = ? ORDER BY step_index ASC
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TaskRunStep
	for rows.Next() {
		var st TaskRunStep
		if err := rows.Scan(&st.ID, &st.RunID, &st.StepIndex, &st.Kind, &st.Name, &st.InputJSON, &st.OutputJSON, &st.ErrorText, &st.DurationMs, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// RecoverStaleRuns re-queues any running task runs whose lease expired before now.
func (s *Store) RecoverStaleRuns(ctx context.Context, now time.Time) (int64, error) {
	nowStr := now.UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE task_runs
		SET status = 'queued', lease_owner = '', lease_expires_at = ''
		WHERE status = 'running' AND lease_expires_at != '' AND lease_expires_at < ?
	`, nowStr)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func scanTaskRun(rs rowScanner) (*TaskRun, error) {
	var r TaskRun
	err := rs.Scan(
		&r.ID, &r.TaskID, &r.AgentID, &r.Status, &r.LeaseOwner, &r.LeaseExpiresAt,
		&r.Iteration, &r.ResultText, &r.ErrorText, &r.StartedAt, &r.FinishedAt, &r.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// --- Tool Approvals ---

func (s *Store) CreateApproval(ctx context.Context, a *ToolApproval) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	if a.ParamsJSON == "" {
		a.ParamsJSON = "{}"
	}
	if a.Status == "" {
		a.Status = "pending"
	}
	if a.CreatedAt == "" {
		a.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tool_approvals (id, run_id, session_id, agent_id, tool_name, params_json, reason, status, decided_at, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, a.ID, a.RunID, a.SessionID, a.AgentID, a.ToolName, a.ParamsJSON, a.Reason, a.Status, a.DecidedAt, a.ExpiresAt, a.CreatedAt)
	return err
}

func (s *Store) GetApproval(ctx context.Context, id string) (*ToolApproval, error) {
	var a ToolApproval
	err := s.db.QueryRowContext(ctx, `
		SELECT id, run_id, session_id, agent_id, tool_name, params_json, reason, status, decided_at, expires_at, created_at
		FROM tool_approvals WHERE id = ?
	`, id).Scan(&a.ID, &a.RunID, &a.SessionID, &a.AgentID, &a.ToolName, &a.ParamsJSON, &a.Reason, &a.Status, &a.DecidedAt, &a.ExpiresAt, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListApprovals(ctx context.Context, status string) ([]ToolApproval, error) {
	query := `
		SELECT id, run_id, session_id, agent_id, tool_name, params_json, reason, status, decided_at, expires_at, created_at
		FROM tool_approvals`
	var args []any
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ToolApproval
	for rows.Next() {
		var a ToolApproval
		if err := rows.Scan(&a.ID, &a.RunID, &a.SessionID, &a.AgentID, &a.ToolName, &a.ParamsJSON, &a.Reason, &a.Status, &a.DecidedAt, &a.ExpiresAt, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) DecideApproval(ctx context.Context, id, status string) error {
	if status != "approved" && status != "denied" && status != "expired" {
		return fmt.Errorf("invalid approval decision status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE tool_approvals
		SET status = ?, decided_at = ?
		WHERE id = ? AND status = 'pending'
	`, status, nowRFC3339(), id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) MarkApprovalExecuted(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE tool_approvals SET status = 'executed' WHERE id = ? AND status = 'approved'
	`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

// --- Memories, Versions, Pinned Facts, Proposals, Handoffs, Capabilities, Place Settings ---

func (s *Store) CreateMemory(ctx context.Context, m *Memory) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Layer == "" {
		m.Layer = "factual"
	}
	if m.Importance == 0 {
		m.Importance = 5
	}
	if m.Source == "" {
		m.Source = "owner"
	}
	if m.Trust == "" {
		m.Trust = "verified"
	}
	if m.Status == "" {
		m.Status = "active"
	}
	if m.Version == 0 {
		m.Version = 1
	}
	now := nowRFC3339()
	if m.ValidFrom == "" {
		m.ValidFrom = now
	}
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	m.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memories (
			id, drawer_kind, drawer_key, topic_key, layer, content, importance,
			source, trust, status, valid_from, valid_to, superseded_by,
			embedding, embedding_model, embedding_dims, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, m.ID, m.DrawerKind, m.DrawerKey, m.TopicKey, m.Layer, m.Content, m.Importance,
		m.Source, m.Trust, m.Status, m.ValidFrom, m.ValidTo, m.SupersededBy,
		m.Embedding, m.EmbeddingModel, m.EmbeddingDims, m.Version, m.CreatedAt, m.UpdatedAt)
	return err
}

func (s *Store) GetMemory(ctx context.Context, id string) (*Memory, error) {
	return scanMemory(s.db.QueryRowContext(ctx, `
		SELECT id, drawer_kind, drawer_key, topic_key, layer, content, importance,
			source, trust, status, valid_from, valid_to, superseded_by,
			embedding, embedding_model, embedding_dims, version, created_at, updated_at
		FROM memories WHERE id = ?
	`, id))
}

func (s *Store) ListMemories(ctx context.Context, drawerKind, drawerKey, status string) ([]Memory, error) {
	var conds []string
	var args []any
	if drawerKind != "" {
		conds = append(conds, "drawer_kind = ?")
		args = append(args, drawerKind)
	}
	if drawerKey != "" {
		conds = append(conds, "drawer_key = ?")
		args = append(args, drawerKey)
	}
	if status != "" {
		conds = append(conds, "status = ?")
		args = append(args, status)
	}
	query := `
		SELECT id, drawer_kind, drawer_key, topic_key, layer, content, importance,
			source, trust, status, valid_from, valid_to, superseded_by,
			embedding, embedding_model, embedding_dims, version, created_at, updated_at
		FROM memories`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY importance DESC, updated_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) UpdateMemory(ctx context.Context, m *Memory) error {
	m.UpdatedAt = nowRFC3339()
	res, err := s.db.ExecContext(ctx, `
		UPDATE memories
		SET drawer_kind = ?, drawer_key = ?, topic_key = ?, layer = ?, content = ?,
			importance = ?, source = ?, trust = ?, status = ?, valid_from = ?, valid_to = ?,
			superseded_by = ?, embedding = ?, embedding_model = ?, embedding_dims = ?,
			version = ?, updated_at = ?
		WHERE id = ?
	`, m.DrawerKind, m.DrawerKey, m.TopicKey, m.Layer, m.Content,
		m.Importance, m.Source, m.Trust, m.Status, m.ValidFrom, m.ValidTo,
		m.SupersededBy, m.Embedding, m.EmbeddingModel, m.EmbeddingDims,
		m.Version, m.UpdatedAt, m.ID)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) DeleteMemory(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE memories SET status = 'deleted', updated_at = ? WHERE id = ?
	`, nowRFC3339(), id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func scanMemory(rs rowScanner) (*Memory, error) {
	var m Memory
	err := rs.Scan(
		&m.ID, &m.DrawerKind, &m.DrawerKey, &m.TopicKey, &m.Layer, &m.Content, &m.Importance,
		&m.Source, &m.Trust, &m.Status, &m.ValidFrom, &m.ValidTo, &m.SupersededBy,
		&m.Embedding, &m.EmbeddingModel, &m.EmbeddingDims, &m.Version, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) AddMemoryVersion(ctx context.Context, mv *MemoryVersion) error {
	if mv.ID == "" {
		mv.ID = uuid.NewString()
	}
	if mv.ChangedBy == "" {
		mv.ChangedBy = "owner"
	}
	if mv.CreatedAt == "" {
		mv.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memory_versions (id, memory_id, version, content, changed_by, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, mv.ID, mv.MemoryID, mv.Version, mv.Content, mv.ChangedBy, mv.Reason, mv.CreatedAt)
	return err
}

func (s *Store) ListMemoryVersions(ctx context.Context, memoryID string) ([]MemoryVersion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, memory_id, version, content, changed_by, reason, created_at
		FROM memory_versions WHERE memory_id = ? ORDER BY version DESC
	`, memoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemoryVersion
	for rows.Next() {
		var mv MemoryVersion
		if err := rows.Scan(&mv.ID, &mv.MemoryID, &mv.Version, &mv.Content, &mv.ChangedBy, &mv.Reason, &mv.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, mv)
	}
	return out, rows.Err()
}

func (s *Store) UpsertPinnedFact(ctx context.Context, f *PinnedFact) error {
	if f.ID == "" {
		f.ID = uuid.NewString()
	}
	now := nowRFC3339()
	if f.CreatedAt == "" {
		f.CreatedAt = now
	}
	f.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memory_pinned_facts (id, scope_kind, scope_key, content, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			scope_kind = excluded.scope_kind,
			scope_key = excluded.scope_key,
			content = excluded.content,
			updated_at = excluded.updated_at
	`, f.ID, f.ScopeKind, f.ScopeKey, f.Content, f.CreatedAt, f.UpdatedAt)
	return err
}

func (s *Store) ListPinnedFacts(ctx context.Context, scopeKind, scopeKey string) ([]PinnedFact, error) {
	var conds []string
	var args []any
	if scopeKind != "" {
		conds = append(conds, "scope_kind = ?")
		args = append(args, scopeKind)
	}
	if scopeKey != "" {
		conds = append(conds, "scope_key = ?")
		args = append(args, scopeKey)
	}
	query := `SELECT id, scope_kind, scope_key, content, created_at, updated_at FROM memory_pinned_facts`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at ASC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PinnedFact
	for rows.Next() {
		var f PinnedFact
		if err := rows.Scan(&f.ID, &f.ScopeKind, &f.ScopeKey, &f.Content, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) DeletePinnedFact(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_pinned_facts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) CreateMemoryProposal(ctx context.Context, p *MemoryProposal) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Source == "" {
		p.Source = "agent"
	}
	if p.Status == "" {
		p.Status = "pending"
	}
	if p.CreatedAt == "" {
		p.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memory_proposals (id, drawer_kind, drawer_key, topic_key, target_memory_id, content, reason, source, status, created_at, decided_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, p.ID, p.DrawerKind, p.DrawerKey, p.TopicKey, p.TargetMemoryID, p.Content, p.Reason, p.Source, p.Status, p.CreatedAt, p.DecidedAt)
	return err
}

func (s *Store) GetMemoryProposal(ctx context.Context, id string) (*MemoryProposal, error) {
	var p MemoryProposal
	err := s.db.QueryRowContext(ctx, `
		SELECT id, drawer_kind, drawer_key, topic_key, target_memory_id, content, reason, source, status, created_at, decided_at
		FROM memory_proposals WHERE id = ?
	`, id).Scan(&p.ID, &p.DrawerKind, &p.DrawerKey, &p.TopicKey, &p.TargetMemoryID, &p.Content, &p.Reason, &p.Source, &p.Status, &p.CreatedAt, &p.DecidedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) ListMemoryProposals(ctx context.Context, status string) ([]MemoryProposal, error) {
	query := `
		SELECT id, drawer_kind, drawer_key, topic_key, target_memory_id, content, reason, source, status, created_at, decided_at
		FROM memory_proposals`
	var args []any
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemoryProposal
	for rows.Next() {
		var p MemoryProposal
		if err := rows.Scan(&p.ID, &p.DrawerKind, &p.DrawerKey, &p.TopicKey, &p.TargetMemoryID, &p.Content, &p.Reason, &p.Source, &p.Status, &p.CreatedAt, &p.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DecideMemoryProposal(ctx context.Context, id, status string) error {
	if status != "approved" && status != "rejected" {
		return fmt.Errorf("invalid proposal decision status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE memory_proposals SET status = ?, decided_at = ? WHERE id = ? AND status = 'pending'
	`, status, nowRFC3339(), id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) CreateHandoff(ctx context.Context, h *Handoff) error {
	if h.ID == "" {
		h.ID = uuid.NewString()
	}
	if h.Source == "" {
		h.Source = "agent"
	}
	if h.DoneJSON == "" {
		h.DoneJSON = "[]"
	}
	if h.LeftJSON == "" {
		h.LeftJSON = "[]"
	}
	if h.NextJSON == "" {
		h.NextJSON = "[]"
	}
	if h.BlockersJSON == "" {
		h.BlockersJSON = "[]"
	}
	if h.FilesJSON == "" {
		h.FilesJSON = "[]"
	}
	if h.QuestionsJSON == "" {
		h.QuestionsJSON = "[]"
	}
	if h.CreatedAt == "" {
		h.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_handoffs (
			id, scope_kind, scope_id, agent_id, source,
			done_json, left_json, next_json, blockers_json, files_json, questions_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, h.ID, h.ScopeKind, h.ScopeID, h.AgentID, h.Source,
		h.DoneJSON, h.LeftJSON, h.NextJSON, h.BlockersJSON, h.FilesJSON, h.QuestionsJSON, h.CreatedAt)
	return err
}

func (s *Store) ListHandoffs(ctx context.Context, scopeKind, scopeID string) ([]Handoff, error) {
	var conds []string
	var args []any
	if scopeKind != "" {
		conds = append(conds, "scope_kind = ?")
		args = append(args, scopeKind)
	}
	if scopeID != "" {
		conds = append(conds, "scope_id = ?")
		args = append(args, scopeID)
	}
	query := `
		SELECT id, scope_kind, scope_id, agent_id, source,
			done_json, left_json, next_json, blockers_json, files_json, questions_json, created_at
		FROM agent_handoffs`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Handoff
	for rows.Next() {
		var h Handoff
		if err := rows.Scan(&h.ID, &h.ScopeKind, &h.ScopeID, &h.AgentID, &h.Source,
			&h.DoneJSON, &h.LeftJSON, &h.NextJSON, &h.BlockersJSON, &h.FilesJSON, &h.QuestionsJSON, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) CreateSessionCapability(ctx context.Context, c *SessionCapability) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.ScopesJSON == "" {
		c.ScopesJSON = "[]"
	}
	if c.CreatedAt == "" {
		c.CreatedAt = nowRFC3339()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO session_capabilities (id, token_hash, project_id, agent_id, client_name, scopes_json, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, c.ID, c.TokenHash, c.ProjectID, c.AgentID, c.ClientName, c.ScopesJSON, c.ExpiresAt, c.RevokedAt, c.CreatedAt)
	return err
}

func (s *Store) GetSessionCapabilityByHash(ctx context.Context, tokenHash string) (*SessionCapability, error) {
	var c SessionCapability
	err := s.db.QueryRowContext(ctx, `
		SELECT id, token_hash, project_id, agent_id, client_name, scopes_json, expires_at, revoked_at, created_at
		FROM session_capabilities WHERE token_hash = ?
	`, tokenHash).Scan(&c.ID, &c.TokenHash, &c.ProjectID, &c.AgentID, &c.ClientName, &c.ScopesJSON, &c.ExpiresAt, &c.RevokedAt, &c.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) ListSessionCapabilities(ctx context.Context, projectID string) ([]SessionCapability, error) {
	query := `
		SELECT id, token_hash, project_id, agent_id, client_name, scopes_json, expires_at, revoked_at, created_at
		FROM session_capabilities`
	var args []any
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SessionCapability
	for rows.Next() {
		var c SessionCapability
		if err := rows.Scan(&c.ID, &c.TokenHash, &c.ProjectID, &c.AgentID, &c.ClientName, &c.ScopesJSON, &c.ExpiresAt, &c.RevokedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RevokeSessionCapability(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE session_capabilities SET revoked_at = ? WHERE id = ? AND revoked_at = ''
	`, nowRFC3339(), id)
	if err != nil {
		return err
	}
	return checkRowsAffected(res)
}

func (s *Store) GetMemoryPlaceSetting(ctx context.Context, drawerKind, drawerKey string) (*MemoryPlaceSetting, error) {
	var mps MemoryPlaceSetting
	var localInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT drawer_kind, drawer_key, local_only
		FROM memory_place_settings WHERE drawer_kind = ? AND drawer_key = ?
	`, drawerKind, drawerKey).Scan(&mps.DrawerKind, &mps.DrawerKey, &localInt)
	if err != nil {
		return nil, err
	}
	mps.LocalOnly = localInt != 0
	return &mps, nil
}

func (s *Store) SetMemoryPlaceSetting(ctx context.Context, drawerKind, drawerKey string, localOnly bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memory_place_settings (drawer_kind, drawer_key, local_only)
		VALUES (?, ?, ?)
		ON CONFLICT(drawer_kind, drawer_key) DO UPDATE SET local_only = excluded.local_only
	`, drawerKind, drawerKey, boolToInt(localOnly))
	return err
}

func (s *Store) ListMemoryPlaceSettings(ctx context.Context) ([]MemoryPlaceSetting, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT drawer_kind, drawer_key, local_only FROM memory_place_settings ORDER BY drawer_kind, drawer_key
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemoryPlaceSetting
	for rows.Next() {
		var mps MemoryPlaceSetting
		var localInt int
		if err := rows.Scan(&mps.DrawerKind, &mps.DrawerKey, &localInt); err != nil {
			return nil, err
		}
		mps.LocalOnly = localInt != 0
		out = append(out, mps)
	}
	return out, rows.Err()
}

func checkRowsAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
