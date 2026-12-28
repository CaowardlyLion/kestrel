package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const (
	defaultOllamaURL        = "http://127.0.0.1:11434"
	defaultOllamaEmbedModel = "qwen3-embedding:0.6b"
	defaultEmbedBatchSize   = 32
)

// OllamaProvider implements Provider and Embedder against a local Ollama server.
type OllamaProvider struct {
	mu         sync.RWMutex
	name       string
	baseURL    string
	embedModel string
	batchSize  int
	client     *http.Client
}

// NewOllamaProvider creates an OllamaProvider targeting baseURL (defaults to http://127.0.0.1:11434).
func NewOllamaProvider(baseURL, embedModel string) *OllamaProvider {
	return NewNamedOllamaProvider("ollama", baseURL, embedModel)
}

// NewNamedOllamaProvider creates an OllamaProvider with a custom router name.
func NewNamedOllamaProvider(name, baseURL, embedModel string) *OllamaProvider {
	if strings.TrimSpace(name) == "" {
		name = "ollama"
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultOllamaURL
	}
	if strings.TrimSpace(embedModel) == "" {
		embedModel = defaultOllamaEmbedModel
	}
	return &OllamaProvider{
		name:       name,
		baseURL:    strings.TrimRight(baseURL, "/"),
		embedModel: embedModel,
		batchSize:  defaultEmbedBatchSize,
		client:     &http.Client{},
	}
}

func (p *OllamaProvider) Name() string  { return p.name }
func (p *OllamaProvider) IsLocal() bool { return true }
func (p *OllamaProvider) Model() string { return p.embedModel }

// SetBaseURL updates the Ollama server base URL.
func (p *OllamaProvider) SetBaseURL(baseURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(baseURL) == "" {
		p.baseURL = defaultOllamaURL
		return
	}
	p.baseURL = strings.TrimRight(baseURL, "/")
}

func (p *OllamaProvider) getBaseURL() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.baseURL
}

func (p *OllamaProvider) ListModels(ctx context.Context) ([]string, error) {
	req, err := newJSONRequest(ctx, http.MethodGet, p.getBaseURL()+"/api/tags", nil, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama list models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama list models: %w", readErrorBody(resp))
	}

	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("ollama decode tags: %w", err)
	}
	models := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		if m.Name != "" {
			models = append(models, m.Name)
		}
	}
	return models, nil
}

type ollamaToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ollamaMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	Images    []string         `json:"images,omitempty"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

func (p *OllamaProvider) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error) {
	msgs := make([]ollamaMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, ollamaMessage{Role: string(RoleSystem), Content: req.SystemPrompt})
	}
	for _, m := range req.Messages {
		om := ollamaMessage{
			Role:    string(m.Role),
			Content: m.Content,
		}
		for _, img := range m.Images {
			_, raw := parseImageDataURI(img)
			if raw != "" {
				om.Images = append(om.Images, raw)
			}
		}
		for _, tc := range m.ToolCalls {
			args := tc.Arguments
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			var otc ollamaToolCall
			otc.Function.Name = tc.Name
			otc.Function.Arguments = args
			om.ToolCalls = append(om.ToolCalls, otc)
		}
		msgs = append(msgs, om)
	}

	type ollamaTool struct {
		Type     string `json:"type"`
		Function struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Parameters  map[string]any `json:"parameters"`
		} `json:"function"`
	}
	var tools []ollamaTool
	for _, t := range req.Tools {
		var ot ollamaTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		tools = append(tools, ot)
	}

	payload := map[string]any{
		"model":    req.Model,
		"messages": msgs,
		"stream":   true,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	options := map[string]any{}
	if req.Temperature > 0 {
		options["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		options["num_predict"] = req.MaxTokens
	}
	if len(options) > 0 {
		payload["options"] = options
	}

	httpReq, err := newJSONRequest(ctx, http.MethodPost, p.getBaseURL()+"/api/chat", payload, nil)
	if err != nil {
		return nil, err
	}
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ollama chat: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama chat: %w", readErrorBody(httpResp))
	}

	result := &ChatResponse{}
	var contentBuf strings.Builder

	scanner := bufio.NewScanner(httpResp.Body)
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var chunk struct {
			Message struct {
				Role      string           `json:"role"`
				Content   string           `json:"content"`
				ToolCalls []ollamaToolCall `json:"tool_calls"`
			} `json:"message"`
			Done            bool   `json:"done"`
			DoneReason      string `json:"done_reason"`
			PromptEvalCount int    `json:"prompt_eval_count"`
			EvalCount       int    `json:"eval_count"`
			Error           string `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			return nil, fmt.Errorf("ollama decode chunk: %w", err)
		}
		if chunk.Error != "" {
			return nil, fmt.Errorf("ollama error: %s", chunk.Error)
		}

		if chunk.Message.Content != "" {
			contentBuf.WriteString(chunk.Message.Content)
			emitEvent(onEvent, StreamEvent{
				Type:  EventDelta,
				Delta: chunk.Message.Content,
			})
		}

		for _, rawTC := range chunk.Message.ToolCalls {
			args := rawTC.Function.Arguments
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			tc := ToolCall{
				ID:        fmt.Sprintf("ollama-tc-%d", len(result.ToolCalls)+1),
				Name:      rawTC.Function.Name,
				Arguments: args,
			}
			result.ToolCalls = append(result.ToolCalls, tc)
			tcCopy := tc
			emitEvent(onEvent, StreamEvent{
				Type:     EventToolCall,
				ToolCall: &tcCopy,
			})
		}

		if chunk.Done {
			result.Usage = Usage{
				PromptTokens:     chunk.PromptEvalCount,
				CompletionTokens: chunk.EvalCount,
			}
			result.StopReason = chunk.DoneReason
			if result.StopReason == "" {
				if len(result.ToolCalls) > 0 {
					result.StopReason = "tool_calls"
				} else {
					result.StopReason = "stop"
				}
			}
			if result.Usage.PromptTokens > 0 || result.Usage.CompletionTokens > 0 {
				u := result.Usage
				emitEvent(onEvent, StreamEvent{Type: EventUsage, Usage: &u})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("ollama stream read: %w", err)
	}

	result.Content = contentBuf.String()
	emitEvent(onEvent, StreamEvent{Type: EventDone})
	return result, nil
}

func (p *OllamaProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	batchSize := p.batchSize
	if batchSize <= 0 {
		batchSize = defaultEmbedBatchSize
	}

	all := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[start:end]

		payload := map[string]any{
			"model": p.embedModel,
			"input": batch,
		}
		req, err := newJSONRequest(ctx, http.MethodPost, p.getBaseURL()+"/api/embed", payload, nil)
		if err != nil {
			return nil, err
		}
		resp, err := p.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("ollama embed: %w", err)
		}

		var out struct {
			Embeddings [][]float32 `json:"embeddings"`
		}
		if resp.StatusCode != http.StatusOK {
			err := readErrorBody(resp)
			_ = resp.Body.Close()
			return nil, fmt.Errorf("ollama embed: %w", err)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("ollama decode embed: %w", err)
		}
		_ = resp.Body.Close()

		all = append(all, out.Embeddings...)
	}
	return all, nil
}
