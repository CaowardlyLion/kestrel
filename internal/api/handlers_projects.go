package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if projects == nil {
		projects = []db.Project{}
	}
	writeJSON(w, http.StatusOK, projects)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var p db.Project
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(p.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if strings.TrimSpace(p.Slug) == "" {
		p.Slug = slugify(p.Name)
	}
	if err := s.store.CreateProject(r.Context(), &p); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var patch struct {
		Name        *string `json:"name"`
		Slug        *string `json:"slug"`
		RootPath    *string `json:"root_path"`
		Description *string `json:"description"`
		SyncFiles   *bool   `json:"sync_files"`
		LocalOnly   *bool   `json:"local_only"`
	}
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if patch.Name != nil {
		existing.Name = *patch.Name
	}
	if patch.Slug != nil {
		existing.Slug = *patch.Slug
	}
	if patch.RootPath != nil {
		existing.RootPath = *patch.RootPath
	}
	if patch.Description != nil {
		existing.Description = *patch.Description
	}
	if patch.SyncFiles != nil {
		existing.SyncFiles = *patch.SyncFiles
	}
	if patch.LocalOnly != nil {
		existing.LocalOnly = *patch.LocalOnly
	}

	if err := s.store.UpdateProject(r.Context(), existing); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteProject(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSyncProjectFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	report, err := s.mem.SyncProjectFiles(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"files":   report.WrittenFiles,
		"skipped": report.SkippedFiles,
		"message": "Synced AGENTS.md & project context.",
	})
}

func (s *Server) handleListProjectCapabilities(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	caps, err := s.store.ListSessionCapabilities(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if caps == nil {
		caps = []db.SessionCapability{}
	}
	writeJSON(w, http.StatusOK, caps)
}

func (s *Server) handleCreateProjectCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ClientName string   `json:"client_name"`
		AgentID    string   `json:"agent_id"`
		Scopes     []string `json:"scopes"`
		TTLHours   int      `json:"ttl_hours"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	ttl := time.Duration(req.TTLHours) * time.Hour
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}

	rawToken, capRec, err := s.mcpBridge.MintCapability(r.Context(), id, req.AgentID, req.ClientName, req.Scopes, ttl)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var scopes []string
	_ = json.Unmarshal([]byte(capRec.ScopesJSON), &scopes)

	s.logAudit(r.Context(), "capability", "create", capRec.ID, map[string]any{
		"project_id":  capRec.ProjectID,
		"client_name": capRec.ClientName,
		"agent_id":    capRec.AgentID,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          capRec.ID,
		"project_id":  capRec.ProjectID,
		"agent_id":    capRec.AgentID,
		"client_name": capRec.ClientName,
		"scopes":      scopes,
		"scopes_json": capRec.ScopesJSON,
		"token":       rawToken,
		"expires_at":  capRec.ExpiresAt,
		"created_at":  capRec.CreatedAt,
	})
}

func (s *Server) handleRevokeCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.RevokeSessionCapability(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "capability", "revoke", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMCPCall(w http.ResponseWriter, r *http.Request) {
	capToken := strings.TrimSpace(r.Header.Get("X-Kestrel-Capability"))
	if capToken == "" {
		writeError(w, http.StatusUnauthorized, "missing X-Kestrel-Capability header")
		return
	}

	var req struct {
		Tool      string          `json:"tool"`
		Name      string          `json:"name"`
		Args      json.RawMessage `json:"args"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	toolName := strings.TrimSpace(req.Tool)
	if toolName == "" {
		toolName = strings.TrimSpace(req.Name)
	}
	if toolName == "" {
		writeError(w, http.StatusBadRequest, "tool is required")
		return
	}

	args := req.Args
	if len(args) == 0 {
		args = req.Arguments
	}

	res, err := s.mcpBridge.Call(r.Context(), capToken, toolName, args)
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "invalid capability"), strings.Contains(msg, "capability lookup failed"), strings.Contains(msg, "revoked"), strings.Contains(msg, "expired"):
			writeError(w, http.StatusUnauthorized, msg)
		case strings.Contains(msg, "lacks scope"), strings.Contains(msg, "local-only"):
			writeError(w, http.StatusForbidden, msg)
		default:
			writeError(w, http.StatusBadRequest, msg)
		}
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}
