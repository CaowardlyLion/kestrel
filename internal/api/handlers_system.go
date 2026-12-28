package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/auth"
)

const maskedSecret = "********"

var secretSettingKeys = map[string]bool{
	"anthropic_api_key": true,
	"openai_api_key":    true,
	"gemini_api_key":    true,
	"omlx_api_key":      true,
}

var internalAuthSettingKeys = map[string]bool{
	"owner_password_hash": true,
	"session_signing_key": true,
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	dbOK := s.store != nil && s.store.DB() != nil && s.store.DB().PingContext(ctx) == nil
	dockerAvail := s.sandbox != nil && s.sandbox.Available(ctx)

	ollamaURL := ""
	embedModel := ""
	if s.cfg != nil {
		ollamaURL = s.cfg.OllamaURL
		embedModel = s.cfg.EmbedModel
	}
	if s.store != nil {
		if st, err := s.store.GetSetting(ctx, "ollama_url"); err == nil && strings.TrimSpace(st.Value) != "" {
			ollamaURL = strings.TrimSpace(st.Value)
		}
		if st, err := s.store.GetSetting(ctx, "embedding_model"); err == nil && strings.TrimSpace(st.Value) != "" {
			embedModel = strings.TrimSpace(st.Value)
		}
	}

	ollamaAvail := checkOllamaAvailable(ctx, ollamaURL)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"version":          "1.0.0",
		"db_ok":            dbOK,
		"docker_available": dockerAvail,
		"dockerAvailable":  dockerAvail,
		"ollama_available": ollamaAvail,
		"ollamaUrl":        ollamaURL,
		"embedModel":       embedModel,
	})
}

func checkOllamaAvailable(ctx context.Context, ollamaURL string) bool {
	if strings.TrimSpace(ollamaURL) == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(ollamaURL, "/")+"/api/tags", nil)
	if err != nil {
		return false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (s *Server) handleOllamaPull(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if r.Body != nil {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}

	ctx := r.Context()
	ollamaURL := ""
	embedModel := ""
	if s.cfg != nil {
		ollamaURL = s.cfg.OllamaURL
		embedModel = s.cfg.EmbedModel
	}
	if s.store != nil {
		if st, err := s.store.GetSetting(ctx, "ollama_url"); err == nil && strings.TrimSpace(st.Value) != "" {
			ollamaURL = strings.TrimSpace(st.Value)
		}
		if st, err := s.store.GetSetting(ctx, "embedding_model"); err == nil && strings.TrimSpace(st.Value) != "" {
			embedModel = strings.TrimSpace(st.Value)
		}
	}
	if strings.TrimSpace(ollamaURL) == "" {
		writeError(w, http.StatusBadRequest, "ollama_url is not configured")
		return
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(embedModel)
	}
	if model == "" {
		model = "qwen3-embedding:0.6b"
	}

	payload, err := json.Marshal(map[string]any{
		"name":   model,
		"stream": false,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	pullCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	endpoint := strings.TrimRight(ollamaURL, "/") + "/api/pull"
	httpReq, err := http.NewRequestWithContext(pullCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(httpReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("ollama pull failed: %v", err))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("read ollama response: %v", err))
		return
	}

	var pullResp map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &pullResp)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if errMsg, ok := pullResp["error"].(string); ok && errMsg != "" {
			writeError(w, http.StatusBadGateway, errMsg)
			return
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf("ollama pull returned status %d", resp.StatusCode))
		return
	}
	if errMsg, ok := pullResp["error"].(string); ok && errMsg != "" {
		writeError(w, http.StatusBadGateway, errMsg)
		return
	}

	status := "success"
	if sVal, ok := pullResp["status"].(string); ok && sVal != "" {
		status = sVal
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"model":  model,
		"status": status,
	})
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	noAuth := s.cfg != nil && s.cfg.NoAuth
	setupComplete := false
	if s.auth != nil {
		done, err := s.auth.IsSetupComplete()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		setupComplete = done
	}

	authenticated := noAuth
	if !authenticated && s.auth != nil {
		token := extractRequestToken(r)
		authenticated = s.auth.ValidateToken(token)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"setupComplete": setupComplete,
		"initialized":   setupComplete,
		"needsSetup":    !setupComplete,
		"needs_setup":   !setupComplete,
		"noAuth":        noAuth,
		"no_auth":       noAuth,
		"authenticated": authenticated,
	})
}

