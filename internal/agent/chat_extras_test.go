package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
)

func TestExtractThinking(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantThk  string
		wantAns  string
	}{
		{
			name:    "no thinking tags",
			input:   "Here is the final answer.",
			wantThk: "",
			wantAns: "Here is the final answer.",
		},
		{
			name:    "single think block",
			input:   "<think>Let me reason step by step.\n1 + 1 = 2.</think>\n\nThe answer is 2.",
			wantThk: "Let me reason step by step.\n1 + 1 = 2.",
			wantAns: "The answer is 2.",
		},
		{
			name:    "multiple think blocks case insensitive",
			input:   "<THINK>First thought</THINK>Part A. <think>Second thought</think>\nPart B.",
			wantThk: "First thought\n\nSecond thought",
			wantAns: "Part A. \nPart B.",
		},
		{
			name:    "unclosed think tag",
			input:   "Prefix\n<think>Still thinking...",
			wantThk: "Still thinking...",
			wantAns: "Prefix",
		},
		{
			name:    "empty think block",
			input:   "<think>   </think>Clean answer.",
			wantThk: "",
			wantAns: "Clean answer.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotThk, gotAns := ExtractThinking(tc.input)
			if gotThk != tc.wantThk {
				t.Errorf("thinking = %q, want %q", gotThk, tc.wantThk)
			}
			if gotAns != tc.wantAns {
				t.Errorf("answer = %q, want %q", gotAns, tc.wantAns)
			}
		})
	}
}

func TestSideQuestionDoesNotPersistMessages(t *testing.T) {
	prov := &mockProvider{
		name:    "ollama",
		isLocal: true,
		fn: func(ctx context.Context, req llm.ChatRequest, onEvent func(llm.StreamEvent)) (*llm.ChatResponse, error) {
			return &llm.ChatResponse{Content: "Side answer based on context"}, nil
		},
	}
	store, memEng, eng, projDir := newTestEnv(t, prov, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}
	proj := &db.Project{Name: "P1", Slug: "p1", RootPath: projDir, LocalOnly: true}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := memEng.Save(ctx, memory.SaveRequest{
		DrawerKind: "project",
		DrawerKey:  proj.ID,
		TopicKey:   "stack",
		Content:    "Kestrel uses Go 1.23 and SQLite.",
		Importance: 8,
		Source:     "owner",
		Trust:      "verified",
	}); err != nil {
		t.Fatalf("memEng.Save: %v", err)
	}

	sess := &db.ChatSession{Title: "Main", AgentID: ag.ID, ProjectID: proj.ID}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.AddMessage(ctx, &db.ChatMessage{
		SessionID: sess.ID,
		Role:      string(llm.RoleUser),
		Content:   "We are building the API layer.",
	}); err != nil {
		t.Fatalf("AddMessage: %v", err)
	}

	ans, err := eng.SideQuestion(ctx, sess.ID, "What database does Kestrel use?")
	if err != nil {
		t.Fatalf("SideQuestion: %v", err)
	}
	if ans != "Side answer based on context" {
		t.Fatalf("unexpected answer: %q", ans)
	}

	msgs, err := store.ListMessages(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 persisted message (no /btw saved), got %d", len(msgs))
	}

	if prov.CallCount() != 1 {
		t.Fatalf("expected 1 provider call, got %d", prov.CallCount())
	}
	req := prov.calls[0]
	if len(req.Messages) != 2 {
		t.Fatalf("expected 2 messages (history + btw), got %d", len(req.Messages))
	}
	if !strings.Contains(req.SystemPrompt, "Kestrel uses Go 1.23 and SQLite.") {
		t.Errorf("expected project memory in system prompt, got: %s", req.SystemPrompt)
	}

	if _, err := eng.SideQuestion(ctx, sess.ID, "   "); err == nil {
		t.Fatal("expected error for empty side question")
	}
}

