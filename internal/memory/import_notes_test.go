package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestImportTextToProposals_SplitsRedactsAndNeverWritesMemories(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	raw := `
# Architecture Overview

short line

---

Kestrel uses SQLite in WAL mode with pure-Go modernc.org/sqlite for zero-CGO builds.

## Credentials & Deployment

Never commit AWS keys like AKIAIOSFODNN7EXAMPLE or GitHub tokens ghp_1234567890abcdefghij1234567890 into git.

ok

The daemon listens on localhost:18789 and binds capability tokens to projects.
`

	rep, err := ImportTextToProposals(ctx, store, "project", "proj-1", "README.md", raw)
	if err != nil {
		t.Fatalf("ImportTextToProposals: %v", err)
	}
	if rep.ProposalsCreated != 3 {
		t.Fatalf("expected 3 proposals created, got %d", rep.ProposalsCreated)
	}
	if rep.SecretsRedacted != 2 {
		t.Fatalf("expected 2 secret types redacted, got %d", rep.SecretsRedacted)
	}

	// Verify proposals are pending in memory_proposals.
	proposals, err := store.ListMemoryProposals(ctx, "pending")
	if err != nil {
		t.Fatalf("ListMemoryProposals: %v", err)
	}
	if len(proposals) != 3 {
		t.Fatalf("expected 3 pending proposals, got %d", len(proposals))
	}

	var foundCreds bool
	for _, p := range proposals {
		if p.DrawerKind != "project" || p.DrawerKey != "proj-1" || p.Status != "pending" {
			t.Fatalf("unexpected proposal metadata: %+v", p)
		}
		if strings.Contains(p.Content, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(p.Content, "ghp_1234567890") {
			t.Fatalf("secret was not redacted: %q", p.Content)
		}
		if p.TopicKey == "credentials_deployment" && strings.Contains(p.Content, "[REDACTED:") {
			foundCreds = true
			if !strings.Contains(p.Content, "[REDACTED:aws_access_key]") || !strings.Contains(p.Content, "[REDACTED:github_token]") {
				t.Fatalf("expected redaction markers in %q", p.Content)
			}
		}
	}
	if !foundCreds {
		t.Fatalf("expected proposal with topic_key credentials_deployment")
	}

	// Verify nothing was written directly to memories.
	mems, err := store.ListMemories(ctx, "", "", "")
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if len(mems) != 0 {
		t.Fatalf("expected 0 memories written directly, got %d", len(mems))
	}
}

func TestImportTextToProposals_CapsAt50AndValidatesInputs(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	var b strings.Builder
	for i := 0; i < 65; i++ {
		fmt.Fprintf(&b, "This is imported note paragraph number %02d with enough length.\n\n", i)
	}

	rep, err := ImportTextToProposals(ctx, store, "", "proj-cap", "bulk.md", b.String())
	if err != nil {
		t.Fatalf("ImportTextToProposals: %v", err)
	}
	if rep.ProposalsCreated != 50 {
		t.Fatalf("expected cap at 50 proposals, got %d", rep.ProposalsCreated)
	}

	if _, err := ImportTextToProposals(ctx, nil, "project", "p", "s", "long enough note content here"); err == nil {
		t.Fatalf("expected error for nil store")
	}
	if _, err := ImportTextToProposals(ctx, store, "invalid_kind", "p", "s", "long enough note content here"); err == nil {
		t.Fatalf("expected error for invalid drawerKind")
	}
}
