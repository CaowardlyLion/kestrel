package api

import (
	"net/http"
	"strings"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/db"
)

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tasks, err := s.store.ListTasks(r.Context(), q.Get("project_id"), q.Get("status"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if tasks == nil {
		tasks = []db.Task{}
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var t db.Task
	if err := decodeJSON(r, &t); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(t.Title) == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	if err := s.store.CreateTask(r.Context(), &t); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.sched != nil && t.CronEnabled && strings.TrimSpace(t.CronExpr) != "" {
		_ = s.sched.Reload(r.Context())
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var patch struct {
		ProjectID   *string `json:"project_id"`
		AgentID     *string `json:"agent_id"`
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		Priority    *int    `json:"priority"`
		CronExpr    *string `json:"cron_expr"`
		CronEnabled *bool   `json:"cron_enabled"`
	}
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if patch.ProjectID != nil {
		existing.ProjectID = *patch.ProjectID
	}
	if patch.AgentID != nil {
		existing.AgentID = *patch.AgentID
	}
	if patch.Title != nil {
		existing.Title = *patch.Title
	}
	if patch.Description != nil {
		existing.Description = *patch.Description
	}
	if patch.Status != nil {
		existing.Status = *patch.Status
	}
	if patch.Priority != nil {
		existing.Priority = *patch.Priority
	}
	if patch.CronExpr != nil {
		existing.CronExpr = *patch.CronExpr
	}
	if patch.CronEnabled != nil {
		existing.CronEnabled = *patch.CronEnabled
	}

	if err := s.store.UpdateTask(r.Context(), existing); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.sched != nil && (patch.CronExpr != nil || patch.CronEnabled != nil) {
		_ = s.sched.Reload(r.Context())
	}
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteTask(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.sched != nil {
		_ = s.sched.Reload(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	agentID := t.AgentID
	if agentID == "" {
		def, err := s.store.GetDefaultAgent(r.Context())
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agentID = def.ID
	}

	run := db.TaskRun{
		TaskID:  t.ID,
		AgentID: agentID,
		Status:  "queued",
	}
	if err := s.store.CreateTaskRun(r.Context(), &run); err != nil {
		handleStoreErr(w, err)
		return
	}

	t.LastRunID = run.ID
	if t.Status == "backlog" || t.Status == "todo" {
		t.Status = "in_progress"
	}
	_ = s.store.UpdateTask(r.Context(), t)
	s.logAudit(r.Context(), "task", "run", t.ID, map[string]any{"run_id": run.ID, "agent_id": agentID})
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	taskID := r.URL.Query().Get("task_id")
	runs, err := s.store.ListTaskRuns(r.Context(), taskID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if runs == nil {
		runs = []db.TaskRun{}
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.store.GetTaskRun(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	steps, err := s.store.ListTaskRunSteps(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if steps == nil {
		steps = []db.TaskRunStep{}
	}

	type runWithSteps struct {
		*db.TaskRun
		Steps []db.TaskRunStep `json:"steps"`
	}
	writeJSON(w, http.StatusOK, runWithSteps{
		TaskRun: run,
		Steps:   steps,
	})
}

func (s *Server) handleRunEventsSSE(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetTaskRun(r.Context(), id); err != nil {
		handleStoreErr(w, err)
		return
	}

	flusher := prepareSSE(w)
	ch, unsub := s.agent.Broker().Subscribe(id)
	defer unsub()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data := ev.Data
			if data == nil {
				data = map[string]any{}
			}
			writeSSE(w, flusher, ev.Type, data)
			if ev.Type == "done" {
				return
			}
		}
	}
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.store.GetTaskRun(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if err := s.store.UpdateTaskRunStatus(r.Context(), id, "cancelled", run.ResultText, "cancelled by user", run.Iteration); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.agent != nil && s.agent.Broker() != nil {
		s.agent.Broker().Publish(id, agent.ChatEvent{
			Type: "status",
			Data: map[string]any{"status": "cancelled"},
		})
		s.agent.Broker().Publish(id, agent.ChatEvent{
			Type: "done",
			Data: map[string]any{"status": "cancelled"},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	approvals, err := s.store.ListApprovals(r.Context(), status)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if approvals == nil {
		approvals = []db.ToolApproval{}
	}
	writeJSON(w, http.StatusOK, approvals)
}

func (s *Server) handleApproveTool(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	appr, err := s.store.GetApproval(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if err := s.store.DecideApproval(r.Context(), id, "approved"); err != nil {
		handleStoreErr(w, err)
		return
	}

	if appr.RunID != "" && s.workers != nil {
		if err := s.workers.ResumeRun(r.Context(), appr.RunID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if appr.SessionID != "" && s.agent != nil {
		if _, err := s.agent.ExecuteApprovedChatTool(r.Context(), id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	updated, err := s.store.GetApproval(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "approval", "approve", id, map[string]any{
		"tool_name":  updated.ToolName,
		"run_id":     updated.RunID,
		"session_id": updated.SessionID,
	})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDenyTool(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DecideApproval(r.Context(), id, "denied"); err != nil {
		handleStoreErr(w, err)
		return
	}
	updated, err := s.store.GetApproval(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.logAudit(r.Context(), "approval", "deny", id, map[string]any{
		"tool_name":  updated.ToolName,
		"run_id":     updated.RunID,
		"session_id": updated.SessionID,
	})
	writeJSON(w, http.StatusOK, updated)
}
