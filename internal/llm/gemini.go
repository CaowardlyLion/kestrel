package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const defaultGeminiURL = "https://generativelanguage.googleapis.com/v1beta"

// GeminiProvider implements Provider for Google's Gemini API.
type GeminiProvider struct {
	mu      sync.RWMutex
	apiKey  string
	baseURL string
	client  *http.Client
}

// NewGeminiProvider creates a GeminiProvider with the given API key.
func NewGeminiProvider(apiKey string) *GeminiProvider {
	return &GeminiProvider{
		apiKey:  apiKey,
		baseURL: defaultGeminiURL,
		client:  &http.Client{},
	}
}

func (p *GeminiProvider) Name() string  { return "gemini" }
func (p *GeminiProvider) IsLocal() bool { return false }

// SetAPIKey updates the Gemini API key.
func (p *GeminiProvider) SetAPIKey(apiKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.apiKey = apiKey
}

// SetBaseURL overrides the Gemini API base URL (useful for testing).
func (p *GeminiProvider) SetBaseURL(baseURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(baseURL) == "" {
		p.baseURL = defaultGeminiURL
		return
	}
	p.baseURL = strings.TrimRight(baseURL, "/")
}

func (p *GeminiProvider) credentials() (apiKey, baseURL string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.apiKey, p.baseURL
}

func (p *GeminiProvider) headers(apiKey string) map[string]string {
	if apiKey == "" {
		return nil
	}
	return map[string]string{
		"x-goog-api-key": apiKey,
	}
}

func (p *GeminiProvider) ListModels(ctx context.Context) ([]string, error) {
	apiKey, baseURL := p.credentials()
	req, err := newJSONRequest(ctx, http.MethodGet, baseURL+"/models", nil, p.headers(apiKey))
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini list models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gemini list models: %w", readErrorBody(resp))
	}

	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("gemini decode models: %w", err)
	}
	models := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		name := strings.TrimPrefix(m.Name, "models/")
		if name != "" {
			models = append(models, name)
		}
	}
	return models, nil
}

