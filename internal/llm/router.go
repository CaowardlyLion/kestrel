package llm

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Router manages all configured LLM providers and routes requests by provider name.
type Router struct {
	mu        sync.RWMutex
	providers map[string]Provider

	ollama    *OllamaProvider
	omlx      *OpenAIProvider
	openai    *OpenAIProvider
	anthropic *AnthropicProvider
	gemini    *GeminiProvider
}

// NewRouter initializes a Router with the standard providers:
// ollama, omlx, openai, anthropic, gemini, cli:claude, cli:codex, and cli:agy.
func NewRouter(anthropicKey, openaiKey, geminiKey, ollamaURL string) *Router {
	ollama := NewOllamaProvider(ollamaURL, "")
	openai := NewOpenAIProvider(openaiKey, "", false)
	anthropic := NewAnthropicProvider(anthropicKey)
	gemini := NewGeminiProvider(geminiKey)

	providers := map[string]Provider{
		"ollama":     ollama,
		"openai":     openai,
		"anthropic":  anthropic,
		"gemini":     gemini,
		"cli:claude": NewCLIProvider("cli:claude", ""),
		"cli:codex":  NewCLIProvider("cli:codex", ""),
		"cli:agy":    NewCLIProvider("cli:agy", ""),
	}

	return &Router{
		providers: providers,
		ollama:    ollama,
		openai:    openai,
		anthropic: anthropic,
		gemini:    gemini,
	}
}

// SetOMLX configures or updates the local OpenAI-compatible oMLX provider.
// If baseURL is empty, the omlx provider is unregistered.
func (r *Router) SetOMLX(baseURL, apiKey string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	normalized := NormalizeOpenAIBaseURL(baseURL)
	if normalized == "" {
		delete(r.providers, "omlx")
		r.omlx = nil
		return
	}
	if r.omlx == nil {
		r.omlx = NewNamedOpenAIProvider("omlx", apiKey, normalized, true)
		r.providers["omlx"] = r.omlx
		return
	}
	r.omlx.SetBaseURL(normalized)
	r.omlx.SetAPIKey(apiKey)
}

// NormalizeOpenAIBaseURL trims trailing slashes and appends /v1 when missing.
func NormalizeOpenAIBaseURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return ""
	}
	if !strings.HasSuffix(u, "/v1") {
		u += "/v1"
	}
	return u
}

// Register adds or replaces a provider in the router under p.Name().
func (r *Router) Register(p Provider) {
	if p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Name()] = p
}

// Unregister removes a provider from the router by name.
func (r *Router) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.providers, name)
}

// Get returns the configured Provider for name, or an error if unknown.
func (r *Router) Get(name string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("unknown llm provider %q", name)
	}
	return p, nil
}

// UpdateKeys updates API keys and the Ollama URL on the configured providers.
func (r *Router) UpdateKeys(anthropic, openai, gemini, ollamaURL string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.anthropic != nil {
		r.anthropic.SetAPIKey(anthropic)
	}
	if r.openai != nil {
		r.openai.SetAPIKey(openai)
	}
	if r.gemini != nil {
		r.gemini.SetAPIKey(gemini)
	}
	if r.ollama != nil {
		r.ollama.SetBaseURL(ollamaURL)
	}
}

// ListAllModels queries ListModels across all registered providers concurrently
// and returns a map of provider name -> model list for providers that succeed.
func (r *Router) ListAllModels(ctx context.Context) map[string][]string {
	r.mu.RLock()
	snapshot := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		snapshot = append(snapshot, p)
	}
	r.mu.RUnlock()

	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out = make(map[string][]string)
	)

	for _, p := range snapshot {
		wg.Add(1)
		go func(prov Provider) {
			defer wg.Done()
			models, err := prov.ListModels(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			out[prov.Name()] = models
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	return out
}
