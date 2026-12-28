package memory

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func newTestStore(t *testing.T) *db.Store {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	store, err := db.Open(":memory:", key)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

type mockEmbedder struct {
	model string
	calls int
	err   error
	fn    func(text string) []float32
}

func (m *mockEmbedder) Model() string { return m.model }

func (m *mockEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = m.fn(t)
	}
	return out, nil
}

func TestRedactSecrets(t *testing.T) {
	pemKey := "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA1234567890\n-----END RSA PRIVATE KEY-----"
	cases := []struct {
		name     string
		input    string
		wantType string
	}{
		{"pem", pemKey, "pem_private_key"},
		{"aws_access", "key=AKIAIOSFODNN7EXAMPLE", "aws_access_key"},
		{"aws_secret", "aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "aws_secret_key"},
		{"anthropic", "sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456", "anthropic_api_key"},
		{"openai", "sk-proj-abcdefghijklmnopqrstuvwxyz123456", "openai_api_key"},
		{"github_pat", "ghp_1234567890abcdef1234567890abcdef1234", "github_token"},
		{"github_fine", "github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "github_token"},
		{"gitlab", "glpat-abcdefghijklmnopqrst", "gitlab_token"},
		{"slack_bot", "xoxb-1234567890-1234567890-abcdef", "slack_token"},
		{"slack_webhook", "https://hooks.slack.com/services/T00000000/B00000000/XXXXXXXXXXXXXXXXXXXXXXXX", "slack_webhook"},
		{"stripe", "sk_live_51AbcDefGhiJklMnoPqrStuVw", "stripe_key"},
		{"google", "AIzaSyDaGmWKa4JsXZ-HjGw7ISLn_3namBGew1x", "google_api_key"},
		{"hf", "hf_abcdefghijklmnopqrstuvwxyz1234", "huggingface_token"},
		{"npm", "npm_abcdefghijklmnopqrstuvwxyz1234", "npm_token"},
		{"pypi", "pypi-AgEIcHlwaS5vcmcCJGNhM2I1ZTI2", "pypi_token"},
		{"sendgrid", "SG.abcdefghijklmnop.qrstuvwxyz123456", "sendgrid_key"},
		{"twilio", "SK0123456789abcdef0123456789abcdef", "twilio_key"},
		{"discord", "https://discord.com/api/webhooks/123456789012345678/abcdefghijklmnopqrstuvwxyz", "discord_webhook"},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "jwt"},
		{"bearer", "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456", "bearer_token"},
		{"basic_url", "https://admin:supersecret@db.internal:5432/prod", "basic_auth_url"},
		{"priv_assign", "signing_key=my_very_secret_signing_value", "private_key_assignment"},
		{"api_assign", "api_key=\"super_secret_api_key_123\"", "api_key_assignment"},
		{"pwd_assign", "password=hunter2", "password_assignment"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			redacted, types := RedactSecrets(tc.input)
			wantTag := "[REDACTED:" + tc.wantType + "]"
			if !strings.Contains(redacted, wantTag) {
				t.Fatalf("expected %q in redacted %q", wantTag, redacted)
			}
			found := false
			for _, ft := range types {
				if ft == tc.wantType {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected type %q in foundTypes %v", tc.wantType, types)
			}
		})
	}

	clean := "Go 1.23 uses modernc.org/sqlite for WAL storage on port 8080."
	redacted, types := RedactSecrets(clean)
	if redacted != clean || len(types) != 0 {
		t.Fatalf("unexpected redaction on clean text: %q %v", redacted, types)
	}
}

func TestEmbedServiceAndVectorCodec(t *testing.T) {
	v := HashEmbed("SQLite WAL mode and hybrid BM25 search")
	if len(v) != HashEmbedDims {
		t.Fatalf("expected %d dims, got %d", HashEmbedDims, len(v))
	}
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if math.Abs(math.Sqrt(norm)-1.0) > 1e-5 {
		t.Fatalf("expected unit vector, got norm %v", math.Sqrt(norm))
	}

	encoded := EncodeVector(v)
	decoded := DecodeVector(encoded)
	if len(decoded) != len(v) {
		t.Fatalf("decoded length mismatch: %d vs %d", len(decoded), len(v))
	}
	for i := range v {
		if v[i] != decoded[i] {
			t.Fatalf("mismatch at %d: %v vs %v", i, v[i], decoded[i])
		}
	}

	// Nil embedder falls back to hash-v2 and caches.
	svc := NewEmbedService(nil)
	v1, m1 := svc.Embed(context.Background(), "hello world")
	if m1 != HashEmbedModel || len(v1) != HashEmbedDims {
		t.Fatalf("unexpected fallback: model=%s len=%d", m1, len(v1))
	}

	// Mock embedder caches hits and falls back on error.
	me := &mockEmbedder{
		model: "qwen3-embedding:0.6b",
		fn:    func(s string) []float32 { return []float32{1, 0, 0, 0} },
	}
	svc2 := NewEmbedService(me)
	_, m2 := svc2.Embed(context.Background(), "cached query")
	_, m3 := svc2.Embed(context.Background(), "cached query")
	if m2 != "qwen3-embedding:0.6b" || m3 != "qwen3-embedding:0.6b" {
		t.Fatalf("unexpected model: %s %s", m2, m3)
	}
	if me.calls != 1 {
		t.Fatalf("expected 1 embedder call due to LRU cache, got %d", me.calls)
	}

	me.err = errors.New("ollama down")
	v4, m4 := svc2.Embed(context.Background(), "uncached query")
	if m4 != HashEmbedModel || len(v4) != HashEmbedDims {
		t.Fatalf("expected fallback to hash-v2 on error, got %s", m4)
	}
}

func TestHybridRecallRankingAndWorkingBoost(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	me := &mockEmbedder{
		model: "qwen3-embedding:0.6b",
		fn: func(s string) []float32 {
			if strings.Contains(strings.ToLower(s), "database") || strings.Contains(strings.ToLower(s), "sqlite") {
				return []float32{1, 0, 0, 0}
			}
			return []float32{0, 1, 0, 0}
		},
	}

	eng, err := NewEngine(store, me)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	_, err = eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		Layer:      "factual",
		Content:    "Use SQLite with WAL mode for local persistence",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save factual: %v", err)
	}

	_, err = eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		Layer:      "working",
		Content:    "Currently tuning SQLite database busy_timeout",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save working: %v", err)
	}

	_, err = eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		Layer:      "factual",
		Content:    "Prefer dark mode in the desktop UI",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save unrelated: %v", err)
	}

	hits, err := eng.Recall(ctx, RecallRequest{
		Query:        "SQLite database",
		IsLocalModel: true,
		Limit:        5,
	})
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 relevant hits (unrelated filtered by min score), got %d", len(hits))
	}
	if hits[0].Memory.Layer != "working" {
		t.Fatalf("expected working layer memory to rank first due to +0.05 boost, got %+v", hits[0])
	}
}

