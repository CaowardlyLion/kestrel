package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/sandbox"
)

const approvalTTL = 24 * time.Hour

// ExternalMCPPort decouples internal/tools from internal/mcpclient.
type ExternalMCPPort interface {
	ToolDefs() []llm.ToolDef
	CallTool(ctx context.Context, fullName string, args map[string]any) (string, error)
}

// Registry manages available tools, grant enforcement, and approval-gated invocation.
type Registry struct {
	tools   map[string]Tool
	store   *db.Store
	sb      sandbox.Runner
	mem     MemoryPort
	mcpPort ExternalMCPPort
}

// NewRegistry creates a Registry and registers all built-in tools.
func NewRegistry(store *db.Store, sb sandbox.Runner, mem MemoryPort) *Registry {
	r := &Registry{
		tools: make(map[string]Tool),
		store: store,
		sb:    sb,
		mem:   mem,
	}
	r.registerBuiltins()
	r.Register(r.newFilePatchTool())
	r.Register(r.newGitStatusTool())
	r.Register(r.newGitDiffTool())
	r.Register(r.newGitLogTool())
	r.Register(r.newWebSearchTool())
	r.Register(r.newWebFetchTool())
	return r
}

// SetMCPManager configures the external MCP port for mcp__* tools.
func (r *Registry) SetMCPManager(m ExternalMCPPort) {
	r.mcpPort = m
}

// Register adds or replaces a tool in the registry.
func (r *Registry) Register(t Tool) {
	if t == nil {
		return
	}
	r.tools[t.Name()] = t
}

// Get returns a registered tool by name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// EffectiveMode computes the fail-closed grant mode for agentID on toolName.
// Unknown tools or invalid modes resolve to "deny".
// If parentAgentID is non-empty, the result is intersected with the parent's
// effective mode using strict order deny > ask > allow (delegation never escalates).
func (r *Registry) EffectiveMode(ctx context.Context, agentID, parentAgentID, toolName string) (string, error) {
	mode, err := r.effectiveModeSingle(ctx, agentID, toolName)
	if err != nil {
		return ModeDeny, err
	}
	if parentAgentID != "" {
		parentMode, err := r.effectiveModeSingle(ctx, parentAgentID, toolName)
		if err != nil {
			return ModeDeny, err
		}
		mode = intersectModes(mode, parentMode)
	}
	return mode, nil
}

func (r *Registry) effectiveModeSingle(ctx context.Context, agentID, toolName string) (string, error) {
	var defaultMode string
	if tool, ok := r.tools[toolName]; ok {
		defaultMode = tool.DefaultMode()
	} else if strings.HasPrefix(toolName, "mcp__") && r.hasExternalMCPTool(toolName) {
		defaultMode = ModeAsk
	} else {
		return ModeDeny, nil
	}
	if strings.TrimSpace(agentID) == "" {
		return ModeDeny, nil
	}
	if r.store == nil {
		return ModeDeny, errors.New("tools: store is not configured")
	}

	grants, err := r.store.ListToolGrants(ctx, agentID)
	if err != nil {
		return ModeDeny, fmt.Errorf("tools: list grants for agent %q: %w", agentID, err)
	}
	for _, g := range grants {
		if g.ToolName == toolName {
			return normalizeMode(g.Mode), nil
		}
	}
	return normalizeMode(defaultMode), nil
}

func (r *Registry) hasExternalMCPTool(toolName string) bool {
	if r.mcpPort == nil {
		return false
	}
	for _, td := range r.mcpPort.ToolDefs() {
		if td.Name == toolName {
			return true
		}
	}
	return false
}

func normalizeMode(mode string) string {
	switch mode {
	case ModeAllow:
		return ModeAllow
	case ModeAsk:
		return ModeAsk
	default:
		return ModeDeny
	}
}

func modeRank(mode string) int {
	switch mode {
	case ModeAllow:
		return 1
	case ModeAsk:
		return 2
	default:
		return 3 // ModeDeny or unknown -> most restrictive
	}
}

func intersectModes(a, b string) string {
	if modeRank(a) >= modeRank(b) {
		return normalizeMode(a)
	}
	return normalizeMode(b)
}

