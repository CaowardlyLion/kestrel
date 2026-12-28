package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/memory"
)

const (
	capabilityPrefix = "kcap_"
	defaultCapTTL    = 24 * time.Hour
)

// Bridge provides capability-authenticated MCP memory operations.
type Bridge struct {
	store *db.Store
	mem   *memory.Engine
}

// NewBridge creates a Bridge.
func NewBridge(store *db.Store, mem *memory.Engine) *Bridge {
	return &Bridge{
		store: store,
		mem:   mem,
	}
}

// MintCapability generates a random kcap_<64-hex> token, stores its SHA-256 hash
// in session_capabilities, and returns the raw token and capability record.
func (b *Bridge) MintCapability(
	ctx context.Context,
	projectID, agentID, clientName string,
	scopes []string,
	ttl time.Duration,
) (string, *db.SessionCapability, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", nil, errors.New("mcp: projectID is required")
	}
	if ttl <= 0 {
		ttl = defaultCapTTL
	}

	var rnd [32]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", nil, fmt.Errorf("mcp: generate token: %w", err)
	}
	rawToken := capabilityPrefix + hex.EncodeToString(rnd[:])
	hash := hashCapability(rawToken)

	if len(scopes) == 0 {
		scopes = []string{"memory:read", "memory:write"}
	}
	scopesBytes, err := json.Marshal(scopes)
	if err != nil {
		return "", nil, fmt.Errorf("mcp: marshal scopes: %w", err)
	}

	cap := &db.SessionCapability{
		TokenHash:  hash,
		ProjectID:  projectID,
		AgentID:    agentID,
		ClientName: clientName,
		ScopesJSON: string(scopesBytes),
		ExpiresAt:  time.Now().UTC().Add(ttl).Format(time.RFC3339Nano),
	}
	if err := b.store.CreateSessionCapability(ctx, cap); err != nil {
		return "", nil, fmt.Errorf("mcp: store capability: %w", err)
	}
	return rawToken, cap, nil
}

