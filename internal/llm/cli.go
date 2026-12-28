package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// CLIProvider implements Provider by spawning isolated CLI subprocesses
// (cli:claude, cli:codex, cli:agy) using a strict JSON response protocol.
type CLIProvider struct {
	mu     sync.RWMutex
	name   string
	binary string
	args   []string
}

// NewCLIProvider creates a CLIProvider for "cli:claude", "cli:codex", or "cli:agy".
// If binaryPath is empty, the default binary name for the provider is used.
func NewCLIProvider(name, binaryPath string) *CLIProvider {
	bin := strings.TrimSpace(binaryPath)
	var defaultArgs []string

	switch name {
	case "cli:claude":
		if bin == "" {
			bin = "claude"
		}
		defaultArgs = []string{"-p", "--output-format", "text"}
	case "cli:codex":
		if bin == "" {
			bin = "codex"
		}
		defaultArgs = []string{"exec", "-"}
	case "cli:agy":
		if bin == "" {
			bin = "agy"
		}
		defaultArgs = []string{"-p"}
	default:
		if bin == "" {
			bin = strings.TrimPrefix(name, "cli:")
		}
	}

	return &CLIProvider{
		name:   name,
		binary: bin,
		args:   defaultArgs,
	}
}

func (p *CLIProvider) Name() string  { return p.name }
func (p *CLIProvider) IsLocal() bool { return false }

// SetCommand overrides the executable path and arguments (primarily for testing).
func (p *CLIProvider) SetCommand(binary string, args ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.binary = binary
	p.args = append([]string(nil), args...)
}

func (p *CLIProvider) commandSpec() (string, []string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	args := make([]string, len(p.args))
	copy(args, p.args)
	return p.binary, args
}

func (p *CLIProvider) ListModels(ctx context.Context) ([]string, error) {
	binary, _ := p.commandSpec()
	if _, err := exec.LookPath(binary); err != nil {
		return nil, fmt.Errorf("%s binary %q not found: %w", p.name, binary, err)
	}
	return []string{p.name}, nil
}

// minimalChildEnv constructs an isolated environment containing only essential
// variables plus CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 and optional capability token.
func minimalChildEnv(capabilityToken string) []string {
	allowed := []string{"PATH", "HOME", "USER", "TERM", "LANG"}
	env := make([]string, 0, len(allowed)+2)
	for _, k := range allowed {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	if capabilityToken != "" {
		env = append(env, "KESTREL_SESSION_CAPABILITY="+capabilityToken)
	}
	return env
}

func buildCLIProtocolPrompt(req ChatRequest) string {
	var b strings.Builder
	b.WriteString("You are operating inside Kestrel's strict JSON protocol.\n")
	b.WriteString("Do NOT execute tools yourself. Respond ONLY with a single valid JSON object in one of these two formats:\n")
	b.WriteString(`1. To request a tool call: {"type":"tool","name":"<tool_name>","args":{...}}` + "\n")
	b.WriteString(`2. To provide a final answer: {"type":"answer","text":"<response>"}` + "\n")
	b.WriteString("Do not include any prose or markdown outside the JSON object.\n\n")

	if req.SystemPrompt != "" {
		b.WriteString("System Prompt:\n")
		b.WriteString(req.SystemPrompt)
		b.WriteString("\n\n")
	}

	if len(req.Tools) > 0 {
		toolsJSON, _ := json.Marshal(req.Tools)
		b.WriteString("Available Tools:\n")
		b.Write(toolsJSON)
		b.WriteString("\n\n")
	}

	b.WriteString("Conversation:\n")
	for _, m := range req.Messages {
		switch m.Role {
		case RoleTool:
			name := m.ToolName
			if name == "" {
				name = m.ToolCallID
			}
			fmt.Fprintf(&b, "[tool:%s] %s\n", name, m.Content)
		case RoleAssistant:
			if m.Content != "" {
				fmt.Fprintf(&b, "[assistant] %s\n", m.Content)
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "[assistant tool_call:%s] %s\n", tc.Name, string(tc.Arguments))
			}
		default:
			fmt.Fprintf(&b, "[%s] %s\n", m.Role, m.Content)
		}
	}
	return b.String()
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx != -1 {
			s = s[:idx]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start != -1 && end > start {
		return s[start : end+1]
	}
	return s
}

func (p *CLIProvider) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error) {
	binary, args := p.commandSpec()
	prompt := buildCLIProtocolPrompt(req)

	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = minimalChildEnv(req.CapabilityToken)
	if req.ProjectRoot != "" {
		cmd.Dir = req.ProjectRoot
	}
	cmd.Stdin = strings.NewReader(prompt)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return nil, fmt.Errorf("%s exec failed (%w): %s", p.name, err, errText)
		}
		return nil, fmt.Errorf("%s exec failed: %w", p.name, err)
	}

	jsonStr := extractJSONObject(stdout.String())
	var parsed struct {
		Type string          `json:"type"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
		Text string          `json:"text"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return nil, fmt.Errorf("%s invalid protocol JSON: %w (output: %q)", p.name, err, strings.TrimSpace(stdout.String()))
	}

	resp := &ChatResponse{}
	switch parsed.Type {
	case "tool":
		if parsed.Name == "" {
			return nil, fmt.Errorf("%s protocol error: tool response missing name", p.name)
		}
		argsRaw := parsed.Args
		if len(argsRaw) == 0 {
			argsRaw = json.RawMessage(`{}`)
		}
		tc := ToolCall{
			ID:        p.name + "-tc-1",
			Name:      parsed.Name,
			Arguments: argsRaw,
		}
		resp.ToolCalls = []ToolCall{tc}
		resp.StopReason = "tool_calls"
		tcCopy := tc
		emitEvent(onEvent, StreamEvent{
			Type:     EventToolCall,
			ToolCall: &tcCopy,
		})
	case "answer":
		resp.Content = parsed.Text
		resp.StopReason = "stop"
		if parsed.Text != "" {
			emitEvent(onEvent, StreamEvent{
				Type:  EventDelta,
				Delta: parsed.Text,
			})
		}
	default:
		return nil, fmt.Errorf("%s protocol error: unknown response type %q", p.name, parsed.Type)
	}

	emitEvent(onEvent, StreamEvent{Type: EventDone})
	return resp, nil
}
