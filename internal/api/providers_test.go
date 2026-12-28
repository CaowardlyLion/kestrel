package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ericcao/kestrel/internal/llm"
)

func TestCustomProvidersCRUDAndDiscovery(t *testing.T) {
	const testAPIKey = "sk-custom-test-secret-123"

	fakeOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" && r.Method == http.MethodGet {
			if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []map[string]string{
					{"id": "lmstudio/qwen3-32b"},
					{"id": "lmstudio/deepseek-r1"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer fakeOpenAI.Close()

	srv, store, _ := newTestServer(t, true)

	// 1. Validation checks
	badPayloads := []map[string]any{
		{"name": "", "base_url": fakeOpenAI.URL},
		{"name": "lmstudio", "base_url": ""},
		{"name": "ollama", "base_url": fakeOpenAI.URL},
		{"name": "openai", "base_url": fakeOpenAI.URL},
		{"name": "anthropic", "base_url": fakeOpenAI.URL},
		{"name": "gemini", "base_url": fakeOpenAI.URL},
		{"name": "cli:claude", "base_url": fakeOpenAI.URL},
		{"name": "cli:codex", "base_url": fakeOpenAI.URL},
		{"name": "cli:agy", "base_url": fakeOpenAI.URL},
		{"name": "lmstudio", "kind": "unknown", "base_url": fakeOpenAI.URL},
	}
	for _, p := range badPayloads {
		rr := doReq(t, srv, http.MethodPost, "/api/providers/custom", p, nil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/providers/custom (%v) = %d, want 400: %s", p, rr.Code, rr.Body.String())
		}
	}

	// 2. Empty list initially
	rr := doReq(t, srv, http.MethodGet, "/api/providers/custom", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/providers/custom = %d: %s", rr.Code, rr.Body.String())
	}
	var initial []CustomProvider
	if err := json.Unmarshal(rr.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode initial list: %v", err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected empty list, got %d", len(initial))
	}

	// 3. Create custom provider
	rr = doReq(t, srv, http.MethodPost, "/api/providers/custom", map[string]any{
		"name":     "lmstudio",
		"kind":     "openai-compatible",
		"base_url": fakeOpenAI.URL,
		"api_key":  testAPIKey,
		"is_local": true,
	}, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/providers/custom = %d: %s", rr.Code, rr.Body.String())
	}
	var created CustomProvider
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.ID == "" || created.Name != "lmstudio" || created.Kind != "openai-compatible" || !created.IsLocal {
		t.Fatalf("unexpected created provider: %+v", created)
	}
	if created.APIKey != maskedSecret {
		t.Fatalf("created.APIKey = %q, want %q", created.APIKey, maskedSecret)
	}

	// Duplicate name returns 409
	rr = doReq(t, srv, http.MethodPost, "/api/providers/custom", map[string]any{
		"name":     "lmstudio",
		"base_url": fakeOpenAI.URL,
	}, nil)
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate POST /api/providers/custom = %d, want 409: %s", rr.Code, rr.Body.String())
	}

	// Verify API key is stored encrypted in settings
	st, err := store.GetSetting(context.Background(), customProviderKeySetting(created.ID))
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	if !st.Encrypted || st.Value != testAPIKey {
		t.Fatalf("stored setting = %+v, want encrypted=%v value=%q", st, true, testAPIKey)
	}

	// 4. List masks API key
	rr = doReq(t, srv, http.MethodGet, "/api/providers/custom", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/providers/custom = %d: %s", rr.Code, rr.Body.String())
	}
	var listed []CustomProvider
	if err := json.Unmarshal(rr.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listed: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID || listed[0].APIKey != maskedSecret {
		t.Fatalf("unexpected listed providers: %+v", listed)
	}

	// 5. Live model discovery via GET /api/providers/models
	rr = doReq(t, srv, http.MethodGet, "/api/providers/models", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/providers/models = %d: %s", rr.Code, rr.Body.String())
	}
	var modelsResp struct {
		Providers map[string][]string `json:"providers"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &modelsResp); err != nil {
		t.Fatalf("decode modelsResp: %v", err)
	}
	gotModels := modelsResp.Providers["lmstudio"]
	if !slices.Contains(gotModels, "lmstudio/qwen3-32b") || !slices.Contains(gotModels, "lmstudio/deepseek-r1") {
		t.Fatalf("expected lmstudio models in discovery, got %v", modelsResp.Providers)
	}

	// 6. LoadCustomProviders on a fresh router (simulating restart)
	freshRouter := llm.NewRouter("", "", "", "")
	srv2 := NewServer(srv.cfg, store, srv.auth, freshRouter, srv.mem, srv.sandbox, srv.tools, srv.agent, srv.workers, srv.sched, srv.mcpBridge)
	if err := srv2.LoadCustomProviders(context.Background()); err != nil {
		t.Fatalf("LoadCustomProviders: %v", err)
	}
	rr = doReq(t, srv2, http.MethodGet, "/api/providers/models", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/providers/models on restarted server = %d: %s", rr.Code, rr.Body.String())
	}
	var modelsResp2 struct {
		Providers map[string][]string `json:"providers"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &modelsResp2); err != nil {
		t.Fatalf("decode modelsResp2: %v", err)
	}
	if !slices.Contains(modelsResp2.Providers["lmstudio"], "lmstudio/qwen3-32b") {
		t.Fatalf("expected lmstudio models after LoadCustomProviders, got %v", modelsResp2.Providers)
	}

	// 7. Delete custom provider
	rr = doReq(t, srv, http.MethodDelete, "/api/providers/custom/"+created.ID, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/providers/custom/%s = %d: %s", created.ID, rr.Code, rr.Body.String())
	}
	if _, err := store.GetSetting(context.Background(), customProviderKeySetting(created.ID)); err == nil {
		t.Fatalf("expected encrypted setting to be deleted")
	}

	// Deleting again returns 404
	rr = doReq(t, srv, http.MethodDelete, "/api/providers/custom/"+created.ID, nil, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d, want 404", rr.Code)
	}

	// List is empty again
	rr = doReq(t, srv, http.MethodGet, "/api/providers/custom", nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/providers/custom after delete = %d", rr.Code)
	}
	var afterDelete []CustomProvider
	if err := json.Unmarshal(rr.Body.Bytes(), &afterDelete); err != nil {
		t.Fatalf("decode afterDelete: %v", err)
	}
	if len(afterDelete) != 0 {
		t.Fatalf("expected 0 providers after delete, got %d", len(afterDelete))
	}
}
