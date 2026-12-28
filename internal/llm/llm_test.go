package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOllamaProvider(t *testing.T) {
	var embedCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.2:latest"},{"name":"qwen3-embedding:0.6b"}]}`))
		case "/api/chat":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode ollama chat req: %v", err)
			}
			if req["model"] != "llama3.2:latest" {
				t.Fatalf("unexpected model: %v", req["model"])
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			flusher, _ := w.(http.Flusher)
			lines := []string{
				`{"message":{"role":"assistant","content":"Checking "},"done":false}`,
				`{"message":{"role":"assistant","content":"file."},"done":false}`,
				`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"go.mod"}}}]},"done":false}`,
				`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":12,"eval_count":8}`,
			}
			for _, l := range lines {
				_, _ = fmt.Fprintln(w, l)
				if flusher != nil {
					flusher.Flush()
				}
			}
		case "/api/embed":
			embedCalls.Add(1)
			var req struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode ollama embed req: %v", err)
			}
			if req.Model != defaultOllamaEmbedModel {
				t.Fatalf("unexpected embed model: %s", req.Model)
			}
			embs := make([][]float32, len(req.Input))
			for i := range req.Input {
				embs[i] = []float32{float32(i) + 0.1, 0.2}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": embs})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewOllamaProvider(srv.URL, "")
	if p.Name() != "ollama" || !p.IsLocal() {
		t.Fatalf("unexpected metadata: name=%s local=%v", p.Name(), p.IsLocal())
	}
	if p.Model() != defaultOllamaEmbedModel {
		t.Fatalf("unexpected embed model: %s", p.Model())
	}

	ctx := context.Background()
	models, err := p.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0] != "llama3.2:latest" {
		t.Fatalf("unexpected models: %v", models)
	}

	var events []StreamEvent
	resp, err := p.StreamChat(ctx, ChatRequest{
		Model:        "llama3.2:latest",
		SystemPrompt: "Be concise.",
		Messages:     []Message{{Role: RoleUser, Content: "Read go.mod"}},
		Tools: []ToolDef{{
			Name:        "read_file",
			Description: "Read a file",
			Parameters:  map[string]any{"type": "object"},
		}},
	}, func(ev StreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if resp.Content != "Checking file." {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 8 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if len(events) == 0 || events[len(events)-1].Type != EventDone {
		t.Fatalf("expected final done event, got: %+v", events)
	}

	// Test batching in Embed
	p.batchSize = 2
	vecs, err := p.Embed(ctx, []string{"a", "b", "c", "d", "e"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != 5 {
		t.Fatalf("expected 5 embeddings, got %d", len(vecs))
	}
	if embedCalls.Load() != 3 {
		t.Fatalf("expected 3 batched embed calls, got %d", embedCalls.Load())
	}
}

func TestOpenAIProvider(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-oai-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"}]}`))
		case "/chat/completions":
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				http.Error(w, "rate limited", http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{
				`data: {"choices":[{"delta":{"content":"Hello "}}]}`,
				`data: {"choices":[{"delta":{"content":"world"}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"run_cmd","arguments":"{\"cmd\":"}}]}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":10}}`,
				`data: [DONE]`,
			}
			for _, c := range chunks {
				_, _ = fmt.Fprintf(w, "%s\n\n", c)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewOpenAIProvider("test-oai-key", srv.URL, false)
	if p.Name() != "openai" || p.IsLocal() {
		t.Fatalf("unexpected metadata: name=%s local=%v", p.Name(), p.IsLocal())
	}

	ctx := context.Background()
	models, err := p.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0] != "gpt-4o" {
		t.Fatalf("unexpected models: %v", models)
	}

	var toolEvents int
	resp, err := p.StreamChat(ctx, ChatRequest{
		Model:        "gpt-4o",
		SystemPrompt: "You are helpful.",
		Messages:     []Message{{Role: RoleUser, Content: "List files"}},
	}, func(ev StreamEvent) {
		if ev.Type == EventToolCall {
			toolEvents++
		}
	})
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 retry on 429), got %d", attempts.Load())
	}
	if resp.Content != "Hello world" {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_1" || resp.ToolCalls[0].Name != "run_cmd" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if string(resp.ToolCalls[0].Arguments) != `{"cmd":"ls"}` {
		t.Fatalf("unexpected assembled arguments: %s", string(resp.ToolCalls[0].Arguments))
	}
	if toolEvents != 1 {
		t.Fatalf("expected 1 tool_call event, got %d", toolEvents)
	}
	if resp.StopReason != "tool_calls" {
		t.Fatalf("unexpected stop reason: %q", resp.StopReason)
	}
	if resp.Usage.PromptTokens != 20 || resp.Usage.CompletionTokens != 10 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestAnthropicProvider(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "ant-key" || r.Header.Get("anthropic-version") != anthropicAPIVersion {
			http.Error(w, "missing auth headers", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-20250514"}]}`))
		case "/messages":
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				http.Error(w, "overloaded", 529)
				return
			}
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode anthropic req: %v", err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			events := []string{
				"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":30}}}",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Thinking...\"}}",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"get_weather\"}}",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"city\\\":\"}}",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"NYC\\\"}\"}}",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}",
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":14}}",
				"event: message_stop\ndata: {\"type\":\"message_stop\"}",
			}
			for _, e := range events {
				_, _ = fmt.Fprintf(w, "%s\n\n", e)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewAnthropicProvider("ant-key")
	p.SetBaseURL(srv.URL)
	if p.Name() != "anthropic" || p.IsLocal() {
		t.Fatalf("unexpected metadata: name=%s local=%v", p.Name(), p.IsLocal())
	}

	ctx := context.Background()
	models, err := p.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0] != "claude-sonnet-4-20250514" {
		t.Fatalf("unexpected models: %v", models)
	}

	resp, err := p.StreamChat(ctx, ChatRequest{
		Model:        "claude-sonnet-4-20250514",
		SystemPrompt: "Be helpful.",
		Messages: []Message{
			{Role: RoleUser, Content: "Weather?"},
			{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "t0", Name: "ping", Arguments: json.RawMessage(`{}`)}}},
			{Role: RoleTool, ToolCallID: "t0", Content: "pong"},
		},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (1 retry on 529), got %d", attempts.Load())
	}
	if resp.Content != "Thinking..." {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_1" || resp.ToolCalls[0].Name != "get_weather" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if string(resp.ToolCalls[0].Arguments) != `{"city":"NYC"}` {
		t.Fatalf("unexpected tool args: %s", string(resp.ToolCalls[0].Arguments))
	}
	if resp.Usage.PromptTokens != 30 || resp.Usage.CompletionTokens != 14 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.StopReason != "tool_use" {
		t.Fatalf("unexpected stop reason: %q", resp.StopReason)
	}
}

func TestGeminiProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gem-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash"}]}`))
		case "/models/gemini-2.5-flash:streamGenerateContent":
			if r.URL.Query().Get("alt") != "sse" {
				t.Fatalf("expected alt=sse, got %s", r.URL.RawQuery)
			}
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode gemini req: %v", err)
			}
			if req["systemInstruction"] == nil {
				t.Fatalf("expected systemInstruction")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{
				`data: {"candidates":[{"content":{"parts":[{"text":"Sure, "}]}}]}`,
				`data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"search","args":{"q":"kestrel"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":15,"candidatesTokenCount":9}}`,
			}
			for _, c := range chunks {
				_, _ = fmt.Fprintf(w, "%s\n\n", c)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewGeminiProvider("gem-key")
	p.SetBaseURL(srv.URL)
	if p.Name() != "gemini" || p.IsLocal() {
		t.Fatalf("unexpected metadata: name=%s local=%v", p.Name(), p.IsLocal())
	}

	ctx := context.Background()
	models, err := p.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0] != "gemini-2.5-flash" {
		t.Fatalf("unexpected models: %v", models)
	}

	resp, err := p.StreamChat(ctx, ChatRequest{
		Model:        "gemini-2.5-flash",
		SystemPrompt: "System",
		Messages: []Message{
			{Role: RoleUser, Content: "Find kestrel"},
			{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "g0", Name: "ping", Arguments: json.RawMessage(`{}`)}}},
			{Role: RoleTool, ToolCallID: "g0", ToolName: "ping", Content: "ok"},
		},
		Tools: []ToolDef{{
			Name:        "search",
			Description: "Search",
			Parameters:  map[string]any{"type": "object"},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if resp.Content != "Sure, " {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "search" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if string(resp.ToolCalls[0].Arguments) != `{"q":"kestrel"}` {
		t.Fatalf("unexpected args: %s", string(resp.ToolCalls[0].Arguments))
	}
	if resp.Usage.PromptTokens != 15 || resp.Usage.CompletionTokens != 9 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestCLIProvider(t *testing.T) {
	t.Setenv("KESTREL_SECRET_LEAK", "should-not-appear")

	tmpDir := t.TempDir()
	envCheckFile := filepath.Join(tmpDir, "env.txt")
	scriptPath := filepath.Join(tmpDir, "fake-cli.sh")

	script := fmt.Sprintf(`#!/bin/sh
env > %q
cat >/dev/null
if [ "$1" = "tool" ]; then
  echo '{"type":"tool","name":"read_file","args":{"path":"README.md"}}'
else
  echo '{"type":"answer","text":"All done."}'
fi
`, envCheckFile)
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	p := NewCLIProvider("cli:claude", scriptPath)
	if p.Name() != "cli:claude" || p.IsLocal() {
		t.Fatalf("unexpected metadata: name=%s local=%v", p.Name(), p.IsLocal())
	}

	// Test tool response + capability token + minimalChildEnv isolation
	p.SetCommand(scriptPath, "tool")
	resp, err := p.StreamChat(context.Background(), ChatRequest{
		ProjectRoot:     tmpDir,
		CapabilityToken: "cap-xyz-123",
		Messages:        []Message{{Role: RoleUser, Content: "Read README"}},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat tool: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if string(resp.ToolCalls[0].Arguments) != `{"path":"README.md"}` {
		t.Fatalf("unexpected tool args: %s", string(resp.ToolCalls[0].Arguments))
	}

	envBytes, err := os.ReadFile(envCheckFile)
	if err != nil {
		t.Fatalf("read envCheckFile: %v", err)
	}
	envStr := string(envBytes)
	if strings.Contains(envStr, "KESTREL_SECRET_LEAK") {
		t.Fatalf("minimalChildEnv leaked KESTREL_SECRET_LEAK:\n%s", envStr)
	}
	if !strings.Contains(envStr, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1") {
		t.Fatalf("expected CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 in env:\n%s", envStr)
	}
	if !strings.Contains(envStr, "KESTREL_SESSION_CAPABILITY=cap-xyz-123") {
		t.Fatalf("expected KESTREL_SESSION_CAPABILITY in env:\n%s", envStr)
	}

	// Test answer response
	p.SetCommand(scriptPath, "answer")
	ansResp, err := p.StreamChat(context.Background(), ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "Hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("StreamChat answer: %v", err)
	}
	if ansResp.Content != "All done." || ansResp.StopReason != "stop" {
		t.Fatalf("unexpected answer resp: %+v", ansResp)
	}
}

func TestRouter(t *testing.T) {
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:8b"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollamaSrv.Close()

	r := NewRouter("ant-1", "oai-1", "gem-1", ollamaSrv.URL)

	expected := []string{"ollama", "openai", "anthropic", "gemini", "cli:claude", "cli:codex", "cli:agy"}
	for _, name := range expected {
		p, err := r.Get(name)
		if err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
		if p.Name() != name {
			t.Fatalf("expected %q, got %q", name, p.Name())
		}
	}
	if _, err := r.Get("unknown"); err == nil {
		t.Fatalf("expected error for unknown provider")
	}

	r.UpdateKeys("ant-2", "oai-2", "gem-2", ollamaSrv.URL)
	models := r.ListAllModels(context.Background())
	if len(models["ollama"]) != 1 || models["ollama"][0] != "qwen3:8b" {
		t.Fatalf("unexpected ollama models from ListAllModels: %v", models["ollama"])
	}

	// Test NewNamedOllamaProvider + Register + Unregister.
	customOllama := NewNamedOllamaProvider("ollama-remote", ollamaSrv.URL, "")
	if customOllama.Name() != "ollama-remote" {
		t.Fatalf("expected name ollama-remote, got %q", customOllama.Name())
	}
	r.Register(customOllama)
	if got, err := r.Get("ollama-remote"); err != nil || got.Name() != "ollama-remote" {
		t.Fatalf("Get(ollama-remote) = %v, %v", got, err)
	}
	r.Unregister("ollama-remote")
	if _, err := r.Get("ollama-remote"); err == nil {
		t.Fatalf("expected error after Unregister(ollama-remote)")
	}
	// Unregistering a non-existent provider should be a safe no-op.
	r.Unregister("does-not-exist")
}

func TestVisionPayloads(t *testing.T) {
	ctx := context.Background()

	t.Run("OpenAI_oMLX", func(t *testing.T) {
		var captured map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Fatalf("decode openai req: %v", err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()

		p := NewNamedOpenAIProvider("omlx", "", srv.URL, true)
		_, err := p.StreamChat(ctx, ChatRequest{
			Model: "qwen2.5-vl",
			Messages: []Message{
				{Role: RoleUser, Content: "Plain text"},
				{
					Role:    RoleUser,
					Content: "What is this?",
					Images:  []string{"data:image/jpeg;base64,/9j/4AAQ", "RAWB64"},
				},
			},
		}, nil)
		if err != nil {
			t.Fatalf("StreamChat: %v", err)
		}

		msgs := captured["messages"].([]any)
		if len(msgs) != 2 {
			t.Fatalf("expected 2 messages, got %d", len(msgs))
		}
		plain := msgs[0].(map[string]any)
		if plain["content"] != "Plain text" {
			t.Fatalf("expected plain string content, got %#v", plain["content"])
		}
		vision := msgs[1].(map[string]any)
		parts := vision["content"].([]any)
		if len(parts) != 3 {
			t.Fatalf("expected 3 content parts, got %d: %#v", len(parts), parts)
		}
		p0 := parts[0].(map[string]any)
		if p0["type"] != "text" || p0["text"] != "What is this?" {
			t.Fatalf("unexpected text part: %#v", p0)
		}
		p1 := parts[1].(map[string]any)
		if p1["type"] != "image_url" || p1["image_url"].(map[string]any)["url"] != "data:image/jpeg;base64,/9j/4AAQ" {
			t.Fatalf("unexpected image_url part 1: %#v", p1)
		}
		p2 := parts[2].(map[string]any)
		if p2["type"] != "image_url" || p2["image_url"].(map[string]any)["url"] != "data:image/png;base64,RAWB64" {
			t.Fatalf("unexpected image_url part 2: %#v", p2)
		}
	})

	t.Run("Ollama", func(t *testing.T) {
		var captured map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Fatalf("decode ollama req: %v", err)
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = fmt.Fprintln(w, `{"message":{"role":"assistant","content":"ok"},"done":true}`)
		}))
		defer srv.Close()

		p := NewOllamaProvider(srv.URL, "")
		_, err := p.StreamChat(ctx, ChatRequest{
			Model: "llava",
			Messages: []Message{{
				Role:    RoleUser,
				Content: "Describe",
				Images:  []string{"data:image/png;base64,iVBORw0KGgo=", "RAWBASE64=="},
			}},
		}, nil)
		if err != nil {
			t.Fatalf("StreamChat: %v", err)
		}

		msgs := captured["messages"].([]any)
		m0 := msgs[0].(map[string]any)
		if m0["content"] != "Describe" {
			t.Fatalf("unexpected content: %#v", m0["content"])
		}
		imgs := m0["images"].([]any)
		if len(imgs) != 2 || imgs[0] != "iVBORw0KGgo=" || imgs[1] != "RAWBASE64==" {
			t.Fatalf("unexpected ollama images: %#v", imgs)
		}
	})

	t.Run("Anthropic", func(t *testing.T) {
		var captured map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Fatalf("decode anthropic req: %v", err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintln(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}")
		}))
		defer srv.Close()

		p := NewAnthropicProvider("test-key")
		p.SetBaseURL(srv.URL)
		_, err := p.StreamChat(ctx, ChatRequest{
			Model: "claude-3-5-sonnet",
			Messages: []Message{{
				Role:    RoleUser,
				Content: "Explain",
				Images:  []string{"data:image/jpeg;base64,/9j/4AAQ"},
			}},
		}, nil)
		if err != nil {
			t.Fatalf("StreamChat: %v", err)
		}

		msgs := captured["messages"].([]any)
		m0 := msgs[0].(map[string]any)
		blocks := m0["content"].([]any)
		if len(blocks) != 2 {
			t.Fatalf("expected 2 blocks, got %d: %#v", len(blocks), blocks)
		}
		b0 := blocks[0].(map[string]any)
		src := b0["source"].(map[string]any)
		if b0["type"] != "image" || src["type"] != "base64" || src["media_type"] != "image/jpeg" || src["data"] != "/9j/4AAQ" {
			t.Fatalf("unexpected image block: %#v", b0)
		}
		b1 := blocks[1].(map[string]any)
		if b1["type"] != "text" || b1["text"] != "Explain" {
			t.Fatalf("unexpected text block: %#v", b1)
		}
	})

	t.Run("Gemini", func(t *testing.T) {
		var captured map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Fatalf("decode gemini req: %v", err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
		}))
		defer srv.Close()

		p := NewGeminiProvider("test-key")
		p.SetBaseURL(srv.URL)
		_, err := p.StreamChat(ctx, ChatRequest{
			Model: "gemini-2.5-flash",
			Messages: []Message{{
				Role:    RoleUser,
				Content: "Read this",
				Images:  []string{"data:image/webp;base64,UklGRg=="},
			}},
		}, nil)
		if err != nil {
			t.Fatalf("StreamChat: %v", err)
		}

		contents := captured["contents"].([]any)
		c0 := contents[0].(map[string]any)
		parts := c0["parts"].([]any)
		if len(parts) != 2 {
			t.Fatalf("expected 2 parts, got %d: %#v", len(parts), parts)
		}
		p0 := parts[0].(map[string]any)
		inline := p0["inlineData"].(map[string]any)
		if inline["mimeType"] != "image/webp" || inline["data"] != "UklGRg==" {
			t.Fatalf("unexpected inlineData: %#v", p0)
		}
		p1 := parts[1].(map[string]any)
		if p1["text"] != "Read this" {
			t.Fatalf("unexpected text part: %#v", p1)
		}
	})
}