func TestForkSession(t *testing.T) {
	store, _, eng, projDir := newTestEnv(t, nil, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}
	proj := &db.Project{Name: "ForkProj", Slug: "forkproj", RootPath: projDir}
	if err := store.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	orig := &db.ChatSession{Title: "Original Chat", AgentID: ag.ID, ProjectID: proj.ID}
	if err := store.CreateSession(ctx, orig); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	contents := []struct {
		role string
		text string
	}{
		{"user", "msg 1"},
		{"assistant", "msg 2"},
		{"user", "msg 3"},
		{"assistant", "msg 4"},
	}
	var msgIDs []string
	for _, c := range contents {
		m := &db.ChatMessage{SessionID: orig.ID, Role: c.role, Content: c.text}
		if err := store.AddMessage(ctx, m); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
		msgIDs = append(msgIDs, m.ID)
	}

	forked, err := eng.ForkSession(ctx, orig.ID, msgIDs[1], "Branched Chat")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if forked.ID == orig.ID {
		t.Fatal("forked session ID must differ from original")
	}
	if forked.Title != "Branched Chat" {
		t.Errorf("forked title = %q, want %q", forked.Title, "Branched Chat")
	}
	if forked.AgentID != orig.AgentID || forked.ProjectID != orig.ProjectID {
		t.Errorf("forked metadata mismatch: %+v", forked)
	}

	forkMsgs, err := store.ListMessages(ctx, forked.ID)
	if err != nil {
		t.Fatalf("ListMessages forked: %v", err)
	}
	if len(forkMsgs) != 2 {
		t.Fatalf("expected 2 messages in forked session, got %d", len(forkMsgs))
	}
	if forkMsgs[0].Content != "msg 1" || forkMsgs[1].Content != "msg 2" {
		t.Errorf("unexpected forked messages: %+v", forkMsgs)
	}
	if forkMsgs[0].ID == msgIDs[0] || forkMsgs[1].ID == msgIDs[1] {
		t.Error("forked messages should have new IDs")
	}

	fullFork, err := eng.ForkSession(ctx, orig.ID, "", "")
	if err != nil {
		t.Fatalf("ForkSession full: %v", err)
	}
	if fullFork.Title != "Original Chat (Fork)" {
		t.Errorf("default fork title = %q", fullFork.Title)
	}
	fullMsgs, err := store.ListMessages(ctx, fullFork.ID)
	if err != nil {
		t.Fatalf("ListMessages fullFork: %v", err)
	}
	if len(fullMsgs) != 4 {
		t.Fatalf("expected 4 messages in full fork, got %d", len(fullMsgs))
	}

	if _, err := eng.ForkSession(ctx, orig.ID, "nonexistent-msg", "Bad"); err == nil {
		t.Fatal("expected error for unknown upToMessageID")
	}
}

