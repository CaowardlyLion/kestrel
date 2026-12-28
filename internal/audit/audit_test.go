package audit

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestLoggerLogAndList(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	logger := New(db)

	if err := logger.Log(ctx, "auth", "login", "", "user-1", map[string]any{"ip": "127.0.0.1"}); err != nil {
		t.Fatalf("log auth: %v", err)
	}
	if err := logger.Log(ctx, "tool", "exec", "agent-1", "shell", map[string]any{"exit": 0}); err != nil {
		t.Fatalf("log tool: %v", err)
	}
	if err := logger.Log(ctx, "auth", "logout", "owner", "user-1", nil); err != nil {
		t.Fatalf("log auth 2: %v", err)
	}

	all, err := logger.List(ctx, "", 10)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(all))
	}
	if all[0].Action != "logout" || all[0].Actor != "owner" {
		t.Fatalf("unexpected newest entry: %+v", all[0])
	}
	if all[2].Actor != "owner" || all[2].Details["ip"] != "127.0.0.1" {
		t.Fatalf("unexpected oldest entry: %+v", all[2])
	}

	authOnly, err := logger.List(ctx, "auth", 10)
	if err != nil {
		t.Fatalf("list auth: %v", err)
	}
	if len(authOnly) != 2 {
		t.Fatalf("expected 2 auth entries, got %d", len(authOnly))
	}
	for _, e := range authOnly {
		if e.Category != "auth" {
			t.Fatalf("unexpected category %q", e.Category)
		}
	}

	limited, err := logger.List(ctx, "", 1)
	if err != nil {
		t.Fatalf("list limit 1: %v", err)
	}
	if len(limited) != 1 || limited[0].Action != "logout" {
		t.Fatalf("unexpected limited result: %+v", limited)
	}
}

func TestLoggerValidation(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	logger := New(db)

	if err := logger.Log(ctx, "", "action", "owner", "", nil); err == nil {
		t.Fatal("expected error for empty category")
	}
	if err := logger.Log(ctx, "cat", "", "owner", "", nil); err == nil {
		t.Fatal("expected error for empty action")
	}
}
