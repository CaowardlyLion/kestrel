package workflows

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// PromptRunner executes a single prompt against an agent without introducing
// a circular dependency on internal/agent.
type PromptRunner interface {
	RunPrompt(ctx context.Context, agentID, prompt string) (string, error)
}

// NodeKind identifies the execution behavior of a workflow DAG node.
type NodeKind string

const (
	NodePrompt    NodeKind = "prompt"
	NodeCondition NodeKind = "condition"
	NodeDelay     NodeKind = "delay"
)

// Node represents a single step in a workflow DAG.
type Node struct {
	ID      string         `json:"id"`
	Kind    NodeKind       `json:"kind"`
	Name    string         `json:"name,omitempty"`
	AgentID string         `json:"agent_id,omitempty"`
	Prompt  string         `json:"prompt,omitempty"`
	Expr    string         `json:"expr,omitempty"`
	DelayMs int64          `json:"delay_ms,omitempty"`
	Config  map[string]any `json:"config,omitempty"`
}

// Edge connects two nodes in a workflow DAG. Condition may be empty (unconditional)
// or "true" / "false" to branch on a condition node's result.
type Edge struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Condition string `json:"condition,omitempty"`
}

// Workflow defines a personal DAG workflow.
type Workflow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Nodes       []Node `json:"nodes"`
	Edges       []Edge `json:"edges"`
	Enabled     bool   `json:"enabled"`
}

// NodeResult captures the execution outcome of a single node in a run.
type NodeResult struct {
	NodeID     string   `json:"node_id"`
	Kind       NodeKind `json:"kind"`
	Status     string   `json:"status"`
	Output     string   `json:"output,omitempty"`
	Matched    *bool    `json:"matched,omitempty"`
	Error      string   `json:"error,omitempty"`
	DurationMs int64    `json:"duration_ms"`
}

// WorkflowRun captures the state and outputs of a workflow execution.
type WorkflowRun struct {
	ID          string                `json:"id"`
	WorkflowID  string                `json:"workflow_id"`
	Status      string                `json:"status"`
	Input       map[string]any        `json:"input,omitempty"`
	Outputs     map[string]string     `json:"outputs"`
	NodeResults map[string]NodeResult `json:"node_results"`
	Error       string                `json:"error,omitempty"`
	StartedAt   string                `json:"started_at"`
	FinishedAt  string                `json:"finished_at"`
}

// Engine registers and executes lightweight DAG workflows.
type Engine struct {
	db     *sql.DB
	runner PromptRunner

	mu        sync.RWMutex
	workflows map[string]Workflow
}

// NewEngine creates a workflow Engine. db is optional; when non-nil, workflows and
// workflow_runs tables are ensured and used for persistence.
func NewEngine(db *sql.DB, runner PromptRunner) *Engine {
	return &Engine{
		db:        db,
		runner:    runner,
		workflows: make(map[string]Workflow),
	}
}

