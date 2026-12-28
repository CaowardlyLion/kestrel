package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/mcp"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/scheduler"
)

type projectDocIndexerAdapter struct {
	mem *memory.Engine
}

func newProjectDocIndexerAdapter(mem *memory.Engine) scheduler.ProjectDocIndexer {
	if mem == nil {
		return nil
	}
	return projectDocIndexerAdapter{mem: mem}
}

func (a projectDocIndexerAdapter) IndexProjectDocs(ctx context.Context, projectID string) (int, error) {
	rep, err := a.mem.IndexProjectDocs(ctx, projectID)
	if err != nil {
		return 0, err
	}
	return rep.ChunksStored, nil
}

type projectSummaryItem struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	CreatedAt string `json:"created_at"`
}

func (s *Server) handleSyncProjectTasks(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	proj, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if strings.TrimSpace(proj.RootPath) == "" {
		writeError(w, http.StatusBadRequest, "project root_path is required")
		return
	}
	report, err := memory.SyncTasksFile(r.Context(), s.store, proj.ID, proj.RootPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleIndexProjectDocs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	report, err := s.mem.IndexProjectDocs(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleListProjectDocs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	docs, err := s.mem.ListProjectDocs(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if docs == nil {
		docs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"docs": docs})
}

func (s *Server) handleSearchProjectDocs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Query     string `json:"query"`
		Limit     int    `json:"limit"`
		LocalOnly bool   `json:"local_only"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	hits, err := s.mem.SearchProjectDocs(r.Context(), id, req.Query, true, req.Limit)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if hits == nil {
		hits = []memory.DocChunkHit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (s *Server) handleNightRun(w http.ResponseWriter, r *http.Request) {
	if s.night == nil {
		writeError(w, http.StatusServiceUnavailable, "night runner is not configured")
		return
	}
	report, err := s.night.RunNow(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleNightStatus(w http.ResponseWriter, r *http.Request) {
	if s.night == nil {
		writeJSON(w, http.StatusOK, map[string]any{"last_report": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"last_report": s.night.LastReport()})
}

func (s *Server) handleListProjectSummaries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, err := s.store.DB().QueryContext(
		r.Context(),
		`SELECT id, project_id, kind, summary, created_at
		 FROM project_summaries
		 WHERE project_id = ?
		 ORDER BY created_at DESC
		 LIMIT 20`,
		id,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = rows.Close() }()

	summaries := []projectSummaryItem{}
	for rows.Next() {
		var item projectSummaryItem
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.Kind, &item.Summary, &item.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		summaries = append(summaries, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summaries": summaries})
}

func (s *Server) handleInstallProjectMCP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Client          string `json:"client"`
		CapabilityToken string `json:"capability_token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	client := strings.TrimSpace(req.Client)
	capToken := strings.TrimSpace(req.CapabilityToken)
	if capToken == "" {
		if s.mcpBridge == nil {
			writeError(w, http.StatusServiceUnavailable, "mcp bridge is not configured")
			return
		}
		rawToken, _, err := s.mcpBridge.MintCapability(r.Context(), id, "", client, nil, 30*24*time.Hour)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		capToken = rawToken
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("resolve home directory: %v", err))
		return
	}
	binPath, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("resolve executable path: %v", err))
		return
	}

	port := 18789
	if s.cfg != nil && s.cfg.Port > 0 {
		port = s.cfg.Port
	}
	backendURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	configPath, err := mcp.InstallClientConfig(homeDir, client, binPath, capToken, backendURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"config_path": configPath,
		"token":       capToken,
	})
}

func (s *Server) handleImportMemories(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DrawerKind string `json:"drawer_kind"`
		DrawerKey  string `json:"drawer_key"`
		Source     string `json:"source"`
		Text       string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	report, err := memory.ImportTextToProposals(r.Context(), s.store, req.DrawerKind, req.DrawerKey, req.Source, req.Text)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleListMeetings(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	list, err := s.meetings.List(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if list == nil {
		list = []agent.Meeting{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	var req struct {
		Title          string   `json:"title"`
		Topic          string   `json:"topic"`
		ProjectID      string   `json:"project_id"`
		ParticipantIDs []string `json:"participant_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	m, err := s.meetings.Create(r.Context(), req.Title, req.Topic, req.ProjectID, req.ParticipantIDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleGetMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	id := r.PathValue("id")
	m, err := s.meetings.Get(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteMeeting(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	id := r.PathValue("id")
	if err := s.meetings.Delete(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUpdateMeetingParticipants(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	id := r.PathValue("id")
	var req struct {
		ParticipantIDs []string `json:"participant_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	m, err := s.meetings.UpdateParticipants(r.Context(), id, req.ParticipantIDs)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleRunMeetingRound(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	id := r.PathValue("id")
	var req struct {
		Prompt string `json:"prompt"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}

	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		flusher := prepareSSE(w)
		_, _ = s.meetings.RunRoundStream(r.Context(), id, req.Prompt, func(ev agent.ChatEvent) {
			data := ev.Data
			if data == nil {
				data = map[string]any{}
			}
			writeSSE(w, flusher, ev.Type, data)
		})
		return
	}

	m, err := s.meetings.RunRound(r.Context(), id, req.Prompt)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handlePromoteMeetingDecision(w http.ResponseWriter, r *http.Request) {
	if s.meetings == nil {
		writeError(w, http.StatusServiceUnavailable, "meeting service is not configured")
		return
	}
	id := r.PathValue("id")
	decisionID := r.PathValue("decisionId")
	var req struct {
		AgentID string `json:"agent_id"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	task, err := s.meetings.PromoteDecisionToTask(r.Context(), id, decisionID, req.AgentID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, task)
}
