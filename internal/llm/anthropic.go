package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const (
	defaultAnthropicURL     = "https://api.anthropic.com/v1"
	anthropicAPIVersion     = "2023-06-01"
	defaultAnthropicMaxToks = 4096
)

// AnthropicProvider implements Provider for Anthropic's Messages API.
type AnthropicProvider struct {
	mu      sync.RWMutex
	apiKey  string
	baseURL string
	client  *http.Client
}

// NewAnthropicProvider creates an AnthropicProvider with the given API key.
func NewAnthropicProvider(apiKey string) *AnthropicProvider {
	return &AnthropicProvider{
		apiKey:  apiKey,
		baseURL: defaultAnthropicURL,
		client:  &http.Client{},
	}
}

func (p *AnthropicProvider) Name() string  { return "anthropic" }
func (p *AnthropicProvider) IsLocal() bool { return false }

// SetAPIKey updates the Anthropic API key.
func (p *AnthropicProvider) SetAPIKey(apiKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.apiKey = apiKey
}

// SetBaseURL overrides the Anthropic API base URL (useful for testing).
func (p *AnthropicProvider) SetBaseURL(baseURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(baseURL) == "" {
		p.baseURL = defaultAnthropicURL
		return
	}
	p.baseURL = strings.TrimRight(baseURL, "/")
}

func (p *AnthropicProvider) credentials() (apiKey, baseURL string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.apiKey, p.baseURL
}

func (p *AnthropicProvider) headers(apiKey string) map[string]string {
	h := map[string]string{
		"anthropic-version": anthropicAPIVersion,
	}
	if apiKey != "" {
		h["x-api-key"] = apiKey
	}
	return h
}

func (p *AnthropicProvider) ListModels(ctx context.Context) ([]string, error) {
	apiKey, baseURL := p.credentials()
	req, err := newJSONRequest(ctx, http.MethodGet, baseURL+"/models", nil, p.headers(apiKey))
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic list models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic list models: %w", readErrorBody(resp))
	}

	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("anthropic decode models: %w", err)
	}
	models := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

