package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

const createAuditTableSQL = `
CREATE TABLE IF NOT EXISTS audit_logs (
	id TEXT PRIMARY KEY,
	category TEXT NOT NULL,
	action TEXT NOT NULL,
	actor TEXT NOT NULL DEFAULT 'owner',
	target_id TEXT NOT NULL DEFAULT '',
	details_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at);
`

// Entry represents a single persisted audit log record.
type Entry struct {
	ID          string         `json:"id"`
	Category    string         `json:"category"`
	Action      string         `json:"action"`
	Actor       string         `json:"actor"`
	TargetID    string         `json:"target_id"`
	Details     map[string]any `json:"details"`
	DetailsJSON string         `json:"details_json,omitempty"`
	CreatedAt   string         `json:"created_at"`
}

// Logger writes and queries structured audit events in SQLite.
type Logger struct {
	db       *sql.DB
	initOnce sync.Once
	initErr  error
}

// New creates a Logger backed by db and ensures the audit_logs table exists.
func New(db *sql.DB) *Logger {
	l := &Logger{db: db}
	if db != nil {
		_ = l.ensureTable(context.Background())
	}
	return l
}

func (l *Logger) ensureTable(ctx context.Context) error {
	if l == nil || l.db == nil {
		return errors.New("audit logger: nil db")
	}
	l.initOnce.Do(func() {
		_, l.initErr = l.db.ExecContext(ctx, createAuditTableSQL)
	})
	return l.initErr
}

// Log records an audit event in audit_logs.
func (l *Logger) Log(ctx context.Context, category, action, actor, targetID string, details map[string]any) error {
	if err := l.ensureTable(ctx); err != nil {
		return err
	}
	if category == "" {
		return errors.New("audit log: category is required")
	}
	if action == "" {
		return errors.New("audit log: action is required")
	}
	if actor == "" {
		actor = "owner"
	}

	detailsJSON := "{}"
	if len(details) > 0 {
		b, err := json.Marshal(details)
		if err != nil {
			return fmt.Errorf("audit log: marshal details: %w", err)
		}
		detailsJSON = string(b)
	}

	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)

	_, err := l.db.ExecContext(ctx, `
		INSERT INTO audit_logs (id, category, action, actor, target_id, details_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, id, category, action, actor, targetID, detailsJSON, now)
	if err != nil {
		return fmt.Errorf("audit log: insert: %w", err)
	}
	return nil
}

// List returns the most recent audit entries, optionally filtered by category.
func (l *Logger) List(ctx context.Context, category string, limit int) ([]Entry, error) {
	if err := l.ensureTable(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}

	var (
		rows *sql.Rows
		err  error
	)
	if category != "" {
		rows, err = l.db.QueryContext(ctx, `
			SELECT id, category, action, actor, target_id, details_json, created_at
			FROM audit_logs
			WHERE category = ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		`, category, limit)
	} else {
		rows, err = l.db.QueryContext(ctx, `
			SELECT id, category, action, actor, target_id, details_json, created_at
			FROM audit_logs
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("audit log: query: %w", err)
	}
	defer rows.Close()

	var entries []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Category, &e.Action, &e.Actor, &e.TargetID, &e.DetailsJSON, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("audit log: scan: %w", err)
		}
		e.Details = map[string]any{}
		if e.DetailsJSON != "" {
			if err := json.Unmarshal([]byte(e.DetailsJSON), &e.Details); err != nil {
				e.Details = map[string]any{"raw": e.DetailsJSON}
			}
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit log: rows: %w", err)
	}
	return entries, nil
}
