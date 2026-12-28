package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/llm"
	"github.com/google/uuid"
)

// CustomProvider represents a user-configured LLM provider stored in SQLite.
type CustomProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	IsLocal   bool   `json:"is_local"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

var reservedProviderNames = map[string]bool{
	"ollama":     true,
	"openai":     true,
	"anthropic":  true,
	"gemini":     true,
	"cli:claude": true,
	"cli:codex":  true,
	"cli:agy":    true,
}

func customProviderKeySetting(id string) string {
	return "custom_provider_key_" + id
}

// LoadCustomProviders loads all persisted custom providers from SQLite and
// registers them on the LLM router.
func (s *Server) LoadCustomProviders(ctx context.Context) error {
	if s.store == nil || s.store.DB() == nil {
		return nil
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, name, kind, base_url, api_key, is_local, created_at, updated_at
		FROM custom_providers
		ORDER BY created_at ASC
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type providerRow struct {
		p      CustomProvider
		rowKey string
	}
	var list []providerRow
	for rows.Next() {
		var item providerRow
		var isLocalInt int
		if err := rows.Scan(&item.p.ID, &item.p.Name, &item.p.Kind, &item.p.BaseURL, &item.rowKey, &isLocalInt, &item.p.CreatedAt, &item.p.UpdatedAt); err != nil {
			return err
		}
		item.p.IsLocal = isLocalInt != 0
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_ = rows.Close()

	for _, item := range list {
		apiKey := item.rowKey
		if st, err := s.store.GetSetting(ctx, customProviderKeySetting(item.p.ID)); err == nil && st.Value != "" {
			apiKey = st.Value
		}
		s.registerCustomProvider(item.p, apiKey)
	}
	return nil
}

func (s *Server) registerCustomProvider(p CustomProvider, apiKey string) {
	if s.router == nil {
		return
	}
	if strings.EqualFold(p.Kind, "ollama") {
		s.router.Register(llm.NewNamedOllamaProvider(p.Name, p.BaseURL, ""))
		return
	}
	s.router.Register(llm.NewNamedOpenAIProvider(p.Name, apiKey, llm.NormalizeOpenAIBaseURL(p.BaseURL), p.IsLocal))
}

func (s *Server) handleListCustomProviders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, name, kind, base_url, api_key, is_local, created_at, updated_at
		FROM custom_providers
		ORDER BY created_at ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	type providerRow struct {
		p      CustomProvider
		rowKey string
	}
	var list []providerRow
	for rows.Next() {
		var item providerRow
		var isLocalInt int
		if err := rows.Scan(&item.p.ID, &item.p.Name, &item.p.Kind, &item.p.BaseURL, &item.rowKey, &isLocalInt, &item.p.CreatedAt, &item.p.UpdatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		item.p.IsLocal = isLocalInt != 0
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = rows.Close()

	out := make([]CustomProvider, 0, len(list))
	for _, item := range list {
		p := item.p
		if item.rowKey != "" {
			p.APIKey = maskedSecret
		} else if st, err := s.store.GetSetting(ctx, customProviderKeySetting(p.ID)); err == nil && st.Value != "" {
			p.APIKey = maskedSecret
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateCustomProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		IsLocal *bool  `json:"is_local"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	name := strings.TrimSpace(req.Name)
	baseURL := strings.TrimSpace(req.BaseURL)
	kind := strings.TrimSpace(req.Kind)
	apiKey := strings.TrimSpace(req.APIKey)

	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if baseURL == "" {
		writeError(w, http.StatusBadRequest, "base_url is required")
		return
	}
	if reservedProviderNames[strings.ToLower(name)] {
		writeError(w, http.StatusBadRequest, "provider name is reserved")
		return
	}
	if kind == "" {
		kind = "openai-compatible"
	}
	if kind != "openai-compatible" && kind != "ollama" {
		writeError(w, http.StatusBadRequest, "kind must be 'openai-compatible' or 'ollama'")
		return
	}

	isLocal := true
	if req.IsLocal != nil {
		isLocal = *req.IsLocal
	}
	isLocalInt := 0
	if isLocal {
		isLocalInt = 1
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	p := CustomProvider{
		ID:        uuid.NewString(),
		Name:      name,
		Kind:      kind,
		BaseURL:   baseURL,
		IsLocal:   isLocal,
		CreatedAt: now,
		UpdatedAt: now,
	}

	ctx := r.Context()
	if _, err := s.store.DB().ExecContext(ctx, `
		INSERT INTO custom_providers (id, name, kind, base_url, api_key, is_local, created_at, updated_at)
		VALUES (?, ?, ?, ?, '', ?, ?, ?)
	`, p.ID, p.Name, p.Kind, p.BaseURL, isLocalInt, p.CreatedAt, p.UpdatedAt); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "provider name already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if apiKey != "" {
		if err := s.store.SetSetting(ctx, customProviderKeySetting(p.ID), apiKey, true); err != nil {
			_, _ = s.store.DB().ExecContext(ctx, `DELETE FROM custom_providers WHERE id = ?`, p.ID)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		p.APIKey = maskedSecret
	}

	s.registerCustomProvider(p, apiKey)
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleDeleteCustomProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()

	var name string
	_ = s.store.DB().QueryRowContext(ctx, `SELECT name FROM custom_providers WHERE id = ?`, id).Scan(&name)

	res, err := s.store.DB().ExecContext(ctx, `DELETE FROM custom_providers WHERE id = ?`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	affected, err := res.RowsAffected()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if affected == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	if s.router != nil && name != "" {
		s.router.Unregister(name)
	}
	_, _ = s.store.DB().ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, customProviderKeySetting(id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
