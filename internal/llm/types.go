package llm

import (
	"context"
	"encoding/json"
	"strings"
)

// Role identifies the sender of a conversation message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
	RoleSystem    Role = "system"
)

// Stream event types emitted during streaming chat responses.
const (
	EventDelta    = "delta"
	EventToolCall = "tool_call"
	EventUsage    = "usage"
	EventDone     = "done"
)

// Message represents a single turn in a conversation.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	Images     []string   `json:"images,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolName   string     `json:"tool_name,omitempty"`
}

// ToolDef describes a callable tool exposed to an LLM.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall represents a model's request to invoke a tool.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Usage reports token counts for a chat completion.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

// ChatRequest configures a streaming chat completion request.
type ChatRequest struct {
	Model           string
	SystemPrompt    string
	Messages        []Message
	Tools           []ToolDef
	Temperature     float64
	MaxTokens       int
	ProjectRoot     string
	CapabilityToken string
}

// StreamEvent is a single incremental update delivered to onEvent.
type StreamEvent struct {
	Type     string    `json:"type"`
	Delta    string    `json:"delta,omitempty"`
	ToolCall *ToolCall `json:"tool_call,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"`
}

// ChatResponse is the aggregated result of a chat completion.
type ChatResponse struct {
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	Usage      Usage      `json:"usage"`
	StopReason string     `json:"stop_reason,omitempty"`
}

// Provider is the common interface implemented by all LLM backends.
type Provider interface {
	Name() string
	IsLocal() bool
	ListModels(ctx context.Context) ([]string, error)
	StreamChat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (*ChatResponse, error)
}

// Embedder generates vector embeddings for text inputs.
type Embedder interface {
	Model() string
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// parseImageDataURI extracts the MIME media type and raw base64 payload from
// a data URI (e.g. "data:image/jpeg;base64,...") or raw base64 string.
func parseImageDataURI(img string) (mediaType, data string) {
	img = strings.TrimSpace(img)
	if img == "" {
		return "", ""
	}
	mediaType = "image/png"
	if strings.HasPrefix(img, "data:") {
		if idx := strings.IndexByte(img, ','); idx != -1 {
			meta := img[len("data:"):idx]
			data = img[idx+1:]
			if semi := strings.IndexByte(meta, ';'); semi != -1 {
				meta = meta[:semi]
			}
			if meta != "" {
				mediaType = meta
			}
			return mediaType, data
		}
	}
	return mediaType, img
}