func TestExportSessionMarkdown(t *testing.T) {
	store, _, eng, _ := newTestEnv(t, nil, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}
	sess := &db.ChatSession{Title: "Architecture Review", AgentID: ag.ID}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.AddMessage(ctx, &db.ChatMessage{
		SessionID: sess.ID,
		Role:      "user",
		Content:   "How should we structure workflows?",
	}); err != nil {
		t.Fatalf("AddMessage user: %v", err)
	}
	if err := store.AddMessage(ctx, &db.ChatMessage{
		SessionID: sess.ID,
		Role:      "assistant",
		Content:   "Use a lightweight DAG with topological execution.",
	}); err != nil {
		t.Fatalf("AddMessage assistant: %v", err)
	}

	md, err := eng.ExportSessionMarkdown(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ExportSessionMarkdown: %v", err)
	}
	for _, want := range []string{
		"# Architecture Review",
		sess.ID,
		"## User",
		"How should we structure workflows?",
		"## Assistant",
		"Use a lightweight DAG with topological execution.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestSearchMessages(t *testing.T) {
	store, _, eng, _ := newTestEnv(t, nil, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}
	s1 := &db.ChatSession{Title: "SQLite Notes", AgentID: ag.ID}
	s2 := &db.ChatSession{Title: "Frontend Notes", AgentID: ag.ID}
	if err := store.CreateSession(ctx, s1); err != nil {
		t.Fatalf("CreateSession s1: %v", err)
	}
	if err := store.CreateSession(ctx, s2); err != nil {
		t.Fatalf("CreateSession s2: %v", err)
	}

	if err := store.AddMessage(ctx, &db.ChatMessage{
		SessionID: s1.ID,
		Role:      "user",
		Content:   "Enable WAL mode and 100% pure Go sqlite.",
	}); err != nil {
		t.Fatalf("AddMessage s1: %v", err)
	}
	if err := store.AddMessage(ctx, &db.ChatMessage{
		SessionID: s2.ID,
		Role:      "assistant",
		Content:   "Use React components for the dashboard.",
	}); err != nil {
		t.Fatalf("AddMessage s2: %v", err)
	}

	hits, err := eng.SearchMessages(ctx, "SQLITE", 10)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("expected 1 hit, got %d", len(hits))
	}
	if hits[0].SessionID != s1.ID || hits[0].SessionTitle != "SQLite Notes" {
		t.Errorf("unexpected hit metadata: %+v", hits[0])
	}

	// Verify '%' wildcard is escaped properly and matches literal "100%".
	pctHits, err := eng.SearchMessages(ctx, "100%", 10)
	if err != nil {
		t.Fatalf("SearchMessages percent: %v", err)
	}
	if len(pctHits) != 1 {
		t.Fatalf("expected 1 hit for literal 100%%, got %d", len(pctHits))
	}

	emptyHits, err := eng.SearchMessages(ctx, "   ", 10)
	if err != nil {
		t.Fatalf("SearchMessages empty: %v", err)
	}
	if len(emptyHits) != 0 {
		t.Fatalf("expected 0 hits for empty query, got %d", len(emptyHits))
	}
}

func TestRecordUsageAndSummary(t *testing.T) {
	store, _, eng, _ := newTestEnv(t, nil, &mockSandbox{})
	ctx := context.Background()

	ag, err := store.GetDefaultAgent(ctx)
	if err != nil {
		t.Fatalf("GetDefaultAgent: %v", err)
	}

	if err := eng.RecordUsage(ctx, "s1", "", ag.ID, "anthropic", "claude-sonnet", 100, 50, 200); err != nil {
		t.Fatalf("RecordUsage 1: %v", err)
	}
	if err := eng.RecordUsage(ctx, "s1", "", ag.ID, "anthropic", "claude-sonnet", 200, 100, 400); err != nil {
		t.Fatalf("RecordUsage 2: %v", err)
	}
	if err := eng.RecordUsage(ctx, "", "r1", ag.ID, "ollama", "qwen2.5", 50, 25, 90); err != nil {
		t.Fatalf("RecordUsage 3: %v", err)
	}

	summary, err := eng.UsageSummary(ctx)
	if err != nil {
		t.Fatalf("UsageSummary: %v", err)
	}
	if summary["total_requests"].(int64) != 3 {
		t.Errorf("total_requests = %v, want 3", summary["total_requests"])
	}
	if summary["total_prompt_tokens"].(int64) != 350 {
		t.Errorf("total_prompt_tokens = %v, want 350", summary["total_prompt_tokens"])
	}
	if summary["total_completion_tokens"].(int64) != 175 {
		t.Errorf("total_completion_tokens = %v, want 175", summary["total_completion_tokens"])
	}
	if summary["total_tokens"].(int64) != 525 {
		t.Errorf("total_tokens = %v, want 525", summary["total_tokens"])
	}

	byModel := summary["by_model"].([]map[string]any)
	if len(byModel) != 2 {
		t.Fatalf("expected 2 model groups, got %d", len(byModel))
	}
	if byModel[0]["model"] != "claude-sonnet" || byModel[0]["requests"].(int64) != 2 {
		t.Errorf("unexpected top model group: %+v", byModel[0])
	}
}
