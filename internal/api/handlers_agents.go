package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/ericcao/kestrel/internal/db"
)

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.ListAgents(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if agents == nil {
		agents = []db.Agent{}
	}
	writeJSON(w, http.StatusOK, agents)
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var a db.Agent
	if err := decodeJSON(r, &a); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(a.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := s.store.CreateAgent(r.Context(), &a); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "agent", "create", a.ID, map[string]any{"name": a.Name, "provider": a.Provider, "model": a.Model})
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var patch struct {
		Name         *string  `json:"name"`
		Role         *string  `json:"role"`
		Description  *string  `json:"description"`
		Personality  *string  `json:"personality"`
		SystemPrompt *string  `json:"system_prompt"`
		Provider     *string  `json:"provider"`
		Model        *string  `json:"model"`
		Temperature  *float64 `json:"temperature"`
		MaxTokens    *int     `json:"max_tokens"`
		IsDefault    *bool    `json:"is_default"`
	}
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if patch.Name != nil {
		existing.Name = *patch.Name
	}
	if patch.Role != nil {
		existing.Role = *patch.Role
	}
	if patch.Description != nil {
		existing.Description = *patch.Description
	}
	if patch.Personality != nil {
		existing.Personality = *patch.Personality
	}
	if patch.SystemPrompt != nil {
		existing.SystemPrompt = *patch.SystemPrompt
	}
	if patch.Provider != nil {
		existing.Provider = *patch.Provider
	}
	if patch.Model != nil {
		existing.Model = *patch.Model
	}
	if patch.Temperature != nil {
		existing.Temperature = *patch.Temperature
	}
	if patch.MaxTokens != nil {
		existing.MaxTokens = *patch.MaxTokens
	}
	if patch.IsDefault != nil {
		existing.IsDefault = *patch.IsDefault
	}

	if err := s.store.UpdateAgent(r.Context(), existing); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "agent", "update", existing.ID, map[string]any{"name": existing.Name})
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteAgent(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "agent", "delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetAgentGrants(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	grants, err := s.store.ListToolGrants(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if grants == nil {
		grants = []db.AgentToolGrant{}
	}
	writeJSON(w, http.StatusOK, grants)
}

func (s *Server) handleUpdateAgentGrants(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var raw json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	var grants []db.AgentToolGrant
	var wrapper struct {
		Grants []db.AgentToolGrant `json:"grants"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Grants != nil {
		grants = wrapper.Grants
	} else if err := json.Unmarshal(raw, &grants); err != nil {
		writeError(w, http.StatusBadRequest, "invalid grants payload")
		return
	}

	if err := s.store.SetToolGrants(r.Context(), id, grants); err != nil {
		handleStoreErr(w, err)
		return
	}
	updated, err := s.store.ListToolGrants(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if updated == nil {
		updated = []db.AgentToolGrant{}
	}
	s.logAudit(r.Context(), "agent", "set_grants", id, map[string]any{"count": len(updated)})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListAgentSkills(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	skills, err := s.store.ListAgentSkills(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if skills == nil {
		skills = []db.AgentSkill{}
	}
	writeJSON(w, http.StatusOK, skills)
}

func (s *Server) handleCreateAgentSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var sk db.AgentSkill
	if err := decodeJSON(r, &sk); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(sk.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	sk.AgentID = id
	sk.ContentHash = sha256Hex(sk.Body)
	if err := s.store.UpsertAgentSkill(r.Context(), &sk); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sk)
}

func (s *Server) handleDeleteAgentSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	skillID := r.PathValue("skillId")

	skills, err := s.store.ListAgentSkills(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	targetName := skillID
	for _, sk := range skills {
		if sk.ID == skillID || sk.Name == skillID {
			targetName = sk.Name
			break
		}
	}

	if err := s.store.DeleteAgentSkill(r.Context(), id, targetName); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListProviderModels(w http.ResponseWriter, r *http.Request) {
	providers := map[string][]string{}
	if s.router != nil {
		providers = s.router.ListAllModels(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": providers,
	})
}
