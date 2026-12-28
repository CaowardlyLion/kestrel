package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/memory"
)

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status == "" {
		status = "active"
	}
	memories, err := s.store.ListMemories(r.Context(), q.Get("drawer_kind"), q.Get("drawer_key"), status)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if memories == nil {
		memories = []db.Memory{}
	}
	writeJSON(w, http.StatusOK, memories)
}

func (s *Server) handleCreateMemory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DrawerKind  string `json:"drawer_kind"`
		DrawerKey   string `json:"drawer_key"`
		TopicKey    string `json:"topic_key"`
		Layer       string `json:"layer"`
		Content     string `json:"content"`
		Importance  int    `json:"importance"`
		Source      string `json:"source"`
		Trust       string `json:"trust"`
		ForceDirect *bool  `json:"force_direct"`
		Reason      string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}
	if req.DrawerKind == "" {
		req.DrawerKind = "owner"
	}

	forceDirect := true
	if req.ForceDirect != nil {
		forceDirect = *req.ForceDirect
	}

	res, err := s.mem.Save(r.Context(), memory.SaveRequest{
		DrawerKind:  req.DrawerKind,
		DrawerKey:   req.DrawerKey,
		TopicKey:    req.TopicKey,
		Layer:       req.Layer,
		Content:     req.Content,
		Importance:  req.Importance,
		Source:      req.Source,
		Trust:       req.Trust,
		ForceDirect: forceDirect,
		ChangedBy:   "owner",
		Reason:      req.Reason,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if res.Proposed {
		writeJSON(w, http.StatusAccepted, res.Proposal)
		return
	}
	writeJSON(w, http.StatusCreated, res.Memory)
}

func (s *Server) handleSearchMemories(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query        string `json:"query"`
		DrawerKind   string `json:"drawer_kind"`
		DrawerKey    string `json:"drawer_key"`
		ProjectID    string `json:"project_id"`
		TaskID       string `json:"task_id"`
		IsLocalModel *bool  `json:"is_local_model"`
		Limit        int    `json:"limit"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	projectID := req.ProjectID
	if projectID == "" && req.DrawerKind == "project" {
		projectID = req.DrawerKey
	}
	taskID := req.TaskID
	if taskID == "" && req.DrawerKind == "task" {
		taskID = req.DrawerKey
	}
	isLocal := true
	if req.IsLocalModel != nil {
		isLocal = *req.IsLocalModel
	}

	results, err := s.mem.Recall(r.Context(), memory.RecallRequest{
		Query:        req.Query,
		ProjectID:    projectID,
		TaskID:       taskID,
		IsLocalModel: isLocal,
		Limit:        req.Limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	type memoryWithScore struct {
		*db.Memory
		Score float64 `json:"score"`
	}
	out := make([]memoryWithScore, 0, len(results))
	for _, r := range results {
		if req.DrawerKind != "" && r.Memory.DrawerKind != req.DrawerKind {
			continue
		}
		if req.DrawerKey != "" && r.Memory.DrawerKey != req.DrawerKey {
			continue
		}
		out = append(out, memoryWithScore{
			Memory: r.Memory,
			Score:  r.Score,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateMemory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Content   string `json:"content"`
		Reason    string `json:"reason"`
		ChangedBy string `json:"changed_by"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}
	mem, err := s.mem.Supersede(r.Context(), id, req.Content, req.ChangedBy, req.Reason)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mem)
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteMemory(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListMemoryVersions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	versions, err := s.store.ListMemoryVersions(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if versions == nil {
		versions = []db.MemoryVersion{}
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *Server) handleMemoryWhere(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mem, err := s.store.GetMemory(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var occurrences []memory.FileOccurrence
	if mem.DrawerKind == "project" && mem.DrawerKey != "" {
		occs, err := s.mem.WhereAppears(r.Context(), mem.DrawerKey, id)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		occurrences = occs
	}
	if occurrences == nil {
		occurrences = []memory.FileOccurrence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"memory_id":   id,
		"drawer_kind": mem.DrawerKind,
		"drawer_key":  mem.DrawerKey,
		"occurrences": occurrences,
	})
}

func (s *Server) handleListPinnedFacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	facts, err := s.store.ListPinnedFacts(r.Context(), q.Get("scope_kind"), q.Get("scope_key"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if facts == nil {
		facts = []db.PinnedFact{}
	}
	writeJSON(w, http.StatusOK, facts)
}

func (s *Server) handleCreatePinnedFact(w http.ResponseWriter, r *http.Request) {
	var f db.PinnedFact
	if err := decodeJSON(r, &f); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(f.Content) == "" {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}
	if f.ScopeKind == "" {
		f.ScopeKind = "global"
	}
	if err := s.store.UpsertPinnedFact(r.Context(), &f); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) handleDeletePinnedFact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeletePinnedFact(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListProposals(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	proposals, err := s.store.ListMemoryProposals(r.Context(), status)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if proposals == nil {
		proposals = []db.MemoryProposal{}
	}
	writeJSON(w, http.StatusOK, proposals)
}

func (s *Server) handleApproveProposal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.mem.ApproveProposal(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	updated, err := s.store.GetMemoryProposal(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRejectProposal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mem.RejectProposal(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	updated, err := s.store.GetMemoryProposal(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListHandoffs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	handoffs, err := s.store.ListHandoffs(r.Context(), q.Get("scope_kind"), q.Get("scope_id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if handoffs == nil {
		handoffs = []db.Handoff{}
	}
	writeJSON(w, http.StatusOK, handoffs)
}

func (s *Server) handleCreateHandoff(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScopeKind     string   `json:"scope_kind"`
		ScopeID       string   `json:"scope_id"`
		AgentID       string   `json:"agent_id"`
		Source        string   `json:"source"`
		Done          []string `json:"done"`
		Left          []string `json:"left"`
		Next          []string `json:"next"`
		Blockers      []string `json:"blockers"`
		Files         []string `json:"files"`
		Questions     []string `json:"questions"`
		DoneJSON      string   `json:"done_json"`
		LeftJSON      string   `json:"left_json"`
		NextJSON      string   `json:"next_json"`
		BlockersJSON  string   `json:"blockers_json"`
		FilesJSON     string   `json:"files_json"`
		QuestionsJSON string   `json:"questions_json"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.ScopeKind == "" {
		req.ScopeKind = "project"
	}

	h := db.Handoff{
		ScopeKind:     req.ScopeKind,
		ScopeID:       req.ScopeID,
		AgentID:       req.AgentID,
		Source:        req.Source,
		DoneJSON:      chooseJSONSlice(req.Done, req.DoneJSON),
		LeftJSON:      chooseJSONSlice(req.Left, req.LeftJSON),
		NextJSON:      chooseJSONSlice(req.Next, req.NextJSON),
		BlockersJSON:  chooseJSONSlice(req.Blockers, req.BlockersJSON),
		FilesJSON:     chooseJSONSlice(req.Files, req.FilesJSON),
		QuestionsJSON: chooseJSONSlice(req.Questions, req.QuestionsJSON),
	}

	created, err := s.mem.WriteHandoff(r.Context(), h)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func chooseJSONSlice(items []string, raw string) string {
	if len(items) > 0 {
		b, err := json.Marshal(items)
		if err == nil {
			return string(b)
		}
	}
	if strings.TrimSpace(raw) != "" {
		return raw
	}
	return "[]"
}

func (s *Server) handleListMemoryPlaces(w http.ResponseWriter, r *http.Request) {
	places, err := s.store.ListMemoryPlaceSettings(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if places == nil {
		places = []db.MemoryPlaceSetting{}
	}
	writeJSON(w, http.StatusOK, places)
}

func (s *Server) handleUpdateMemoryPlace(w http.ResponseWriter, r *http.Request) {
	var req db.MemoryPlaceSetting
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.DrawerKind) == "" {
		writeError(w, http.StatusBadRequest, "drawer_kind is required")
		return
	}
	if err := s.store.SetMemoryPlaceSetting(r.Context(), req.DrawerKind, req.DrawerKey, req.LocalOnly); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}