func TestDrawerIsolationAndLocalOnlyStripping(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	pPublic := &db.Project{ID: "proj-pub", Name: "Public", Slug: "pub", RootPath: t.TempDir(), LocalOnly: false}
	pPrivate := &db.Project{ID: "proj-priv", Name: "Private", Slug: "priv", RootPath: t.TempDir(), LocalOnly: true}
	if err := store.CreateProject(ctx, pPublic); err != nil {
		t.Fatalf("CreateProject pub: %v", err)
	}
	if err := store.CreateProject(ctx, pPrivate); err != nil {
		t.Fatalf("CreateProject priv: %v", err)
	}

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// Save memories in people (local_only=1 by default), private project, public project, and another project.
	for _, req := range []SaveRequest{
		{DrawerKind: "people", DrawerKey: "alice", Content: "Alice prefers morning standups", ForceDirect: true},
		{DrawerKind: "project", DrawerKey: "proj-priv", Content: "Secret internal roadmap for private project", ForceDirect: true},
		{DrawerKind: "project", DrawerKey: "proj-pub", Content: "Public project uses Go 1.23", ForceDirect: true},
		{DrawerKind: "project", DrawerKey: "proj-other", Content: "Other project uses Rust", ForceDirect: true},
	} {
		if _, err := eng.Save(ctx, req); err != nil {
			t.Fatalf("Save %s: %v", req.DrawerKind, err)
		}
	}

	// Cloud model querying proj-pub must NOT see people, proj-priv, or proj-other.
	cloudAllowed, err := eng.AuthorizedDrawers(ctx, "proj-pub", "", false)
	if err != nil {
		t.Fatalf("AuthorizedDrawers cloud: %v", err)
	}
	if cloudAllowed["people:*"] {
		t.Fatalf("expected people:* stripped for cloud model")
	}

	cloudPrivAllowed, err := eng.AuthorizedDrawers(ctx, "proj-priv", "", false)
	if err != nil {
		t.Fatalf("AuthorizedDrawers cloud priv: %v", err)
	}
	if cloudPrivAllowed["project:proj-priv"] {
		t.Fatalf("expected local_only project stripped for cloud model")
	}

	hits, err := eng.Recall(ctx, RecallRequest{
		Query:        "Alice Secret Public Other",
		ProjectID:    "proj-pub",
		IsLocalModel: false,
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("Recall cloud: %v", err)
	}
	for _, h := range hits {
		if h.Memory.DrawerKind == "people" || h.Memory.DrawerKey == "proj-priv" || h.Memory.DrawerKey == "proj-other" {
			t.Fatalf("cloud model leaked unauthorized memory: %+v", h.Memory)
		}
	}

	// Local model querying proj-priv sees people and proj-priv.
	localHits, err := eng.Recall(ctx, RecallRequest{
		Query:        "Alice Secret roadmap",
		ProjectID:    "proj-priv",
		IsLocalModel: true,
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("Recall local: %v", err)
	}
	if len(localHits) < 2 {
		t.Fatalf("expected local model to recall people + proj-priv, got %d hits", len(localHits))
	}

	// BuildProjectBrief refuses local-only project for cloud models.
	if _, err := eng.BuildProjectBrief(ctx, "proj-priv", false); !errors.Is(err, ErrLocalOnlyDenied) {
		t.Fatalf("expected ErrLocalOnlyDenied, got %v", err)
	}
	brief, err := eng.BuildProjectBrief(ctx, "proj-priv", true)
	if err != nil || !strings.Contains(brief, "Secret internal roadmap") {
		t.Fatalf("expected local model brief to succeed, err=%v", err)
	}
}

func TestTemporalSupersedingAndOptimisticLocking(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	r1, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		TopicKey:   "editor",
		Content:    "Primary editor is Neovim",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save v1: %v", err)
	}
	if r1.Memory.Version != 1 {
		t.Fatalf("expected version 1, got %d", r1.Memory.Version)
	}

	// Stale ExpectedVersion returns ErrVersionConflict.
	if _, err := eng.Save(ctx, SaveRequest{
		DrawerKind:      "owner",
		TopicKey:        "editor",
		Content:         "Primary editor is VS Code",
		ExpectedVersion: 99,
	}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	// Valid ExpectedVersion updates in place and bumps version.
	r2, err := eng.Save(ctx, SaveRequest{
		DrawerKind:      "owner",
		TopicKey:        "editor",
		Content:         "Primary editor is Zed",
		ExpectedVersion: 1,
		Reason:          "switched editor",
	})
	if err != nil {
		t.Fatalf("Save v2 in-place: %v", err)
	}
	if r2.Memory.Version != 2 || r2.Memory.ID != r1.Memory.ID {
		t.Fatalf("expected in-place v2, got v%d id=%s", r2.Memory.Version, r2.Memory.ID)
	}

	// Supersede creates new row v3 and marks old row replaced.
	m3, err := eng.Supersede(ctx, r2.Memory.ID, "Primary editor is Cursor", "owner", "AI workflow")
	if err != nil {
		t.Fatalf("Supersede: %v", err)
	}
	if m3.Version != 3 || m3.Status != "active" {
		t.Fatalf("expected active v3, got status=%s v%d", m3.Status, m3.Version)
	}

	oldRow, err := store.GetMemory(ctx, r2.Memory.ID)
	if err != nil {
		t.Fatalf("GetMemory old: %v", err)
	}
	if oldRow.Status != "replaced" || oldRow.SupersededBy != m3.ID || oldRow.ValidTo == "" {
		t.Fatalf("expected old row replaced with superseded_by=%s, got %+v", m3.ID, oldRow)
	}

	versions, err := store.ListMemoryVersions(ctx, r2.Memory.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("expected 2 memory_versions on old row, got %d (err=%v)", len(versions), err)
	}
}

func TestLearningTriageProposalsAndHandoffs(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// High importance from agent -> proposed, not written directly.
	res, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		TopicKey:   "deploy",
		Content:    "Always run migrations before deploying with sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456",
		Importance: 9,
		Source:     "agent",
	})
	if err != nil {
		t.Fatalf("Save agent high importance: %v", err)
	}
	if !res.Proposed || res.Proposal == nil {
		t.Fatalf("expected proposal, got %+v", res)
	}
	if !strings.Contains(res.Proposal.Content, "[REDACTED:anthropic_api_key]") {
		t.Fatalf("expected secret redacted in proposal, got %q", res.Proposal.Content)
	}

	// Approve proposal -> becomes active memory.
	approved, err := eng.ApproveProposal(ctx, res.Proposal.ID)
	if err != nil {
		t.Fatalf("ApproveProposal: %v", err)
	}
	if approved.Status != "active" || approved.Trust != "verified" {
		t.Fatalf("unexpected approved memory: %+v", approved)
	}

	// Contradiction on same TopicKey from coding_app -> proposed.
	res2, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		TopicKey:   "deploy",
		Content:    "Skip migrations on hotfix deploys",
		Importance: 5,
		Source:     "coding_app",
	})
	if err != nil {
		t.Fatalf("Save contradiction: %v", err)
	}
	if !res2.Proposed || res2.Proposal.TargetMemoryID != approved.ID {
		t.Fatalf("expected contradiction proposal targeting %s, got %+v", approved.ID, res2)
	}
	if err := eng.RejectProposal(ctx, res2.Proposal.ID); err != nil {
		t.Fatalf("RejectProposal: %v", err)
	}

	// WriteHandoff redacts secrets in JSON slices.
	h, err := eng.WriteHandoff(ctx, db.Handoff{
		ScopeKind: "project",
		ScopeID:   "p1",
		DoneJSON:  `["Configured token ghp_1234567890abcdef1234567890abcdef1234"]`,
		NextJSON:  `["Run integration tests"]`,
	})
	if err != nil {
		t.Fatalf("WriteHandoff: %v", err)
	}
	if !strings.Contains(h.DoneJSON, "[REDACTED:github_token]") {
		t.Fatalf("expected secret redacted in handoff, got %s", h.DoneJSON)
	}
	latest, err := eng.LatestHandoff(ctx, "project", "p1")
	if err != nil || latest.ID != h.ID {
		t.Fatalf("LatestHandoff mismatch: %+v err=%v", latest, err)
	}
}