// ListLLMTools returns tool definitions visible to the LLM for the given agent
// (and optional parent agent), excluding any tool whose effective mode is "deny".
func (r *Registry) ListLLMTools(ctx context.Context, agentID, parentAgentID string) ([]llm.ToolDef, error) {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)

	defs := make([]llm.ToolDef, 0, len(names))
	for _, name := range names {
		mode, err := r.EffectiveMode(ctx, agentID, parentAgentID, name)
		if err != nil {
			return nil, err
		}
		if mode == ModeDeny {
			continue
		}
		t := r.tools[name]
		defs = append(defs, llm.ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		})
	}

	if r.mcpPort != nil {
		mcpDefs := append([]llm.ToolDef(nil), r.mcpPort.ToolDefs()...)
		sort.Slice(mcpDefs, func(i, j int) bool {
			return mcpDefs[i].Name < mcpDefs[j].Name
		})
		for _, td := range mcpDefs {
			mode, err := r.EffectiveMode(ctx, agentID, parentAgentID, td.Name)
			if err != nil {
				return nil, err
			}
			if mode == ModeDeny {
				continue
			}
			defs = append(defs, td)
		}
	}
	return defs, nil
}

// Invoke enforces grants and approval gates before executing toolName.
func (r *Registry) Invoke(ctx context.Context, execCtx ExecContext, toolName string, rawArgs json.RawMessage) (string, error) {
	mode, err := r.EffectiveMode(ctx, execCtx.AgentID, execCtx.ParentAgentID, toolName)
	if err != nil {
		return "", err
	}
	if mode == ModeDeny {
		return "", fmt.Errorf("tools: permission denied for tool %q", toolName)
	}

	tool, ok := r.tools[toolName]
	isExternalMCP := !ok && strings.HasPrefix(toolName, "mcp__") && r.mcpPort != nil && r.hasExternalMCPTool(toolName)
	if !ok && !isExternalMCP {
		return "", fmt.Errorf("tools: unknown tool %q", toolName)
	}

	execute := func() (string, error) {
		if isExternalMCP {
			return r.callExternalMCP(ctx, toolName, rawArgs)
		}
		return tool.Execute(ctx, execCtx, rawArgs)
	}

	if execCtx.ApprovedID != "" {
		if err := r.consumeApproval(ctx, execCtx.ApprovedID, execCtx.AgentID, toolName); err != nil {
			return "", err
		}
		return execute()
	}

	if mode == ModeAsk {
		paramsJSON := strings.TrimSpace(string(rawArgs))
		if paramsJSON == "" {
			paramsJSON = "{}"
		}
		appr := &db.ToolApproval{
			RunID:      execCtx.RunID,
			SessionID:  execCtx.SessionID,
			AgentID:    execCtx.AgentID,
			ToolName:   toolName,
			ParamsJSON: paramsJSON,
			Status:     "pending",
			ExpiresAt:  time.Now().UTC().Add(approvalTTL).Format(time.RFC3339Nano),
		}
		if err := r.store.CreateApproval(ctx, appr); err != nil {
			return "", fmt.Errorf("tools: create approval for %q: %w", toolName, err)
		}
		return "", &ErrApprovalRequired{Approval: appr}
	}

	return execute()
}

func (r *Registry) callExternalMCP(ctx context.Context, toolName string, rawArgs json.RawMessage) (string, error) {
	argsMap := map[string]any{}
	if len(strings.TrimSpace(string(rawArgs))) > 0 {
		if err := json.Unmarshal(rawArgs, &argsMap); err != nil {
			return "", fmt.Errorf("tools: invalid arguments for %q: %w", toolName, err)
		}
		if argsMap == nil {
			argsMap = map[string]any{}
		}
	}
	return r.mcpPort.CallTool(ctx, toolName, argsMap)
}

func (r *Registry) consumeApproval(ctx context.Context, approvalID, agentID, toolName string) error {
	if r.store == nil {
		return errors.New("tools: store is not configured")
	}
	appr, err := r.store.GetApproval(ctx, approvalID)
	if err != nil {
		return fmt.Errorf("tools: load approval %q: %w", approvalID, err)
	}
	if appr.AgentID != agentID {
		return fmt.Errorf("tools: approval %q belongs to agent %q, not %q", approvalID, appr.AgentID, agentID)
	}
	if appr.ToolName != toolName {
		return fmt.Errorf("tools: approval %q is for tool %q, not %q", approvalID, appr.ToolName, toolName)
	}
	if appr.Status != "approved" {
		return fmt.Errorf("tools: approval %q is %q, expected approved", approvalID, appr.Status)
	}
	if appr.ExpiresAt != "" {
		exp, err := parseTimestamp(appr.ExpiresAt)
		if err != nil {
			return fmt.Errorf("tools: invalid approval expiration %q: %w", appr.ExpiresAt, err)
		}
		if time.Now().UTC().After(exp) {
			return fmt.Errorf("tools: approval %q has expired", approvalID)
		}
	}
	if err := r.store.MarkApprovalExecuted(ctx, approvalID); err != nil {
		return fmt.Errorf("tools: mark approval %q executed: %w", approvalID, err)
	}
	return nil
}

func parseTimestamp(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}
