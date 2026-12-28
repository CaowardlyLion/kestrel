package memory

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func buildSyntheticZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractOfficeText(t *testing.T) {
	t.Run("docx", func(t *testing.T) {
		data := buildSyntheticZip(t, map[string]string{
			"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Kestrel Architecture</w:t></w:r></w:p>
    <w:p><w:r><w:t>Uses SQLite WAL mode.</w:t></w:r></w:p>
  </w:body>
</w:document>`,
		})
		txt, err := ExtractOfficeText(".docx", data)
		if err != nil {
			t.Fatalf("ExtractOfficeText docx: %v", err)
		}
		if !strings.Contains(txt, "Kestrel Architecture") || !strings.Contains(txt, "Uses SQLite WAL mode.") {
			t.Fatalf("unexpected docx output: %q", txt)
		}
	})

	t.Run("xlsx", func(t *testing.T) {
		data := buildSyntheticZip(t, map[string]string{
			"xl/sharedStrings.xml": `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>Service</t></si>
  <si><t>LatencyMs</t></si>
  <si><t>kestrel-api</t></si>
</sst>`,
			"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
    <row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>42</v></c></row>
  </sheetData>
</worksheet>`,
			"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="inlineStr"><is><t>SecondSheet</t></is></c></row>
  </sheetData>
</worksheet>`,
		})
		txt, err := ExtractOfficeText(".xlsx", data)
		if err != nil {
			t.Fatalf("ExtractOfficeText xlsx: %v", err)
		}
		for _, want := range []string{"Service", "LatencyMs", "kestrel-api", "42", "SecondSheet"} {
			if !strings.Contains(txt, want) {
				t.Fatalf("expected %q in xlsx output %q", want, txt)
			}
		}
	})

	t.Run("pptx", func(t *testing.T) {
		data := buildSyntheticZip(t, map[string]string{
			"ppt/slides/slide1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Slide One Title</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`,
			"ppt/slides/slide2.xml": `<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Slide Two Details</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`,
		})
		txt, err := ExtractOfficeText(".pptx", data)
		if err != nil {
			t.Fatalf("ExtractOfficeText pptx: %v", err)
		}
		idx1 := strings.Index(txt, "Slide One Title")
		idx2 := strings.Index(txt, "Slide Two Details")
		if idx1 < 0 || idx2 < 0 || idx1 > idx2 {
			t.Fatalf("unexpected pptx output or ordering: %q", txt)
		}
	})

	t.Run("odt", func(t *testing.T) {
		data := buildSyntheticZip(t, map[string]string{
			"content.xml": `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
  <office:body><office:text><text:p>ODF paragraph text</text:p></office:text></office:body>
</office:document-content>`,
		})
		txt, err := ExtractOfficeText(".odt", data)
		if err != nil {
			t.Fatalf("ExtractOfficeText odt: %v", err)
		}
		if !strings.Contains(txt, "ODF paragraph text") {
			t.Fatalf("unexpected odt output: %q", txt)
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, err := ExtractOfficeText(".docx", nil); err == nil {
			t.Fatal("expected error for empty input")
		}
		data := buildSyntheticZip(t, map[string]string{"a.txt": "hello"})
		if _, err := ExtractOfficeText(".exe", data); err == nil {
			t.Fatal("expected error for unsupported extension")
		}
	})
}

func TestRewriteFollowUpQuery(t *testing.T) {
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	history := []string{
		"We migrated Kestrel to sqlite-vec for vector indexing.",
		"How does auth_service handle token refresh?",
	}

	rewritten := eng.RewriteFollowUpQuery(history, "Why did it fail?")
	if !strings.Contains(rewritten, "auth_service") || !strings.Contains(rewritten, "Kestrel") {
		t.Fatalf("expected rewritten query to include recent entities, got %q", rewritten)
	}

	longQuery := "Explain how the PostgreSQL connection pooler handles TLS handshakes in production clusters"
	if got := eng.RewriteFollowUpQuery(history, longQuery); got != longQuery {
		t.Fatalf("expected long standalone query unchanged, got %q", got)
	}

	if got := eng.RewriteFollowUpQuery(nil, "Why?"); got != "Why?" {
		t.Fatalf("expected query with empty history unchanged, got %q", got)
	}
}

func TestTemporalRankBoost(t *testing.T) {
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	active := &db.Memory{ID: "m1", Status: "active"}
	replaced := &db.Memory{ID: "m2", Status: "replaced"}

	for _, pastQ := range []string{
		"What database did we use in January?",
		"Where was it hosted last year?",
		"What did we previously use?",
		"What port used to be configured?",
		"What was the setup before?",
	} {
		bRep := eng.TemporalRankBoost(pastQ, replaced)
		bAct := eng.TemporalRankBoost(pastQ, active)
		if bRep <= bAct {
			t.Fatalf("query %q: expected replaced boost (%v) > active boost (%v)", pastQ, bRep, bAct)
		}
	}

	for _, curQ := range []string{
		"What database are we using now?",
		"Where is it hosted currently?",
	} {
		bAct := eng.TemporalRankBoost(curQ, active)
		bRep := eng.TemporalRankBoost(curQ, replaced)
		if bAct <= bRep {
			t.Fatalf("query %q: expected active boost (%v) > replaced boost (%v)", curQ, bAct, bRep)
		}
	}

	if b := eng.TemporalRankBoost("database configuration", active); b != 0 {
		t.Fatalf("expected neutral query boost 0, got %v", b)
	}
}

func TestTrashRestoreAndPurgeMemory(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	res, err := eng.Save(ctx, SaveRequest{
		DrawerKind:  "project",
		DrawerKey:   "p1",
		TopicKey:    "db_engine",
		Content:     "Kestrel uses SQLite in WAL mode.",
		ForceDirect: true,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	memID := res.Memory.ID

	if err := store.DeleteMemory(ctx, memID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	eng.index.Remove(memID)

	trash, err := eng.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(trash) != 1 || trash[0].ID != memID {
		t.Fatalf("expected memory %s in trash, got %+v", memID, trash)
	}

	if err := eng.RestoreFromTrash(ctx, memID); err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	trash, err = eng.ListTrash(ctx)
	if err != nil {
		t.Fatalf("ListTrash after restore: %v", err)
	}
	if len(trash) != 0 {
		t.Fatalf("expected empty trash after restore, got %d", len(trash))
	}

	hits, err := eng.Recall(ctx, RecallRequest{
		Query:     "SQLite WAL mode",
		ProjectID: "p1",
		Limit:     5,
	})
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != memID {
		t.Fatalf("expected restored memory in recall, got %+v", hits)
	}

	if err := eng.PurgeMemory(ctx, memID); err != nil {
		t.Fatalf("PurgeMemory: %v", err)
	}
	if _, err := store.GetMemory(ctx, memID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after PurgeMemory, got %v", err)
	}
}

func TestExportPersonAndForgetPerson(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	for i := 0; i < 2; i++ {
		if _, err := eng.Save(ctx, SaveRequest{
			DrawerKind:  "people",
			DrawerKey:   "alice",
			TopicKey:    fmt.Sprintf("pref_%d", i),
			Content:     fmt.Sprintf("Alice prefers Go %d.", i),
			ForceDirect: true,
		}); err != nil {
			t.Fatalf("Save people memory %d: %v", i, err)
		}
	}
	if err := store.CreateMemoryProposal(ctx, &db.MemoryProposal{
		DrawerKind: "people",
		DrawerKey:  "alice",
		TopicKey:   "role",
		Content:    "Alice is staff engineer",
		Source:     "agent",
		Status:     "pending",
	}); err != nil {
		t.Fatalf("CreateMemoryProposal: %v", err)
	}

	exported, err := eng.ExportPerson(ctx, "alice")
	if err != nil {
		t.Fatalf("ExportPerson: %v", err)
	}
	if exported["count"] != 2 {
		t.Fatalf("expected count=2, got %v", exported["count"])
	}

	purged, err := eng.ForgetPerson(ctx, "alice")
	if err != nil {
		t.Fatalf("ForgetPerson: %v", err)
	}
	if purged != 2 {
		t.Fatalf("expected purged=2, got %d", purged)
	}

	after, err := eng.ExportPerson(ctx, "alice")
	if err != nil {
		t.Fatalf("ExportPerson after forget: %v", err)
	}
	if after["count"] != 0 {
		t.Fatalf("expected count=0 after forget, got %v", after["count"])
	}
}

func TestExtractAndLinkEntitiesAndGraph(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	res, err := eng.Save(ctx, SaveRequest{
		DrawerKind:  "project",
		DrawerKey:   "kestrel",
		TopicKey:    "auth",
		Content:     "Alice updated auth_service in Kestrel to verify tokens.",
		ForceDirect: true,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := eng.ExtractAndLinkEntities(ctx, res.Memory); err != nil {
		t.Fatalf("ExtractAndLinkEntities: %v", err)
	}

	graph, err := eng.GetMemoryGraph(ctx)
	if err != nil {
		t.Fatalf("GetMemoryGraph: %v", err)
	}
	edgeCount, _ := graph["edge_count"].(int)
	if edgeCount == 0 {
		t.Fatalf("expected graph edges > 0, got %+v", graph)
	}

	edges, _ := graph["edges"].([]map[string]any)
	foundAuth := false
	foundAlice := false
	for _, e := range edges {
		if e["target"] == "auth_service" {
			foundAuth = true
		}
		if e["target"] == "Alice" {
			foundAlice = true
		}
	}
	if !foundAuth || !foundAlice {
		t.Fatalf("expected auth_service and Alice entities in graph edges: %+v", edges)
	}
}

func TestOpenQuestionsWorkflow(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	eng, err := NewEngine(store, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	qID, err := eng.RecordOpenQuestion(ctx, "proj-1", "Which region hosts the primary database?")
	if err != nil {
		t.Fatalf("RecordOpenQuestion: %v", err)
	}

	open, err := eng.ListOpenQuestions(ctx)
	if err != nil {
		t.Fatalf("ListOpenQuestions: %v", err)
	}
	if len(open) != 1 || open[0]["id"] != qID {
		t.Fatalf("expected question %s in open list, got %+v", qID, open)
	}

	mem, err := eng.AnswerOpenQuestion(ctx, qID, "us-west-2 on AWS")
	if err != nil {
		t.Fatalf("AnswerOpenQuestion: %v", err)
	}
	if mem == nil || !strings.Contains(mem.Content, "us-west-2") {
		t.Fatalf("expected saved answer memory, got %+v", mem)
	}

	openAfter, err := eng.ListOpenQuestions(ctx)
	if err != nil {
		t.Fatalf("ListOpenQuestions after answer: %v", err)
	}
	if len(openAfter) != 0 {
		t.Fatalf("expected 0 open questions after answering, got %+v", openAfter)
	}
}

func TestImportCodingHistory(t *testing.T) {
	ctx := context.Background()

	t.Run("claude_code_jsonl_with_redaction", func(t *testing.T) {
		store := newTestStore(t)
		jsonl := strings.Join([]string{
			`{"type":"user","message":{"role":"user","content":"ok"}}`,
			`{"type":"user","message":{"role":"user","content":"Deploy kestrel-api using key sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456"}}`,
			`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Configured SQLite WAL mode with busy_timeout=5000."}]}}`,
		}, "\n")

		rep, err := ImportCodingHistory(ctx, store, "project", "kestrel", "claude-code", []byte(jsonl))
		if err != nil {
			t.Fatalf("ImportCodingHistory claude-code: %v", err)
		}
		if rep.ProposalsCreated != 2 {
			t.Fatalf("expected 2 proposals, got %d", rep.ProposalsCreated)
		}
		if rep.SecretsRedacted != 1 {
			t.Fatalf("expected 1 secret redacted, got %d", rep.SecretsRedacted)
		}

		props, err := store.ListMemoryProposals(ctx, "pending")
		if err != nil {
			t.Fatalf("ListMemoryProposals: %v", err)
		}
		if len(props) != 2 {
			t.Fatalf("expected 2 pending proposals, got %d", len(props))
		}
		foundRedacted := false
		for _, p := range props {
			if strings.Contains(p.Content, "[REDACTED:anthropic_api_key]") {
				foundRedacted = true
			}
		}
		if !foundRedacted {
			t.Fatalf("expected redacted anthropic key in proposals: %+v", props)
		}
	})

	t.Run("codex_jsonl_and_cap_50", func(t *testing.T) {
		store := newTestStore(t)
		var lines []string
		for i := 0; i < 65; i++ {
			lines = append(lines, fmt.Sprintf(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Codex fact number %d about kestrel architecture."}]}`, i))
		}
		rep, err := ImportCodingHistory(ctx, store, "project", "kestrel", "codex", []byte(strings.Join(lines, "\n")))
		if err != nil {
			t.Fatalf("ImportCodingHistory codex: %v", err)
		}
		if rep.ProposalsCreated != 50 {
			t.Fatalf("expected 50 proposals (capped), got %d", rep.ProposalsCreated)
		}
	})

	t.Run("chatgpt_json", func(t *testing.T) {
		store := newTestStore(t)
		raw := `[{
			"title": "Kestrel Design",
			"mapping": {
				"n1": {"message": {"author": {"role": "user"}, "content": {"parts": ["We decided to keep all office parsing in pure Go without cgo."]}}},
				"n2": {"message": {"author": {"role": "system"}, "content": {"parts": ["System prompt ignored even if long enough."]}}},
				"n3": {"message": {"author": {"role": "assistant"}, "content": {"parts": ["archive/zip and encoding/xml handle docx, xlsx, and pptx cleanly."]}}}
			}
		}]`
		rep, err := ImportCodingHistory(ctx, store, "project", "kestrel", "chatgpt", []byte(raw))
		if err != nil {
			t.Fatalf("ImportCodingHistory chatgpt: %v", err)
		}
		if rep.ProposalsCreated != 2 {
			t.Fatalf("expected 2 proposals from chatgpt export, got %d", rep.ProposalsCreated)
		}
	})
}
