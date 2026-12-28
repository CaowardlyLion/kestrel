package agent

import (
	"context"
	"encoding/json"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/tools"
)

type memoryAdapter struct {
	eng *memory.Engine
}

// NewMemoryAdapter adapts *memory.Engine to tools.MemoryPort.
func NewMemoryAdapter(eng *memory.Engine) tools.MemoryPort {
	return &memoryAdapter{eng: eng}
}

func (m *memoryAdapter) Recall(ctx context.Context, query, projectID, taskID string, isLocal bool, limit int) (any, error) {
	return m.eng.Recall(ctx, memory.RecallRequest{
		Query:        query,
		ProjectID:    projectID,
		TaskID:       taskID,
		IsLocalModel: isLocal,
		Limit:        limit,
	})
}

func (m *memoryAdapter) Save(ctx context.Context, drawerKind, drawerKey, topicKey, content string, importance int, source string) (any, error) {
	normSource := normalizeMemorySource(source)
	return m.eng.Save(ctx, memory.SaveRequest{
		DrawerKind: drawerKind,
		DrawerKey:  drawerKey,
		TopicKey:   topicKey,
		Content:    content,
		Importance: importance,
		Source:     normSource,
		ChangedBy:  source,
	})
}

func (m *memoryAdapter) Supersede(ctx context.Context, memoryID, newContent, changedBy, reason string) (any, error) {
	return m.eng.Supersede(ctx, memoryID, newContent, changedBy, reason)
}

func (m *memoryAdapter) Propose(ctx context.Context, drawerKind, drawerKey, topicKey, content, reason, source string) (any, error) {
	// Setting Importance=8 with Source="agent" triggers learning triage in Engine.Save,
	// which redacts secrets, links any existing topic memory, and records a proposal.
	return m.eng.Save(ctx, memory.SaveRequest{
		DrawerKind: drawerKind,
		DrawerKey:  drawerKey,
		TopicKey:   topicKey,
		Content:    content,
		Importance: 8,
		Source:     "agent",
		ChangedBy:  source,
		Reason:     reason,
	})
}

func (m *memoryAdapter) WriteHandoff(ctx context.Context, scopeKind, scopeID, agentID string, done, left, next, blockers, files, questions []string) (any, error) {
	return m.eng.WriteHandoff(ctx, db.Handoff{
		ScopeKind:     scopeKind,
		ScopeID:       scopeID,
		AgentID:       agentID,
		Source:        "agent",
		DoneJSON:      marshalStringSlice(done),
		LeftJSON:      marshalStringSlice(left),
		NextJSON:      marshalStringSlice(next),
		BlockersJSON:  marshalStringSlice(blockers),
		FilesJSON:     marshalStringSlice(files),
		QuestionsJSON: marshalStringSlice(questions),
	})
}

func (m *memoryAdapter) WhereAppears(ctx context.Context, projectID, memoryID string) (any, error) {
	return m.eng.WhereAppears(ctx, projectID, memoryID)
}

func normalizeMemorySource(source string) string {
	switch source {
	case "owner", "agent", "coding_app", "import":
		return source
	default:
		return "agent"
	}
}

func marshalStringSlice(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}
