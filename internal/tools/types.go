package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ericcao/kestrel/internal/db"
)

// Tool grant enforcement modes in order of decreasing restrictiveness:
// deny > ask > allow.
const (
	ModeAllow = "allow"
	ModeAsk   = "ask"
	ModeDeny  = "deny"
)

// MemoryPort decouples internal/tools from concrete memory package types.
type MemoryPort interface {
	Recall(ctx context.Context, query, projectID, taskID string, isLocal bool, limit int) (any, error)
	Save(ctx context.Context, drawerKind, drawerKey, topicKey, content string, importance int, source string) (any, error)
	Supersede(ctx context.Context, memoryID, newContent, changedBy, reason string) (any, error)
	Propose(ctx context.Context, drawerKind, drawerKey, topicKey, content, reason, source string) (any, error)
	WriteHandoff(ctx context.Context, scopeKind, scopeID, agentID string, done, left, next, blockers, files, questions []string) (any, error)
	WhereAppears(ctx context.Context, projectID, memoryID string) (any, error)
}

// ExecContext carries execution metadata and security boundaries for a tool invocation.
type ExecContext struct {
	AgentID       string
	ParentAgentID string
	ProjectID     string
	ProjectRoot   string
	TaskID        string
	RunID         string
	SessionID     string
	IsLocalModel  bool
	ApprovedID    string
}

// Tool is the common interface implemented by all built-in and registered tools.
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]any
	DefaultMode() string
	Execute(ctx context.Context, execCtx ExecContext, rawArgs json.RawMessage) (string, error)
}

// ErrApprovalRequired is returned by Registry.Invoke when a tool's effective mode
// is "ask" and no ApprovedID has been supplied.
type ErrApprovalRequired struct {
	Approval *db.ToolApproval
}

func (e *ErrApprovalRequired) Error() string {
	if e == nil || e.Approval == nil {
		return "tool execution requires approval"
	}
	return fmt.Sprintf("tool %q requires approval (id=%s)", e.Approval.ToolName, e.Approval.ID)
}