func TestSafeWriteFileSyncProjectFilesAndWhereAppears(t *testing.T) {
	root := t.TempDir()

	// Reject traversal, absolute paths, NUL bytes, > 1 MB, and symlinks.
	if err := SafeWriteFile(root, "../escape.txt", []byte("x")); err == nil {
		t.Fatal("expected traversal error")
	}
	if err := SafeWriteFile(root, "/etc/passwd", []byte("x")); err == nil {
		t.Fatal("expected absolute path error")
	}
	if err := SafeWriteFile(root, "bad\x00.txt", []byte("x")); err == nil {
		t.Fatal("expected NUL byte error")
	}
	if err := SafeWriteFile(root, "big.bin", make([]byte, (1<<20)+1)); err == nil {
		t.Fatal("expected >1MB error")
	}

	symTarget := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(symTarget, 0o755); err != nil {
		t.Fatalf("mkdir symTarget: %v", err)
	}
	if err := os.Symlink(symTarget, filepath.Join(root, "linkdir")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := SafeWriteFile(root, "linkdir/file.txt", []byte("x")); err == nil {
		t.Fatal("expected symlink rejection")
	}

	// Setup project with .git and custom AGENTS.md + custom CLAUDE.md.
	if err := os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	userAgents := "# Custom Header\nKeep this user note.\n"
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(userAgents), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	customClaude := "# My Custom CLAUDE.md\nDo not overwrite.\n"
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte(customClaude), 0o644); err != nil {
		t.Fatalf("write CLAUDE.md: %v", err)
	}

	store := newTestStore(t)
	ctx := context.Background()
	proj := &db.Project{
		ID:        "proj-sync",
		Name:      "Kestrel",
		Slug:      "kestrel",
		RootPath:  root,
		SyncFiles: true,
	}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	saved, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "project",
		DrawerKey:  "proj-sync",
		Content:    "Use atomic rename for config writes",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	report, err := eng.SyncProjectFiles(ctx, "proj-sync")
	if err != nil {
		t.Fatalf("SyncProjectFiles: %v", err)
	}
	if len(report.SkippedFiles) != 1 || report.SkippedFiles[0] != "CLAUDE.md" {
		t.Fatalf("expected CLAUDE.md skipped, got %v", report.SkippedFiles)
	}

	// Verify AGENTS.md preserved user note and contains managed block.
	agentsBytes, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	agentsStr := string(agentsBytes)
	if !strings.Contains(agentsStr, "Keep this user note.") || !strings.Contains(agentsStr, kestrelStartMarker) {
		t.Fatalf("unexpected AGENTS.md:\n%s", agentsStr)
	}

	// Verify GEMINI.md was written with @AGENTS.md pointer.
	geminiBytes, err := os.ReadFile(filepath.Join(root, "GEMINI.md"))
	if err != nil || !strings.Contains(string(geminiBytes), "@AGENTS.md") {
		t.Fatalf("expected GEMINI.md pointer, err=%v content=%q", err, string(geminiBytes))
	}

	// Verify .git/info/exclude contains .kestrel/.
	excludeBytes, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil || !strings.Contains(string(excludeBytes), ".kestrel/") {
		t.Fatalf("expected .kestrel/ in .git/info/exclude, err=%v content=%q", err, string(excludeBytes))
	}

	// Verify WhereAppears finds the memory in both .kestrel/brief.md and AGENTS.md.
	occ, err := eng.WhereAppears(ctx, "proj-sync", saved.Memory.ID)
	if err != nil {
		t.Fatalf("WhereAppears: %v", err)
	}
	if len(occ) != 2 {
		t.Fatalf("expected 2 occurrences (brief.md + AGENTS.md), got %d: %+v", len(occ), occ)
	}
	expectedMarker := fmt.Sprintf("<!-- kestrel:m=%s v=1 -->", saved.Memory.ID)
	if !strings.Contains(occ[0].Text, expectedMarker) {
		t.Fatalf("expected marker %q in %q", expectedMarker, occ[0].Text)
	}
}

