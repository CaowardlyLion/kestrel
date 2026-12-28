package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func createTestProject(t *testing.T, store *db.Store, name, root string, localOnly bool) *db.Project {
	t.Helper()
	p := &db.Project{
		Name:      name,
		RootPath:  root,
		LocalOnly: localOnly,
	}
	if err := store.CreateProject(context.Background(), p); err != nil {
		t.Fatalf("create project: %v", err)
	}
	return p
}

func TestIndexProjectDocs_IndexingUnchangedDeleteAndSecretRedaction(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}

	root := t.TempDir()

	// Markdown file with multiple headings and a secret.
	readme := `# Overview
Kestrel is a local-first assistant.

## Credentials
Deploy key is sk-proj-abcdefghijklmnopqrstuvwxyz123456 and must not leak.
`
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(readme), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}

	// Subdirectory with JSON config and unsupported .go file.
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "config.json"), []byte(`{"port": 8080, "mode": "local"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	// Oversized file (> 2 MB) should be skipped.
	big := strings.Repeat("a", (2<<20)+10)
	if err := os.WriteFile(filepath.Join(root, "huge.txt"), []byte(big), 0o600); err != nil {
		t.Fatalf("write huge.txt: %v", err)
	}

	proj := createTestProject(t, store, "docs-proj", root, false)

	// 1. Initial index
	rep1, err := eng.IndexProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("IndexProjectDocs #1: %v", err)
	}
	if rep1.FilesScanned != 3 {
		t.Fatalf("expected FilesScanned=3, got %d", rep1.FilesScanned)
	}
	if rep1.FilesIndexed != 2 {
		t.Fatalf("expected FilesIndexed=2, got %d", rep1.FilesIndexed)
	}
	if rep1.FilesSkipped != 1 {
		t.Fatalf("expected FilesSkipped=1 (huge.txt), got %d", rep1.FilesSkipped)
	}
	if rep1.ChunksStored != 3 {
		t.Fatalf("expected ChunksStored=3 (2 md sections + 1 json), got %d", rep1.ChunksStored)
	}
	if rep1.FilesRemoved != 0 {
		t.Fatalf("expected FilesRemoved=0, got %d", rep1.FilesRemoved)
	}

	// Verify ListProjectDocs
	docs, err := eng.ListProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("ListProjectDocs: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 listed docs, got %d", len(docs))
	}
	if docs[0]["rel_path"] != "README.md" || docs[0]["chunk_count"] != 2 {
		t.Fatalf("unexpected first doc entry: %#v", docs[0])
	}
	if docs[1]["rel_path"] != "docs/config.json" || docs[1]["chunk_count"] != 1 {
		t.Fatalf("unexpected second doc entry: %#v", docs[1])
	}

	// Verify secret redaction in stored chunks
	var rawCount int
	if err := store.DB().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM doc_chunks WHERE project_id = ? AND content LIKE '%sk-proj-%'`,
		proj.ID,
	).Scan(&rawCount); err != nil {
		t.Fatalf("query raw secret: %v", err)
	}
	if rawCount != 0 {
		t.Fatalf("expected 0 chunks with raw secret, got %d", rawCount)
	}

	var redactedCount int
	if err := store.DB().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM doc_chunks WHERE project_id = ? AND content LIKE '%[REDACTED:openai_api_key]%'`,
		proj.ID,
	).Scan(&redactedCount); err != nil {
		t.Fatalf("query redacted secret: %v", err)
	}
	if redactedCount != 1 {
		t.Fatalf("expected 1 chunk with redacted secret, got %d", redactedCount)
	}

	// 2. Re-index unchanged files -> all skipped
	rep2, err := eng.IndexProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("IndexProjectDocs #2: %v", err)
	}
	if rep2.FilesIndexed != 0 || rep2.FilesSkipped != 3 || rep2.FilesRemoved != 0 {
		t.Fatalf("expected unchanged skip on #2, got %+v", rep2)
	}

	// 3. Delete docs/config.json -> removed on re-index
	if err := os.Remove(filepath.Join(root, "docs", "config.json")); err != nil {
		t.Fatalf("remove config.json: %v", err)
	}
	rep3, err := eng.IndexProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("IndexProjectDocs #3: %v", err)
	}
	if rep3.FilesRemoved != 1 {
		t.Fatalf("expected FilesRemoved=1, got %d", rep3.FilesRemoved)
	}
	docsAfter, err := eng.ListProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("ListProjectDocs after delete: %v", err)
	}
	if len(docsAfter) != 1 || docsAfter[0]["rel_path"] != "README.md" {
		t.Fatalf("expected only README.md remaining, got %#v", docsAfter)
	}
}

func TestIndexProjectDocs_SkipsHiddenDirsAndSymlinks(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}

	root := t.TempDir()
	outside := t.TempDir()

	// Valid file
	if err := os.WriteFile(filepath.Join(root, "guide.md"), []byte("# Guide\nHello world.\n"), 0o600); err != nil {
		t.Fatalf("write guide.md: %v", err)
	}
	// Hidden file
	if err := os.WriteFile(filepath.Join(root, ".secret.md"), []byte("hidden file"), 0o600); err != nil {
		t.Fatalf("write .secret.md: %v", err)
	}
	// Excluded dirs: .git, node_modules, .kestrel, .hidden
	for _, dir := range []string{".git", "node_modules", ".kestrel", ".hidden"} {
		d := filepath.Join(root, dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(d, "ignored.md"), []byte("should be skipped"), 0o600); err != nil {
			t.Fatalf("write ignored.md in %s: %v", dir, err)
		}
	}

	// Symlinked file & symlinked dir pointing outside root
	outsideFile := filepath.Join(outside, "leak.md")
	if err := os.WriteFile(outsideFile, []byte("outside secret"), 0o600); err != nil {
		t.Fatalf("write outside leak.md: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "link.md")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("dir symlinks not supported: %v", err)
	}

	proj := createTestProject(t, store, "skip-proj", root, false)
	rep, err := eng.IndexProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("IndexProjectDocs: %v", err)
	}
	if rep.FilesScanned != 1 || rep.FilesIndexed != 1 {
		t.Fatalf("expected only guide.md scanned/indexed, got %+v", rep)
	}

	docs, err := eng.ListProjectDocs(ctx, proj.ID)
	if err != nil {
		t.Fatalf("ListProjectDocs: %v", err)
	}
	if len(docs) != 1 || docs[0]["rel_path"] != "guide.md" {
		t.Fatalf("expected only guide.md in docs, got %#v", docs)
	}
}

func TestSearchProjectDocs_LocalOnlyAndRanking(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	// Mock embedder that aligns "sqlite" / "database" queries with the database chunk.
	mock := &mockEmbedder{
		model: "test-embed-v1",
		fn: func(text string) []float32 {
			lower := strings.ToLower(text)
			if strings.Contains(lower, "sqlite") || strings.Contains(lower, "database") {
				return []float32{1, 0, 0}
			}
			if strings.Contains(lower, "docker") || strings.Contains(lower, "container") {
				return []float32{0, 1, 0}
			}
			return []float32{0, 0, 1}
		},
	}

	eng, err := NewEngine(store, mock)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}

	root := t.TempDir()
	arch := `# Storage Engine