func (p *GeminiProvider) StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error) {
	apiKey, baseURL := p.credentials()

	type gemFuncCall struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args,omitempty"`
	}
	type gemFuncResp struct {
		Name     string         `json:"name"`
		Response map[string]any `json:"response"`
	}
	type gemInlineData struct {
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	}
	type gemPart struct {
		Text             string         `json:"text,omitempty"`
		InlineData       *gemInlineData `json:"inlineData,omitempty"`
		FunctionCall     *gemFuncCall   `json:"functionCall,omitempty"`
		FunctionResponse *gemFuncResp   `json:"functionResponse,omitempty"`
	}
	type gemContent struct {
		Role  string    `json:"role"`
		Parts []gemPart `json:"parts"`
	}

	var contents []gemContent
	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		switch m.Role {
		case RoleUser:
			var parts []gemPart
			for _, img := range m.Images {
				mediaType, data := parseImageDataURI(img)
				if data == "" {
					continue
				}
				parts = append(parts, gemPart{
					InlineData: &gemInlineData{
						MimeType: mediaType,
						Data:     data,
					},
				})
			}
			if m.Content != "" || len(parts) == 0 {
				parts = append(parts, gemPart{Text: m.Content})
			}
			contents = append(contents, gemContent{
				Role:  "user",
				Parts: parts,
			})
		case RoleAssistant:
			var parts []gemPart
			if m.Content != "" {
				parts = append(parts, gemPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				args := tc.Arguments
				if len(args) == 0 {
					args = json.RawMessage(`{}`)
				}
				parts = append(parts, gemPart{
					FunctionCall: &gemFuncCall{
						Name: tc.Name,
						Args: args,
					},
				})
			}
			if len(parts) > 0 {
				contents = append(contents, gemContent{Role: "model", Parts: parts})
			}
		case RoleTool:
			var parts []gemPart
			for i < len(req.Messages) && req.Messages[i].Role == RoleTool {
				tm := req.Messages[i]
				name := tm.ToolName
				if name == "" {
					name = tm.ToolCallID
				}
				parts = append(parts, gemPart{
					FunctionResponse: &gemFuncResp{
						Name:     name,
						Response: map[string]any{"result": tm.Content},
					},
				})
				i++
			}
			i--
			contents = append(contents, gemContent{Role: "user", Parts: parts})
		}
	}

	payload := map[string]any{
		"contents": contents,
	}
	if req.SystemPrompt != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []gemPart{{Text: req.SystemPrompt}},
		}
	}
	if len(req.Tools) > 0 {
		type gemDecl struct {
			Name        string         `json:"name"`
			Description string         `json:"description,omitempty"`
			Parameters  map[string]any `json:"parameters,omitempty"`
		}
		decls := make([]gemDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			decls = append(decls, gemDecl{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			})
		}
		payload["tools"] = []map[string]any{
			{"functionDeclarations": decls},
		}
	}
	genCfg := map[string]any{}
	if req.Temperature > 0 {
		genCfg["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = req.MaxTokens
	}
	if len(genCfg) > 0 {
		payload["generationConfig"] = genCfg
	}

	modelPath := url.PathEscape(strings.TrimPrefix(req.Model, "models/"))
	endpoint := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", baseURL, modelPath)

	retryStatuses := map[int]bool{http.StatusTooManyRequests: true}
	httpResp, err := doWithRetry(ctx, p.client, retryStatuses, func() (*http.Request, error) {
		return newJSONRequest(ctx, http.MethodPost, endpoint, payload, p.headers(apiKey))
	})
	if err != nil {
		return nil, fmt.Errorf("gemini chat: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gemini chat: %w", readErrorBody(httpResp))
	}

	result := &ChatResponse{}
	var contentBuf strings.Builder

	err = scanSSE(httpResp.Body, func(ev sseEvent) error {
		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text         string `json:"text"`
						FunctionCall *struct {
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			UsageMetadata *struct {
				PromptTokenCount     int `json:"promptTokenCount"`
				CandidatesTokenCount int `json:"candidatesTokenCount"`
			} `json:"usageMetadata"`
		}
		if err := json.Unmarshal([]byte(ev.Data), &chunk); err != nil {
			return fmt.Errorf("gemini decode chunk: %w", err)
		}

		if len(chunk.Candidates) > 0 {
			cand := chunk.Candidates[0]
			for _, part := range cand.Content.Parts {
				if part.Text != "" {
					contentBuf.WriteString(part.Text)
					emitEvent(onEvent, StreamEvent{
						Type:  EventDelta,
						Delta: part.Text,
					})
				}
				if part.FunctionCall != nil {
					args := part.FunctionCall.Args
					if len(args) == 0 {
						args = json.RawMessage(`{}`)
					}
					tc := ToolCall{
						ID:        fmt.Sprintf("gemini-tc-%d", len(result.ToolCalls)+1),
						Name:      part.FunctionCall.Name,
						Arguments: args,
					}
					result.ToolCalls = append(result.ToolCalls, tc)
					tcCopy := tc
					emitEvent(onEvent, StreamEvent{
						Type:     EventToolCall,
						ToolCall: &tcCopy,
					})
				}
			}
			if cand.FinishReason != "" {
				result.StopReason = strings.ToLower(cand.FinishReason)
			}
		}

		if chunk.UsageMetadata != nil {
			result.Usage = Usage{
				PromptTokens:     chunk.UsageMetadata.PromptTokenCount,
				CompletionTokens: chunk.UsageMetadata.CandidatesTokenCount,
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gemini stream: %w", err)
	}

	result.Content = contentBuf.String()
	if result.Usage.PromptTokens > 0 || result.Usage.CompletionTokens > 0 {
		u := result.Usage
		emitEvent(onEvent, StreamEvent{Type: EventUsage, Usage: &u})
	}
	emitEvent(onEvent, StreamEvent{Type: EventDone})
	return result, nil
}