func TestSaveAutoPopulatesMemoryGraph(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	res, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		Content:    "Kestrel uses SQLite and Ollama for local inference.",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	graph, err := eng.GetMemoryGraph(ctx)
	if err != nil {
		t.Fatalf("GetMemoryGraph: %v", err)
	}
	edges, ok := graph["edges"].([]map[string]any)
	if !ok || len(edges) == 0 {
		t.Fatalf("expected graph edges auto-populated on Save, got %+v", graph)
	}
	foundSource := false
	for _, edge := range edges {
		if edge["source"] == res.Memory.ID {
			foundSource = true
			break
		}
	}
	if !foundSource {
		t.Fatalf("expected edge from saved memory %s, got %+v", res.Memory.ID, edges)
	}
}

func TestRecallWithHistoryRewritesFollowUp(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	_, err = eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		Content:    "Redis cache cluster failed due to maxmemory eviction policy.",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Without history, "Why did it fail?" has no overlap with "Redis".
	noHist, err := eng.Recall(ctx, RecallRequest{
		Query:        "Why did it fail?",
		IsLocalModel: true,
		Limit:        5,
	})
	if err != nil {
		t.Fatalf("Recall without history: %v", err)
	}
	if len(noHist) != 0 {
		t.Fatalf("expected 0 hits without history, got %d", len(noHist))
	}

	// With history mentioning Redis, Recall rewrites the follow-up query and finds it.
	withHist, err := eng.Recall(ctx, RecallRequest{
		Query:        "Why did it fail?",
		History:      []string{"We noticed errors on the Redis cluster."},
		IsLocalModel: true,
		Limit:        5,
	})
	if err != nil {
		t.Fatalf("Recall with history: %v", err)
	}
	if len(withHist) == 0 || !strings.Contains(withHist[0].Memory.Content, "Redis") {
		t.Fatalf("expected Redis memory via follow-up rewrite, got %+v", withHist)
	}
}