func (s *Server) handleSetupInit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	token, err := s.auth.InitOwner(req.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrEmptyPassword):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, auth.ErrAlreadySetup):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	setSessionCookie(w, token)
	s.logAudit(r.Context(), "auth", "setup_init", "owner", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": token,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	token, err := s.auth.Login(req.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotSetup):
			writeError(w, http.StatusPreconditionRequired, err.Error())
		case errors.Is(err, auth.ErrInvalidCreds):
			writeError(w, http.StatusUnauthorized, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	setSessionCookie(w, token)
	s.logAudit(r.Context(), "auth", "login", "owner", nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": token,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	s.logAudit(r.Context(), "auth", "logout", "owner", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.buildSettingsMap(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	ctx := r.Context()
	updatedKeys := make([]string, 0, len(payload))
	for k, v := range payload {
		if internalAuthSettingKeys[k] {
			continue
		}
		strVal := fmt.Sprintf("%v", v)
		if v == nil {
			strVal = ""
		}
		isSecret := secretSettingKeys[k]
		if isSecret && strVal == maskedSecret {
			continue
		}
		if err := s.store.SetSetting(ctx, k, strVal, isSecret); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		updatedKeys = append(updatedKeys, k)
	}

	s.syncRouterKeys(ctx)
	s.logAudit(ctx, "settings", "update", "", map[string]any{"keys": updatedKeys})

	out, err := s.buildSettingsMap(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) buildSettingsMap(ctx context.Context) (map[string]any, error) {
	settings, err := s.store.ListSettings(ctx)
	if err != nil {
		return nil, err
	}

	out := map[string]any{}
	if s.cfg != nil {
		if s.cfg.OllamaURL != "" {
			out["ollama_url"] = s.cfg.OllamaURL
		}
		if s.cfg.EmbedModel != "" {
			out["embedding_model"] = s.cfg.EmbedModel
		}
		if s.cfg.OMLXURL != "" {
			out["omlx_url"] = s.cfg.OMLXURL
		}
		if s.cfg.OMLXAPIKey != "" {
			out["omlx_api_key"] = maskedSecret
		}
		if s.cfg.AnthropicAPIKey != "" {
			out["anthropic_api_key"] = maskedSecret
		}
		if s.cfg.OpenAIAPIKey != "" {
			out["openai_api_key"] = maskedSecret
		}
		if s.cfg.GeminiAPIKey != "" {
			out["gemini_api_key"] = maskedSecret
		}
	}

	for _, st := range settings {
		if internalAuthSettingKeys[st.Key] {
			continue
		}
		out[st.Key] = st.Value
	}
	return out, nil
}

func (s *Server) syncRouterKeys(ctx context.Context) {
	if s.router == nil {
		return
	}
	var anth, oai, gem, ollamaURL, omlxURL, omlxKey string
	if s.cfg != nil {
		anth = s.cfg.AnthropicAPIKey
		oai = s.cfg.OpenAIAPIKey
		gem = s.cfg.GeminiAPIKey
		ollamaURL = s.cfg.OllamaURL
		omlxURL = s.cfg.OMLXURL
		omlxKey = s.cfg.OMLXAPIKey
	}
	if st, err := s.store.GetSetting(ctx, "anthropic_api_key"); err == nil && st.Value != "" {
		anth = st.Value
	}
	if st, err := s.store.GetSetting(ctx, "openai_api_key"); err == nil && st.Value != "" {
		oai = st.Value
	}
	if st, err := s.store.GetSetting(ctx, "gemini_api_key"); err == nil && st.Value != "" {
		gem = st.Value
	}
	if st, err := s.store.GetSetting(ctx, "ollama_url"); err == nil && st.Value != "" {
		ollamaURL = st.Value
	}
	if st, err := s.store.GetSetting(ctx, "omlx_url"); err == nil {
		if strings.TrimSpace(st.Value) != "" {
			omlxURL = strings.TrimSpace(st.Value)
		}
	}
	if st, err := s.store.GetSetting(ctx, "omlx_api_key"); err == nil && st.Value != "" {
		omlxKey = st.Value
	}
	s.router.UpdateKeys(anth, oai, gem, ollamaURL)
	s.router.SetOMLX(omlxURL, omlxKey)
}

func setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(auth.SessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func extractRequestToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
