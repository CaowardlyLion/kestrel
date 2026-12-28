package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

const defaultOpenAIURL = "https://api.openai.com/v1"

// OpenAIProvider implements Provider for OpenAI and OpenAI-compatible servers.
type OpenAIProvider struct {
	mu      sync.RWMutex
	name    string
	apiKey  string
	baseURL string
	local   bool
	client  *http.Client
}

// NewOpenAIProvider creates an OpenAIProvider. If baseURL is empty, it defaults
// to https://api.openai.com/v1. Set local=true for local OpenAI-compatible servers.
func NewOpenAIProvider(apiKey, baseURL string, local bool) *OpenAIProvider {
	return NewNamedOpenAIProvider("openai", apiKey, baseURL, local)
}

// NewNamedOpenAIProvider creates an OpenAI-compatible provider with a custom router name
// (e.g. "omlx", "lmstudio").
func NewNamedOpenAIProvider(name, apiKey, baseURL string, local bool) *OpenAIProvider {
	if strings.TrimSpace(name) == "" {
		name = "openai"
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultOpenAIURL
	}
	return &OpenAIProvider{
		name:    name,
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		local:   local,
		client:  &http.Client{},
	}
}

func (p *OpenAIProvider) Name() string  { return p.name }
func (p *OpenAIProvider) IsLocal() bool { return p.local }

// SetAPIKey updates the bearer token used for requests.
func (p *OpenAIProvider) SetAPIKey(apiKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.apiKey = apiKey
}

// SetBaseURL updates the API base URL.
func (p *OpenAIProvider) SetBaseURL(baseURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(baseURL) == "" {
		p.baseURL = defaultOpenAIURL
		return
	}
	p.baseURL = strings.TrimRight(baseURL, "/")
}

func (p *OpenAIProvider) credentials() (apiKey, baseURL string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.apiKey, p.baseURL
}

func (p *OpenAIProvider) headers(apiKey string) map[string]string {
	if apiKey == "" {
		return nil
	}
	return map[string]string{
		"Authorization": "Bearer " + apiKey,
	}
}

func (p *OpenAIProvider) ListModels(ctx context.Context) ([]string, error) {
	apiKey, baseURL := p.credentials()
	req, err := newJSONRequest(ctx, http.MethodGet, baseURL+"/models", nil, p.headers(apiKey))
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai list models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai list models: %w", readErrorBody(resp))
	}

	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("openai decode models: %w", err)
	}
	models := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