func TestRecallTemporalReplacedVisibility(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	v1, err := eng.Save(ctx, SaveRequest{
		DrawerKind: "owner",
		TopicKey:   "database",
		Content:    "We use MySQL as our primary database.",
		Source:     "owner",
	})
	if err != nil {
		t.Fatalf("Save v1: %v", err)
	}

	v2, err := eng.Supersede(ctx, v1.Memory.ID, "We use PostgreSQL as our primary database.", "owner", "migrated")
	if err != nil {
		t.Fatalf("Supersede: %v", err)
	}

	// "now" query must hide the replaced MySQL memory.
	nowHits, err := eng.Recall(ctx, RecallRequest{
		Query:        "what database do we use now?",
		IsLocalModel: true,
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("Recall now: %v", err)
	}
	for _, h := range nowHits {
		if h.Memory.ID == v1.Memory.ID || h.Memory.Status == "replaced" {
			t.Fatalf("expected replaced memory hidden for now query, got %+v", h.Memory)
		}
	}
	if len(nowHits) == 0 || nowHits[0].Memory.ID != v2.ID {
		t.Fatalf("expected active PostgreSQL memory for now query, got %+v", nowHits)
	}

	// Past-tense query must surface the replaced MySQL memory and boost it above active.
	pastHits, err := eng.Recall(ctx, RecallRequest{
		Query:        "what did we use previously?",
		IsLocalModel: true,
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("Recall past: %v", err)
	}
	foundReplaced := false
	for _, h := range pastHits {
		if h.Memory.ID == v1.Memory.ID && h.Memory.Status == "replaced" {
			foundReplaced = true
			break
		}
	}
	if !foundReplaced {
		t.Fatalf("expected replaced MySQL memory surfaced for past query, got %+v", pastHits)
	}
	if pastHits[0].Memory.ID != v1.Memory.ID {
		t.Fatalf("expected replaced memory to rank first on past query, got %+v", pastHits[0].Memory)
	}

	// Reloading a fresh Engine from store must also load replaced memories.
	eng2, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine reload: %v", err)
	}
	reloadedPast, err := eng2.Recall(ctx, RecallRequest{
		Query:        "what did we use previously?",
		IsLocalModel: true,
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("Recall past after reload: %v", err)
	}
	if len(reloadedPast) == 0 || reloadedPast[0].Memory.ID != v1.Memory.ID {
		t.Fatalf("expected replaced memory surfaced first after reload, got %+v", reloadedPast)
	}
}
