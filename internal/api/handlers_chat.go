package api

import (
	"net/http"
	"strings"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/db"
)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	sessions, err := s.store.ListSessions(r.Context(), projectID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if sessions == nil {
		sessions = []db.ChatSession{}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title     string `json:"title"`
		AgentID   string `json:"agent_id"`
		ProjectID string `json:"project_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		def, err := s.store.GetDefaultAgent(r.Context())
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agentID = def.ID
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "New Chat"
	}

	sess := db.ChatSession{
		Title:     title,
		AgentID:   agentID,
		ProjectID: strings.TrimSpace(req.ProjectID),
	}
	if err := s.store.CreateSession(r.Context(), &sess); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleUpdateSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		Title     *string `json:"title"`
		AgentID   *string `json:"agent_id"`
		ProjectID *string `json:"project_id"`
		Pinned    *bool   `json:"pinned"`
		Archived  *bool   `json:"archived"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	title := existing.Title
	if req.Title != nil {
		if trimmed := strings.TrimSpace(*req.Title); trimmed != "" {
			title = trimmed
		}
	}
	agentID := existing.AgentID
	if req.AgentID != nil {
		if trimmed := strings.TrimSpace(*req.AgentID); trimmed != "" {
			agentID = trimmed
		}
	}
	projectID := existing.ProjectID
	if req.ProjectID != nil {
		projectID = strings.TrimSpace(*req.ProjectID)
	}

	updated, err := s.store.UpdateSessionMeta(r.Context(), id, &title, &agentID, &projectID, req.Pinned, req.Archived)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteSession(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListSessionMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSession(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if msgs == nil {
		msgs = []db.ChatMessage{}
	}
	writeJSON(w, http.StatusOK, msgs)
}

func (s *Server) handleDeleteSessionMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	msgID := r.PathValue("msgId")
	truncateAfter := r.URL.Query().Get("truncate_after")

	var err error
	if truncateAfter == "1" || truncateAfter == "true" {
		err = s.store.DeleteMessagesFrom(r.Context(), sessionID, msgID, true)
	} else {
		err = s.store.DeleteMessage(r.Context(), sessionID, msgID)
	}
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChatSSE(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Content       string               `json:"content"`
		Images        []string             `json:"images"`
		Files         []agent.AttachedFile `json:"files"`
		ModelOverride string               `json:"model_override"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Content) == "" && len(req.Images) == 0 && len(req.Files) == 0 {
		writeError(w, http.StatusBadRequest, "content, images, or files is required")
		return
	}

	flusher := prepareSSE(w)
	opts := agent.ChatTurnOptions{
		Images:        req.Images,
		Files:         req.Files,
		ModelOverride: req.ModelOverride,
	}
	_ = s.agent.RunChatTurnWithOptions(r.Context(), id, req.Content, opts, func(ev agent.ChatEvent) {
		data := ev.Data
		if data == nil {
			data = map[string]any{}
		}
		writeSSE(w, flusher, ev.Type, data)
	})
}