func (p *OpenAIProvider) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error) {
	apiKey, baseURL := p.credentials()

	type oaiImageURL struct {
		URL string `json:"url"`
	}
	type oaiContentPart struct {
		Type     string       `json:"type"`
		Text     string       `json:"text,omitempty"`
		ImageURL *oaiImageURL `json:"image_url,omitempty"`
	}
	type oaiToolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type oaiMessage struct {
		Role       string        `json:"role"`
		Content    any           `json:"content,omitempty"`
		ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
		ToolCallID string        `json:"tool_call_id,omitempty"`
	}

	msgs := make([]oaiMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, oaiMessage{Role: string(RoleSystem), Content: req.SystemPrompt})
	}
	for _, m := range req.Messages {
		om := oaiMessage{
			Role:       string(m.Role),
			ToolCallID: m.ToolCallID,
		}
		if len(m.Images) > 0 {
			parts := make([]oaiContentPart, 0, 1+len(m.Images))
			if m.Content != "" {
				parts = append(parts, oaiContentPart{Type: "text", Text: m.Content})
			}
			for _, img := range m.Images {
				imgURL := strings.TrimSpace(img)
				if imgURL == "" {
					continue
				}
				if !strings.HasPrefix(imgURL, "data:") && !strings.HasPrefix(imgURL, "http://") && !strings.HasPrefix(imgURL, "https://") {
					imgURL = "data:image/png;base64," + imgURL
				}
				parts = append(parts, oaiContentPart{
					Type:     "image_url",
					ImageURL: &oaiImageURL{URL: imgURL},
				})
			}
			om.Content = parts
		} else {
			om.Content = m.Content
		}
		for _, tc := range m.ToolCalls {
			var otc oaiToolCall
			otc.ID = tc.ID
			otc.Type = "function"
			otc.Function.Name = tc.Name
			if len(tc.Arguments) > 0 {
				otc.Function.Arguments = string(tc.Arguments)
			} else {
				otc.Function.Arguments = "{}"
			}
			om.ToolCalls = append(om.ToolCalls, otc)
		}
		msgs = append(msgs, om)
	}

	type oaiTool struct {
		Type     string `json:"type"`
		Function struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Parameters  map[string]any `json:"parameters"`
		} `json:"function"`
	}
	var tools []oaiTool
	for _, t := range req.Tools {
		var ot oaiTool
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
		"stream_options": map[string]any{
			"include_usage": true,
		},
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	if req.Temperature > 0 {
		payload["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}

	retryStatuses := map[int]bool{http.StatusTooManyRequests: true}
	httpResp, err := doWithRetry(ctx, p.client, retryStatuses, func() (*http.Request, error) {
		return newJSONRequest(ctx, http.MethodPost, baseURL+"/chat/completions", payload, p.headers(apiKey))
	})
	if err != nil {
		return nil, fmt.Errorf("openai chat: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai chat: %w", readErrorBody(httpResp))
	}

	type partialToolCall struct {
		id   string
		name string
		args strings.Builder
	}
	toolCallsByIdx := make(map[int]*partialToolCall)
	result := &ChatResponse{}
	var contentBuf strings.Builder

	err = scanSSE(httpResp.Body, func(ev sseEvent) error {
		if ev.Data == "[DONE]" {
			return nil
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(ev.Data), &chunk); err != nil {
			return fmt.Errorf("openai decode chunk: %w", err)
		}

		if len(chunk.Choices) > 0 {
			c := chunk.Choices[0]
			if c.Delta.Content != "" {
				contentBuf.WriteString(c.Delta.Content)
				emitEvent(onEvent, StreamEvent{
					Type:  EventDelta,
					Delta: c.Delta.Content,
				})
			}
			for _, dtc := range c.Delta.ToolCalls {
				ptc, ok := toolCallsByIdx[dtc.Index]
				if !ok {
					ptc = &partialToolCall{}
					toolCallsByIdx[dtc.Index] = ptc
				}
				if dtc.ID != "" {
					ptc.id = dtc.ID
				}
				if dtc.Function.Name != "" {
					ptc.name = dtc.Function.Name
				}
				if dtc.Function.Arguments != "" {
					ptc.args.WriteString(dtc.Function.Arguments)
				}
			}
			if c.FinishReason != "" {
				result.StopReason = c.FinishReason
			}
		}

		if chunk.Usage != nil {
			result.Usage = Usage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
			}
			u := result.Usage
			emitEvent(onEvent, StreamEvent{Type: EventUsage, Usage: &u})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("openai stream: %w", err)
	}

	if len(toolCallsByIdx) > 0 {
		indices := make([]int, 0, len(toolCallsByIdx))
		for idx := range toolCallsByIdx {
			indices = append(indices, idx)
		}
		sort.Ints(indices)

		for _, idx := range indices {
			ptc := toolCallsByIdx[idx]
			argsStr := strings.TrimSpace(ptc.args.String())
			if argsStr == "" {
				argsStr = "{}"
			}
			id := ptc.id
			if id == "" {
				id = fmt.Sprintf("openai-tc-%d", idx+1)
			}
			tc := ToolCall{
				ID:        id,
				Name:      ptc.name,
				Arguments: json.RawMessage(argsStr),
			}
			result.ToolCalls = append(result.ToolCalls, tc)
			tcCopy := tc
			emitEvent(onEvent, StreamEvent{
				Type:     EventToolCall,
				ToolCall: &tcCopy,
			})
		}
	}

	result.Content = contentBuf.String()
	emitEvent(onEvent, StreamEvent{Type: EventDone})
	return result, nil
}
