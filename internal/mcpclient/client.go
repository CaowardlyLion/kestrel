package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ericcao/kestrel/internal/llm"
)

const (
	protocolVersion = "2024-11-05"
	defaultTimeout  = 30 * time.Second
)

// ServerConfig configures an external stdio MCP server process.
type ServerConfig struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// ToolInfo describes a discovered tool from a connected MCP server.
type ToolInfo struct {
	FullName    string         `json:"full_name"`
	ServerName  string         `json:"server_name"`
	ToolName    string         `json:"tool_name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type serverConn struct {
	name      string
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	nextID    atomic.Int64
	done      chan struct{}
	closeOnce sync.Once
}

// Manager manages connections to external stdio MCP servers, caches tool schemas,
// and executes tool calls.
type Manager struct {
	callTimeout time.Duration
	mu          sync.RWMutex
	servers     map[string]*serverConn
	tools       map[string]ToolInfo
}

// NewManager creates a Manager with the given per-call timeout (default 30s if <= 0).
func NewManager(callTimeout time.Duration) *Manager {
	if callTimeout <= 0 {
		callTimeout = defaultTimeout
	}
	return &Manager{
		callTimeout: callTimeout,
		servers:     make(map[string]*serverConn),
		tools:       make(map[string]ToolInfo),
	}
}

// Connect spawns a stdio MCP server, performs initialize + tools/list, and caches
// discovered tools under mcp__<server>__<tool>.
func (m *Manager) Connect(ctx context.Context, cfg ServerConfig) ([]ToolInfo, error) {
	name := strings.TrimSpace(cfg.Name)
	cmdName := strings.TrimSpace(cfg.Command)
	if name == "" {
		return nil, errors.New("mcpclient: server name is required")
	}
	if cmdName == "" {
		return nil, errors.New("mcpclient: command is required")
	}

	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, cmdName, cfg.Args...)
	if len(cfg.Env) > 0 {
		env := os.Environ()
		for k, v := range cfg.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("mcpclient: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("mcpclient: stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("mcpclient: start %q: %w", cmdName, err)
	}

	sc := &serverConn{
		name:    name,
		cmd:     cmd,
		cancel:  cancel,
		stdin:   stdin,
		pending: make(map[int64]chan rpcResponse),
		done:    make(chan struct{}),
	}
	go sc.readLoop(stdout)

	initCtx, initCancel := m.withTimeout(ctx)
	defer initCancel()

	if _, err := sc.call(initCtx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "kestrel",
			"version": "1.0.0",
		},
	}); err != nil {
		_ = sc.close()
		return nil, fmt.Errorf("mcpclient: initialize %q: %w", name, err)
	}

	if err := sc.notify("notifications/initialized", nil); err != nil {
		_ = sc.close()
		return nil, fmt.Errorf("mcpclient: initialized notification %q: %w", name, err)
	}

	listRaw, err := sc.call(initCtx, "tools/list", map[string]any{})
	if err != nil {
		_ = sc.close()
		return nil, fmt.Errorf("mcpclient: tools/list %q: %w", name, err)
	}

	var listRes struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listRaw, &listRes); err != nil {
		_ = sc.close()
		return nil, fmt.Errorf("mcpclient: decode tools/list %q: %w", name, err)
	}

	discovered := make([]ToolInfo, 0, len(listRes.Tools))
	for _, t := range listRes.Tools {
		if t.Name == "" {
			continue
		}
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		discovered = append(discovered, ToolInfo{
			FullName:    fmt.Sprintf("mcp__%s__%s", name, t.Name),
			ServerName:  name,
			ToolName:    t.Name,
			Description: t.Description,
			InputSchema: schema,
		})
	}

	m.mu.Lock()
	if prev, exists := m.servers[name]; exists {
		_ = prev.close()
		m.deleteServerToolsLocked(name)
	}
	m.servers[name] = sc
	for _, ti := range discovered {
		m.tools[ti.FullName] = ti
	}
	m.mu.Unlock()

	return discovered, nil
}

// Tools returns all cached MCP tools sorted by FullName.
func (m *Manager) Tools() []ToolInfo {
	m.mu.RLock()
	out := make([]ToolInfo, 0, len(m.tools))
	for _, t := range m.tools {
		out = append(out, t)
	}
	m.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].FullName < out[j].FullName
	})
	return out
}

// ToolDefs returns all cached MCP tools converted to llm.ToolDef.
func (m *Manager) ToolDefs() []llm.ToolDef {
	tools := m.Tools()
	defs := make([]llm.ToolDef, 0, len(tools))
	for _, t := range tools {
		defs = append(defs, llm.ToolDef{
			Name:        t.FullName,
			Description: t.Description,
			Parameters:  t.InputSchema,
		})
	}
	return defs
}

// CallTool executes a cached tool named mcp__<server>__<tool> on its server.
func (m *Manager) CallTool(ctx context.Context, fullName string, args map[string]any) (string, error) {
	m.mu.RLock()
	ti, ok := m.tools[fullName]
	var sc *serverConn
	if ok {
		sc = m.servers[ti.ServerName]
	}
	m.mu.RUnlock()

	if !ok || sc == nil {
		return "", fmt.Errorf("mcpclient: unknown tool %q", fullName)
	}

	if args == nil {
		args = map[string]any{}
	}

	callCtx, cancel := m.withTimeout(ctx)
	defer cancel()

	raw, err := sc.call(callCtx, "tools/call", map[string]any{
		"name":      ti.ToolName,
		"arguments": args,
	})
	if err != nil {
		return "", fmt.Errorf("mcpclient: call %q: %w", fullName, err)
	}

	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return string(raw), nil
	}

	var texts []string
	for _, c := range res.Content {
		if c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	joined := strings.Join(texts, "\n")
	if res.IsError {
		if joined == "" {
			joined = "tool returned error"
		}
		return "", errors.New(joined)
	}
	if joined == "" && len(raw) > 0 && len(res.Content) == 0 {
		return string(raw), nil
	}
	return joined, nil
}

// Disconnect closes a single connected MCP server and removes its cached tools.
func (m *Manager) Disconnect(name string) error {
	m.mu.Lock()
	sc, ok := m.servers[name]
	if ok {
		delete(m.servers, name)
		m.deleteServerToolsLocked(name)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return sc.close()
}

// Close gracefully shuts down all connected MCP servers.
func (m *Manager) Close() error {
	m.mu.Lock()
	conns := make([]*serverConn, 0, len(m.servers))
	for _, sc := range m.servers {
		conns = append(conns, sc)
	}
	m.servers = make(map[string]*serverConn)
	m.tools = make(map[string]ToolInfo)
	m.mu.Unlock()

	var firstErr error
	for _, sc := range conns {
		if err := sc.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Manager) deleteServerToolsLocked(serverName string) {
	for k, v := range m.tools {
		if v.ServerName == serverName {
			delete(m.tools, k)
		}
	}
}

func (m *Manager) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, m.callTimeout)
}

func (sc *serverConn) readLoop(stdout io.Reader) {
	defer sc.failAllPending()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			continue
		}
		if len(resp.ID) == 0 {
			continue
		}
		var id int64
		if err := json.Unmarshal(resp.ID, &id); err != nil {
			continue
		}

		sc.pendingMu.Lock()
		ch, ok := sc.pending[id]
		if ok {
			delete(sc.pending, id)
		}
		sc.pendingMu.Unlock()

		if ok {
			ch <- resp
		}
	}
}

func (sc *serverConn) failAllPending() {
	sc.pendingMu.Lock()
	for id, ch := range sc.pending {
		close(ch)
		delete(sc.pending, id)
	}
	sc.pendingMu.Unlock()
	sc.closeOnce.Do(func() {
		close(sc.done)
	})
}

func (sc *serverConn) notify(method string, params any) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_, err = fmt.Fprintf(sc.stdin, "%s\n", b)
	return err
}

func (sc *serverConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := sc.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	sc.pendingMu.Lock()
	select {
	case <-sc.done:
		sc.pendingMu.Unlock()
		return nil, errors.New("server connection closed")
	default:
		sc.pending[id] = ch
	}
	sc.pendingMu.Unlock()

	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	b, err := json.Marshal(req)
	if err != nil {
		sc.removePending(id)
		return nil, err
	}

	sc.writeMu.Lock()
	_, writeErr := fmt.Fprintf(sc.stdin, "%s\n", b)
	sc.writeMu.Unlock()
	if writeErr != nil {
		sc.removePending(id)
		return nil, writeErr
	}

	select {
	case <-ctx.Done():
		sc.removePending(id)
		return nil, ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return nil, errors.New("server closed before responding")
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (sc *serverConn) removePending(id int64) {
	sc.pendingMu.Lock()
	delete(sc.pending, id)
	sc.pendingMu.Unlock()
}

func (sc *serverConn) close() error {
	sc.writeMu.Lock()
	_ = sc.stdin.Close()
	sc.writeMu.Unlock()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- sc.cmd.Wait()
	}()

	select {
	case err := <-waitDone:
		sc.cancel()
		return err
	case <-time.After(2 * time.Second):
		sc.cancel()
		<-waitDone
		return nil
	}
}