// Call verifies the capability token (hash, expiry, revocation, scope) and dispatches toolName.
func (b *Bridge) Call(ctx context.Context, rawCapability, toolName string, args json.RawMessage) (any, error) {
	cap, err := b.verifyCapability(ctx, rawCapability, toolName)
	if err != nil {
		return nil, err
	}

	if len(args) == 0 {
		args = json.RawMessage("{}")
	}

	switch toolName {
	case "project_brief":
		var p struct {
			ProjectID    string `json:"project_id"`
			IsLocalModel *bool  `json:"is_local_model"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		projID := firstNonEmpty(p.ProjectID, cap.ProjectID)
		isLocal := true
		if p.IsLocalModel != nil {
			isLocal = *p.IsLocalModel
		}
		brief, err := b.mem.BuildProjectBrief(ctx, projID, isLocal)
		if err != nil {
			return nil, err
		}
		return map[string]any{"project_id": projID, "brief": brief}, nil

	case "pinned_facts":
		var p struct {
			ScopeKind string `json:"scope_kind"`
			ScopeKey  string `json:"scope_key"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if p.ScopeKind != "" {
			key := p.ScopeKey
			if p.ScopeKind == "project" && key == "" {
				key = cap.ProjectID
			}
			facts, err := b.store.ListPinnedFacts(ctx, p.ScopeKind, key)
			if err != nil {
				return nil, err
			}
			return map[string]any{"facts": facts}, nil
		}
		globalFacts, err := b.store.ListPinnedFacts(ctx, "global", "")
		if err != nil {
			return nil, err
		}
		projectFacts, err := b.store.ListPinnedFacts(ctx, "project", cap.ProjectID)
		if err != nil {
			return nil, err
		}
		facts := append(globalFacts, projectFacts...)
		return map[string]any{"facts": facts}, nil

	case "latest_handoff":
		var p struct {
			ScopeKind string `json:"scope_kind"`
			ScopeID   string `json:"scope_id"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		scopeKind := firstNonEmpty(p.ScopeKind, "project")
		scopeID := firstNonEmpty(p.ScopeID, cap.ProjectID)
		h, err := b.mem.LatestHandoff(ctx, scopeKind, scopeID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return map[string]any{"handoff": nil}, nil
			}
			return nil, err
		}
		return map[string]any{"handoff": h}, nil

	case "memory_where":
		var p struct {
			ProjectID string `json:"project_id"`
			MemoryID  string `json:"memory_id"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(p.MemoryID) == "" {
			return nil, errors.New("memory_id is required")
		}
		projID := firstNonEmpty(p.ProjectID, cap.ProjectID)
		occ, err := b.mem.WhereAppears(ctx, projID, p.MemoryID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"occurrences": occ}, nil

	case "memory_recall":
		var p struct {
			Query        string `json:"query"`
			ProjectID    string `json:"project_id"`
			TaskID       string `json:"task_id"`
			IsLocalModel *bool  `json:"is_local_model"`
			Limit        int    `json:"limit"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(p.Query) == "" {
			return nil, errors.New("query is required")
		}
		isLocal := true
		if p.IsLocalModel != nil {
			isLocal = *p.IsLocalModel
		}
		limit := p.Limit
		if limit <= 0 {
			limit = 10
		}
		res, err := b.mem.Recall(ctx, memory.RecallRequest{
			Query:        p.Query,
			ProjectID:    firstNonEmpty(p.ProjectID, cap.ProjectID),
			TaskID:       p.TaskID,
			IsLocalModel: isLocal,
			Limit:        limit,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"results": res}, nil

	case "memory_save":
		var p struct {
			DrawerKind  string `json:"drawer_kind"`
			DrawerKey   string `json:"drawer_key"`
			TopicKey    string `json:"topic_key"`
			Layer       string `json:"layer"`
			Content     string `json:"content"`
			Importance  int    `json:"importance"`
			ForceDirect bool   `json:"force_direct"`
			Reason      string `json:"reason"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(p.Content) == "" {
			return nil, errors.New("content is required")
		}
		drawerKind := firstNonEmpty(p.DrawerKind, "project")
		drawerKey := p.DrawerKey
		if drawerKind == "project" && drawerKey == "" {
			drawerKey = cap.ProjectID
		}
		changedBy := firstNonEmpty(cap.ClientName, cap.AgentID, "coding_app")
		return b.mem.Save(ctx, memory.SaveRequest{
			DrawerKind:  drawerKind,
			DrawerKey:   drawerKey,
			TopicKey:    p.TopicKey,
			Layer:       p.Layer,
			Content:     p.Content,
			Importance:  p.Importance,
			Source:      "coding_app",
			ForceDirect: p.ForceDirect,
			ChangedBy:   changedBy,
			Reason:      p.Reason,
		})

	case "memory_supersede":
		var p struct {
			MemoryID   string `json:"memory_id"`
			NewContent string `json:"new_content"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(p.MemoryID) == "" || strings.TrimSpace(p.NewContent) == "" {
			return nil, errors.New("memory_id and new_content are required")
		}
		changedBy := firstNonEmpty(cap.ClientName, cap.AgentID, "coding_app")
		return b.mem.Supersede(ctx, p.MemoryID, p.NewContent, changedBy, p.Reason)

	case "memory_propose":
		var p struct {
			DrawerKind string `json:"drawer_kind"`
			DrawerKey  string `json:"drawer_key"`
			TopicKey   string `json:"topic_key"`
			Content    string `json:"content"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if strings.TrimSpace(p.Content) == "" {
			return nil, errors.New("content is required")
		}
		drawerKind := firstNonEmpty(p.DrawerKind, "project")
		drawerKey := p.DrawerKey
		if drawerKind == "project" && drawerKey == "" {
			drawerKey = cap.ProjectID
		}
		changedBy := firstNonEmpty(cap.ClientName, cap.AgentID, "coding_app")
		return b.mem.Save(ctx, memory.SaveRequest{
			DrawerKind: drawerKind,
			DrawerKey:  drawerKey,
			TopicKey:   p.TopicKey,
			Content:    p.Content,
			Importance: 8,
			Source:     "coding_app",
			ChangedBy:  changedBy,
			Reason:     p.Reason,
		})

	case "memory_handoff":
		var p struct {
			ScopeKind string   `json:"scope_kind"`
			ScopeID   string   `json:"scope_id"`
			Done      []string `json:"done"`
			Left      []string `json:"left"`
			Next      []string `json:"next"`
			Blockers  []string `json:"blockers"`
			Files     []string `json:"files"`
			Questions []string `json:"questions"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		scopeKind := firstNonEmpty(p.ScopeKind, "project")
		scopeID := firstNonEmpty(p.ScopeID, cap.ProjectID)
		return b.mem.WriteHandoff(ctx, db.Handoff{
			ScopeKind:     scopeKind,
			ScopeID:       scopeID,
			AgentID:       cap.AgentID,
			Source:        firstNonEmpty(cap.ClientName, "coding_app"),
			DoneJSON:      marshalSlice(p.Done),
			LeftJSON:      marshalSlice(p.Left),
			NextJSON:      marshalSlice(p.Next),
			BlockersJSON:  marshalSlice(p.Blockers),
			FilesJSON:     marshalSlice(p.Files),
			QuestionsJSON: marshalSlice(p.Questions),
		})

	default:
		return nil, fmt.Errorf("mcp: unknown tool %q", toolName)
	}
}

func (b *Bridge) verifyCapability(ctx context.Context, rawCapability, toolName string) (*db.SessionCapability, error) {
	if !strings.HasPrefix(rawCapability, capabilityPrefix) {
		return nil, errors.New("mcp: invalid capability token format")
	}
	hash := hashCapability(rawCapability)
	cap, err := b.store.GetSessionCapabilityByHash(ctx, hash)
	if err != nil {
		return nil, fmt.Errorf("mcp: capability lookup failed: %w", err)
	}
	if cap.RevokedAt != "" {
		return nil, errors.New("mcp: capability has been revoked")
	}
	if cap.ExpiresAt != "" {
		exp, err := parseTimestamp(cap.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("mcp: invalid capability expiration: %w", err)
		}
		if time.Now().UTC().After(exp) {
			return nil, errors.New("mcp: capability has expired")
		}
	}

	var scopes []string
	if err := json.Unmarshal([]byte(cap.ScopesJSON), &scopes); err != nil {
		return nil, fmt.Errorf("mcp: invalid scopes_json: %w", err)
	}
	if !scopeAllows(scopes, toolName) {
		return nil, fmt.Errorf("mcp: capability lacks scope for tool %q", toolName)
	}
	return cap, nil
}

func scopeAllows(scopes []string, toolName string) bool {
	required := requiredScope(toolName)
	if required == "" {
		return false
	}
	for _, s := range scopes {
		if s == "*" || s == toolName || s == required {
			return true
		}
		if required == "memory:read" && s == "read" {
			return true
		}
		if required == "memory:write" && s == "write" {
			return true
		}
	}
	return false
}

func requiredScope(toolName string) string {
	switch toolName {
	case "project_brief", "pinned_facts", "latest_handoff", "memory_where", "memory_recall":
		return "memory:read"
	case "memory_save", "memory_supersede", "memory_propose", "memory_handoff":
		return "memory:write"
	default:
		return ""
	}
}

func hashCapability(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func parseTimestamp(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func marshalSlice(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}