func (e *Engine) ensureTables(ctx context.Context) error {
	if e.db == nil {
		return nil
	}
	_, err := e.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS workflows (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			nodes_json TEXT NOT NULL DEFAULT '[]',
			edges_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS workflow_runs (
			id TEXT PRIMARY KEY,
			workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
			status TEXT NOT NULL,
			output_json TEXT NOT NULL DEFAULT '{}',
			error_text TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT ''
		);
	`)
	return err
}

// Register validates and stores a workflow definition.
func (e *Engine) Register(ctx context.Context, wf Workflow) error {
	if wf.ID == "" {
		wf.ID = uuid.NewString()
	}
	if strings.TrimSpace(wf.Name) == "" {
		wf.Name = wf.ID
	}
	if _, err := topoSort(wf.Nodes, wf.Edges); err != nil {
		return fmt.Errorf("invalid workflow DAG: %w", err)
	}

	if err := e.ensureTables(ctx); err != nil {
		return fmt.Errorf("ensure workflow tables: %w", err)
	}
	if e.db != nil {
		nodesJSON, err := json.Marshal(wf.Nodes)
		if err != nil {
			return fmt.Errorf("marshal nodes: %w", err)
		}
		edgesJSON, err := json.Marshal(wf.Edges)
		if err != nil {
			return fmt.Errorf("marshal edges: %w", err)
		}
		enabledInt := 0
		if wf.Enabled {
			enabledInt = 1
		}
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := e.db.ExecContext(ctx, `
			INSERT INTO workflows (id, name, description, nodes_json, edges_json, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				description = excluded.description,
				nodes_json = excluded.nodes_json,
				edges_json = excluded.edges_json,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at
		`, wf.ID, wf.Name, wf.Description, string(nodesJSON), string(edgesJSON), enabledInt, now, now); err != nil {
			return fmt.Errorf("persist workflow: %w", err)
		}
	}

	e.mu.Lock()
	e.workflows[wf.ID] = wf
	e.mu.Unlock()
	return nil
}

// Get retrieves a workflow by ID from memory or SQLite.
func (e *Engine) Get(ctx context.Context, workflowID string) (*Workflow, error) {
	e.mu.RLock()
	wf, ok := e.workflows[workflowID]
	e.mu.RUnlock()
	if ok {
		return &wf, nil
	}

	if e.db == nil {
		return nil, fmt.Errorf("workflow %q not found", workflowID)
	}
	if err := e.ensureTables(ctx); err != nil {
		return nil, err
	}

	var nodesJSON, edgesJSON string
	var enabledInt int
	err := e.db.QueryRowContext(ctx, `
		SELECT id, name, description, nodes_json, edges_json, enabled
		FROM workflows WHERE id = ?
	`, workflowID).Scan(&wf.ID, &wf.Name, &wf.Description, &nodesJSON, &edgesJSON, &enabledInt)
	if err != nil {
		return nil, fmt.Errorf("get workflow %q: %w", workflowID, err)
	}
	wf.Enabled = enabledInt != 0
	if err := json.Unmarshal([]byte(nodesJSON), &wf.Nodes); err != nil {
		return nil, fmt.Errorf("unmarshal nodes: %w", err)
	}
	if err := json.Unmarshal([]byte(edgesJSON), &wf.Edges); err != nil {
		return nil, fmt.Errorf("unmarshal edges: %w", err)
	}

	e.mu.Lock()
	e.workflows[wf.ID] = wf
	e.mu.Unlock()
	return &wf, nil
}

// Delete removes a workflow by ID from SQLite (if configured) and from the in-memory map.
func (e *Engine) Delete(ctx context.Context, workflowID string) error {
	if err := e.ensureTables(ctx); err != nil {
		return fmt.Errorf("ensure workflow tables: %w", err)
	}
	if e.db != nil {
		if _, err := e.db.ExecContext(ctx, `DELETE FROM workflows WHERE id = ?`, workflowID); err != nil {
			return fmt.Errorf("delete workflow %q: %w", workflowID, err)
		}
	}

	e.mu.Lock()
	delete(e.workflows, workflowID)
	e.mu.Unlock()
	return nil
}

// Run executes a registered workflow DAG in topological order with the given input.
func (e *Engine) Run(ctx context.Context, workflowID string, input map[string]any) (*WorkflowRun, error) {
	wf, err := e.Get(ctx, workflowID)
	if err != nil {
		return nil, err
	}

	order, err := topoSort(wf.Nodes, wf.Edges)
	if err != nil {
		return nil, fmt.Errorf("invalid workflow DAG: %w", err)
	}

	nodeMap := make(map[string]Node, len(wf.Nodes))
	for _, n := range wf.Nodes {
		nodeMap[n.ID] = n
	}
	inEdges := make(map[string][]Edge, len(wf.Nodes))
	for _, edge := range wf.Edges {
		inEdges[edge.To] = append(inEdges[edge.To], edge)
	}

	run := &WorkflowRun{
		ID:          uuid.NewString(),
		WorkflowID:  wf.ID,
		Status:      "completed",
		Input:       input,
		Outputs:     make(map[string]string),
		NodeResults: make(map[string]NodeResult),
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	for _, nodeID := range order {
		if ctx.Err() != nil {
			run.Status = "failed"
			run.Error = ctx.Err().Error()
			break
		}

		node := nodeMap[nodeID]
		incoming := inEdges[nodeID]
		if len(incoming) > 0 && !hasActiveIncomingEdge(incoming, run.NodeResults) {
			run.NodeResults[nodeID] = NodeResult{
				NodeID: nodeID,
				Kind:   node.Kind,
				Status: "skipped",
			}
			continue
		}

		start := time.Now()
		res := e.executeNode(ctx, node, input, run.Outputs)
		res.DurationMs = time.Since(start).Milliseconds()
		run.NodeResults[nodeID] = res

		if res.Status == "failed" {
			run.Status = "failed"
			run.Error = fmt.Sprintf("node %q failed: %s", nodeID, res.Error)
			break
		}
		if res.Output != "" || res.Kind == NodeCondition {
			run.Outputs[nodeID] = res.Output
		}
	}

	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)

	if e.db != nil {
		if err := e.ensureTables(ctx); err == nil {
			outJSON, _ := json.Marshal(run.Outputs)
			_, _ = e.db.ExecContext(ctx, `
				INSERT INTO workflow_runs (id, workflow_id, status, output_json, error_text, started_at, finished_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)
			`, run.ID, run.WorkflowID, run.Status, string(outJSON), run.Error, run.StartedAt, run.FinishedAt)
		}
	}

	if run.Status == "failed" {
		return run, errors.New(run.Error)
	}
	return run, nil
}

func hasActiveIncomingEdge(incoming []Edge, results map[string]NodeResult) bool {
	for _, edge := range incoming {
		src, ok := results[edge.From]
		if !ok || src.Status != "completed" {
			continue
		}
		cond := strings.TrimSpace(strings.ToLower(edge.Condition))
		if cond == "" {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(src.Output), cond) {
			return true
		}
	}
	return false
}

func (e *Engine) executeNode(ctx context.Context, node Node, input map[string]any, outputs map[string]string) NodeResult {
	res := NodeResult{
		NodeID: node.ID,
		Kind:   node.Kind,
		Status: "completed",
	}

	switch node.Kind {
	case NodePrompt:
		if e.runner == nil {
			res.Status = "failed"
			res.Error = "prompt runner is not configured"
			return res
		}
		prompt := renderTemplate(node.Prompt, input, outputs)
		out, err := e.runner.RunPrompt(ctx, node.AgentID, prompt)
		if err != nil {
			res.Status = "failed"
			res.Error = err.Error()
			return res
		}
		res.Output = out

	case NodeCondition:
		rendered := renderTemplate(node.Expr, input, outputs)
		matched := evalCondition(rendered)
		res.Matched = &matched
		if matched {
			res.Output = "true"
		} else {
			res.Output = "false"
		}

	case NodeDelay:
		if node.DelayMs > 0 {
			timer := time.NewTimer(time.Duration(node.DelayMs) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				res.Status = "failed"
				res.Error = ctx.Err().Error()
				return res
			}
		}
		res.Output = "ok"

	default:
		res.Status = "failed"
		res.Error = fmt.Sprintf("unsupported node kind %q", node.Kind)
	}

	return res
}

func renderTemplate(tmpl string, input map[string]any, outputs map[string]string) string {
	out := tmpl
	for k, v := range input {
		val := fmt.Sprint(v)
		out = strings.ReplaceAll(out, "{{input."+k+"}}", val)
		out = strings.ReplaceAll(out, "{{"+k+"}}", val)
	}
	for id, v := range outputs {
		out = strings.ReplaceAll(out, "{{"+id+".output}}", v)
		out = strings.ReplaceAll(out, "{{"+id+"}}", v)
	}
	return out
}

func evalCondition(expr string) bool {
	s := strings.TrimSpace(expr)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	switch lower {
	case "true", "yes", "1":
		return true
	case "false", "no", "0":
		return false
	}

	if idx := strings.Index(s, " contains "); idx >= 0 {
		left := strings.TrimSpace(s[:idx])
		right := strings.TrimSpace(s[idx+len(" contains "):])
		return strings.Contains(strings.ToLower(left), strings.ToLower(right))
	}
	if idx := strings.Index(s, " not_contains "); idx >= 0 {
		left := strings.TrimSpace(s[:idx])
		right := strings.TrimSpace(s[idx+len(" not_contains "):])
		return !strings.Contains(strings.ToLower(left), strings.ToLower(right))
	}
	if idx := strings.Index(s, "=="); idx >= 0 {
		left := strings.TrimSpace(s[:idx])
		right := strings.TrimSpace(s[idx+2:])
		return strings.EqualFold(left, right)
	}
	if idx := strings.Index(s, "!="); idx >= 0 {
		left := strings.TrimSpace(s[:idx])
		right := strings.TrimSpace(s[idx+2:])
		return !strings.EqualFold(left, right)
	}
	if strings.HasPrefix(lower, "nonempty:") {
		return strings.TrimSpace(s[len("nonempty:"):]) != ""
	}
	if strings.HasPrefix(lower, "empty:") {
		return strings.TrimSpace(s[len("empty:"):]) == ""
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n != 0
	}
	return true
}

func topoSort(nodes []Node, edges []Edge) ([]string, error) {
	if len(nodes) == 0 {
		return nil, errors.New("workflow has no nodes")
	}

	inDegree := make(map[string]int, len(nodes))
	adj := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		if n.ID == "" {
			return nil, errors.New("node id cannot be empty")
		}
		if _, dup := inDegree[n.ID]; dup {
			return nil, fmt.Errorf("duplicate node id %q", n.ID)
		}
		switch n.Kind {
		case NodePrompt, NodeCondition, NodeDelay:
		default:
			return nil, fmt.Errorf("node %q has unsupported kind %q", n.ID, n.Kind)
		}
		inDegree[n.ID] = 0
	}

	for _, e := range edges {
		if _, ok := inDegree[e.From]; !ok {
			return nil, fmt.Errorf("edge references unknown source node %q", e.From)
		}
		if _, ok := inDegree[e.To]; !ok {
			return nil, fmt.Errorf("edge references unknown target node %q", e.To)
		}
		adj[e.From] = append(adj[e.From], e.To)
		inDegree[e.To]++
	}

	var queue []string
	for _, n := range nodes {
		if inDegree[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}

	order := make([]string, 0, len(nodes))
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		order = append(order, curr)

		for _, next := range adj[curr] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}

	if len(order) != len(nodes) {
		return nil, errors.New("workflow contains a cycle")
	}
	return order, nil
}
