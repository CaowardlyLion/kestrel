package api

import (
	"encoding/json"
	"fmt"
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

type exportedAgent struct {
	Name         string  `json:"name"`
	Role         string  `json:"role"`
	Description  string  `json:"description"`
	Personality  string  `json:"personality"`
	SystemPrompt string  `json:"system_prompt"`
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`
}

type exportedAgentSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

type agentExportBundle struct {
	SchemaVersion int                  `json:"schema_version"`
	Agent         exportedAgent        `json:"agent"`
	Skills        []exportedAgentSkill `json:"skills"`
}

func (s *Server) handleExportAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ag, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	skills, err := s.store.ListAgentSkills(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	outSkills := make([]exportedAgentSkill, 0, len(skills))
	for _, sk := range skills {
		outSkills = append(outSkills, exportedAgentSkill{
			Name:        sk.Name,
			Description: sk.Description,
			Body:        sk.Body,
		})
	}

	bundle := agentExportBundle{
		SchemaVersion: 1,
		Agent: exportedAgent{
			Name:         ag.Name,
			Role:         ag.Role,
			Description:  ag.Description,
			Personality:  ag.Personality,
			SystemPrompt: ag.SystemPrompt,
			Provider:     ag.Provider,
			Model:        ag.Model,
			Temperature:  ag.Temperature,
			MaxTokens:    ag.MaxTokens,
		},
		Skills: outSkills,
	}
	writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) handleImportAgent(w http.ResponseWriter, r *http.Request) {
	var bundle agentExportBundle
	if err := decodeJSON(r, &bundle); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if bundle.SchemaVersion != 0 && bundle.SchemaVersion != 1 {
		writeError(w, http.StatusBadRequest, "unsupported schema_version")
		return
	}
	baseName := strings.TrimSpace(bundle.Agent.Name)
	if baseName == "" {
		writeError(w, http.StatusBadRequest, "agent.name is required")
		return
	}

	existingAgents, err := s.store.ListAgents(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	taken := make(map[string]struct{}, len(existingAgents))
	for _, a := range existingAgents {
		taken[a.Name] = struct{}{}
	}
	finalName := uniqueImportedAgentName(baseName, taken)

	ag := db.Agent{
		Name:         finalName,
		Role:         bundle.Agent.Role,
		Description:  bundle.Agent.Description,
		Personality:  bundle.Agent.Personality,
		SystemPrompt: bundle.Agent.SystemPrompt,
		Provider:     bundle.Agent.Provider,
		Model:        bundle.Agent.Model,
		Temperature:  bundle.Agent.Temperature,
		MaxTokens:    bundle.Agent.MaxTokens,
	}
	if err := s.store.CreateAgent(r.Context(), &ag); err != nil {
		handleStoreErr(w, err)
		return
	}

	importedSkills := 0
	for _, sk := range bundle.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" {
			continue
		}
		skill := db.AgentSkill{
			AgentID:     ag.ID,
			Name:        name,
			Description: sk.Description,
			Body:        sk.Body,
			ContentHash: sha256Hex(sk.Body),
		}
		if err := s.store.UpsertAgentSkill(r.Context(), &skill); err != nil {
			handleStoreErr(w, err)
			return
		}
		importedSkills++
	}

	s.logAudit(r.Context(), "agent", "import", ag.ID, map[string]any{
		"name":         ag.Name,
		"skills_count": importedSkills,
	})
	writeJSON(w, http.StatusCreated, &ag)
}

func uniqueImportedAgentName(base string, taken map[string]struct{}) string {
	if _, exists := taken[base]; !exists {
		return base
	}
	candidate := base + " (imported)"
	if _, exists := taken[candidate]; !exists {
		return candidate
	}
	for i := 2; ; i++ {
		candidate = fmt.Sprintf("%s (imported %d)", base, i)
		if _, exists := taken[candidate]; !exists {
			return candidate
		}
	}
}