func (p *AnthropicProvider) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error) {
	apiKey, baseURL := p.credentials()

	type antImageSource struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	}
	type antContentBlock struct {
		Type      string          `json:"type"`
		Text      string          `json:"text,omitempty"`
		Source    *antImageSource `json:"source,omitempty"`
		ID        string          `json:"id,omitempty"`
		Name      string          `json:"name,omitempty"`
		Input     json.RawMessage `json:"input,omitempty"`
		ToolUseID string          `json:"tool_use_id,omitempty"`
		Content   string          `json:"content,omitempty"`
	}
	type antMessage struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}

	var msgs []antMessage
	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		switch m.Role {
		case RoleUser:
			if len(m.Images) == 0 {
				msgs = append(msgs, antMessage{Role: "user", Content: m.Content})
				continue
			}
			var blocks []antContentBlock
			for _, img := range m.Images {
				mediaType, data := parseImageDataURI(img)
				if data == "" {
					continue
				}
				blocks = append(blocks, antContentBlock{
					Type: "image",
					Source: &antImageSource{
						Type:      "base64",
						MediaType: mediaType,
						Data:      data,
					},
				})
			}
			if m.Content != "" {
				blocks = append(blocks, antContentBlock{Type: "text", Text: m.Content})
			}
			msgs = append(msgs, antMessage{Role: "user", Content: blocks})
		case RoleAssistant:
			if len(m.ToolCalls) == 0 {
				msgs = append(msgs, antMessage{Role: "assistant", Content: m.Content})
				continue
			}
			var blocks []antContentBlock
			if m.Content != "" {
				blocks = append(blocks, antContentBlock{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := tc.Arguments
				if len(input) == 0 {
					input = json.RawMessage(`{}`)
				}
				blocks = append(blocks, antContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Name,
					Input: input,
				})
			}
			msgs = append(msgs, antMessage{Role: "assistant", Content: blocks})
		case RoleTool:
			// Merge consecutive tool messages into a single user turn of tool_result blocks.
			var blocks []antContentBlock
			for i < len(req.Messages) && req.Messages[i].Role == RoleTool {
				tm := req.Messages[i]
				blocks = append(blocks, antContentBlock{
					Type:      "tool_result",
					ToolUseID: tm.ToolCallID,
					Content:   tm.Content,
				})
				i++
			}
			i-- // compensate for outer loop increment
			msgs = append(msgs, antMessage{Role: "user", Content: blocks})
		}
	}

	type antTool struct {
		Name        string         `json:"name"`
		Description string         `json:"description,omitempty"`
		InputSchema map[string]any `json:"input_schema"`
	}
	var tools []antTool
	for _, t := range req.Tools {
		schema := t.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, antTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		})
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicMaxToks
	}

	payload := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"messages":   msgs,
		"stream":     true,
	}
	if req.SystemPrompt != "" {
		payload["system"] = req.SystemPrompt
	}
	if req.Temperature > 0 {
		payload["temperature"] = req.Temperature
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}

	retryStatuses := map[int]bool{
		http.StatusTooManyRequests: true,
		529:                        true, // Anthropic overloaded
	}
	httpResp, err := doWithRetry(ctx, p.client, retryStatuses, func() (*http.Request, error) {
		return newJSONRequest(ctx, http.MethodPost, baseURL+"/messages", payload, p.headers(apiKey))
	})
	if err != nil {
		return nil, fmt.Errorf("anthropic chat: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic chat: %w", readErrorBody(httpResp))
	}

	type activeToolBlock struct {
		id   string
		name string
		args strings.Builder
	}
	activeTools := make(map[int]*activeToolBlock)
	result := &ChatResponse{}
	var contentBuf strings.Builder

	err = scanSSE(httpResp.Body, func(ev sseEvent) error {
		var envelope struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message *struct {
				Usage *struct {
					InputTokens int `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			ContentBlock *struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta *struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage *struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(ev.Data), &envelope); err != nil {
			return fmt.Errorf("anthropic decode event: %w", err)
		}

		evType := envelope.Type
		if evType == "" {
			evType = ev.Event
		}

		switch evType {
		case "error":
			if envelope.Error != nil {
				return fmt.Errorf("anthropic stream error (%s): %s", envelope.Error.Type, envelope.Error.Message)
			}
			return fmt.Errorf("anthropic stream error")
		case "message_start":
			if envelope.Message != nil && envelope.Message.Usage != nil {
				result.Usage.PromptTokens = envelope.Message.Usage.InputTokens
			}
		case "content_block_start":
			if envelope.ContentBlock != nil && envelope.ContentBlock.Type == "tool_use" {
				activeTools[envelope.Index] = &activeToolBlock{
					id:   envelope.ContentBlock.ID,
					name: envelope.ContentBlock.Name,
				}
			}
		case "content_block_delta":
			if envelope.Delta == nil {
				break
			}
			switch envelope.Delta.Type {
			case "text_delta":
				if envelope.Delta.Text != "" {
					contentBuf.WriteString(envelope.Delta.Text)
					emitEvent(onEvent, StreamEvent{
						Type:  EventDelta,
						Delta: envelope.Delta.Text,
					})
				}
			case "input_json_delta":
				if tb, ok := activeTools[envelope.Index]; ok {
					tb.args.WriteString(envelope.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			if tb, ok := activeTools[envelope.Index]; ok {
				argsStr := strings.TrimSpace(tb.args.String())
				if argsStr == "" {
					argsStr = "{}"
				}
				tc := ToolCall{
					ID:        tb.id,
					Name:      tb.name,
					Arguments: json.RawMessage(argsStr),
				}
				result.ToolCalls = append(result.ToolCalls, tc)
				tcCopy := tc
				emitEvent(onEvent, StreamEvent{
					Type:     EventToolCall,
					ToolCall: &tcCopy,
				})
				delete(activeTools, envelope.Index)
			}
		case "message_delta":
			if envelope.Delta != nil && envelope.Delta.StopReason != "" {
				result.StopReason = envelope.Delta.StopReason
			}
			if envelope.Usage != nil {
				result.Usage.CompletionTokens = envelope.Usage.OutputTokens
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("anthropic stream: %w", err)
	}

	result.Content = contentBuf.String()
	if result.Usage.PromptTokens > 0 || result.Usage.CompletionTokens > 0 {
		u := result.Usage
		emitEvent(onEvent, StreamEvent{Type: EventUsage, Usage: &u})
	}
	emitEvent(onEvent, StreamEvent{Type: EventDone})
	return result, nil
}