Kestrel uses SQLite with WAL mode and pure-Go modernc.org/sqlite for database persistence.

# Deployment
Use Docker containers for isolated deployment builds.
`
	if err := os.WriteFile(filepath.Join(root, "ARCH.md"), []byte(arch), 0o600); err != nil {
		t.Fatalf("write ARCH.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "NOTES.txt"), []byte("General meeting notes about coffee and snacks."), 0o600); err != nil {
		t.Fatalf("write NOTES.txt: %v", err)
	}

	// Local-only project
	proj := createTestProject(t, store, "private-proj", root, true)
	if _, err := eng.IndexProjectDocs(ctx, proj.ID); err != nil {
		t.Fatalf("IndexProjectDocs: %v", err)
	}

	// Cloud model must be denied
	if _, err := eng.SearchProjectDocs(ctx, proj.ID, "sqlite database", false, 5); !errors.Is(err, ErrLocalOnlyDenied) {
		t.Fatalf("expected ErrLocalOnlyDenied for cloud model, got %v", err)
	}

	// Local model succeeds and ranks Storage Engine chunk first
	hits, err := eng.SearchProjectDocs(ctx, proj.ID, "sqlite database", true, 2)
	if err != nil {
		t.Fatalf("SearchProjectDocs local: %v", err)
	}
	if len(hits) == 0 {
		t.Fatalf("expected non-empty search hits")
	}
	if hits[0].Heading != "Storage Engine" || hits[0].RelPath != "ARCH.md" {
		t.Fatalf("expected Storage Engine chunk first, got %+v", hits[0])
	}
	if hits[0].Score <= 0 {
		t.Fatalf("expected positive score, got %f", hits[0].Score)
	}
	if len(hits) > 2 {
		t.Fatalf("expected at most limit=2 hits, got %d", len(hits))
	}
}
