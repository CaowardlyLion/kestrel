package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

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

const (
	maxProjectFileBytes    = 256 * 1024
	maxProjectGitDiffBytes = 64 * 1024
	projectGitTimeout      = 10 * time.Second
)

type projectPathError struct {
	status int
	msg    string
}

func (e *projectPathError) Error() string { return e.msg }

func resolveProjectPath(rootPath, rawRel string) (realRoot string, realTarget string, cleanRel string, err error) {
	root := strings.TrimSpace(rootPath)
	if root == "" {
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "project root_path is not configured"}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "invalid project root_path"}
	}
	realRoot, err = filepath.EvalSymlinks(absRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", "", &projectPathError{status: http.StatusNotFound, msg: "project root_path does not exist"}
		}
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "invalid project root_path"}
	}

	rel := strings.TrimSpace(rawRel)
	if rel == "" || rel == "." {
		return realRoot, realRoot, "", nil
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "absolute paths are not allowed"}
	}
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "path traversal is not allowed"}
		}
	}

	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == "." {
		return realRoot, realRoot, "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "path traversal is not allowed"}
	}

	joined := filepath.Join(realRoot, cleaned)
	realTarget, err = filepath.EvalSymlinks(joined)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", "", &projectPathError{status: http.StatusNotFound, msg: "path not found"}
		}
		return "", "", "", &projectPathError{status: http.StatusBadRequest, msg: "invalid path"}
	}
	if !isWithinRoot(realRoot, realTarget) {
		return "", "", "", &projectPathError{status: http.StatusForbidden, msg: "path escapes project root"}
	}

	return realRoot, realTarget, filepath.ToSlash(cleaned), nil
}

func isWithinRoot(realRoot, target string) bool {
	rel, err := filepath.Rel(realRoot, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func writeProjectPathErr(w http.ResponseWriter, err error) {
	var pe *projectPathError
	if errors.As(err, &pe) {
		writeError(w, pe.status, pe.msg)
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

type projectTreeEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

func (s *Server) handleProjectTree(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	realRoot, realTarget, cleanRel, err := resolveProjectPath(p.RootPath, r.URL.Query().Get("path"))
	if err != nil {
		writeProjectPathErr(w, err)
		return
	}

	info, err := os.Stat(realTarget)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is not a directory")
		return
	}

	dirEntries, err := os.ReadDir(realTarget)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	entries := make([]projectTreeEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if name == ".git" || name == "node_modules" {
			continue
		}

		fullChild := filepath.Join(realTarget, name)
		resolvedChild, err := filepath.EvalSymlinks(fullChild)
		if err != nil || !isWithinRoot(realRoot, resolvedChild) {
			continue
		}
		st, err := os.Stat(resolvedChild)
		if err != nil {
			continue
		}

		entryPath := name
		if cleanRel != "" {
			entryPath = cleanRel + "/" + name
		}
		size := st.Size()
		if st.IsDir() {
			size = 0
		}
		entries = append(entries, projectTreeEntry{
			Name:  name,
			Path:  entryPath,
			IsDir: st.IsDir(),
			Size:  size,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		li, lj := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"path":    cleanRel,
		"entries": entries,
	})
}

func (s *Server) handleProjectFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	_, realTarget, cleanRel, err := resolveProjectPath(p.RootPath, rawPath)
	if err != nil {
		writeProjectPathErr(w, err)
		return
	}

	info, err := os.Stat(realTarget)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	if info.Size() > maxProjectFileBytes {
		writeError(w, http.StatusBadRequest, "file exceeds 256 KiB limit")
		return
	}

	f, err := os.Open(realTarget)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxProjectFileBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(data) > maxProjectFileBytes {
		writeError(w, http.StatusBadRequest, "file exceeds 256 KiB limit")
		return
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		writeError(w, http.StatusBadRequest, "binary or non-UTF-8 files are not supported")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":    cleanRel,
		"content": string(data),
		"size":    len(data),
	})
}

func (s *Server) handleProjectGitDiff(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	realRoot, _, _, err := resolveProjectPath(p.RootPath, "")
	if err != nil {
		writeProjectPathErr(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), projectGitTimeout)
	defer cancel()

	statusCmd := exec.CommandContext(ctx, "git", "status", "--short", "--branch")
	statusCmd.Dir = realRoot
	statusOut, err := statusCmd.Output()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"is_git": false,
			"status": "",
			"diff":   "",
		})
		return
	}

	diffCmd := exec.CommandContext(ctx, "git", "diff")
	diffCmd.Dir = realRoot
	diffOut, err := diffCmd.Output()
	if err != nil {
		diffOut = nil
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"is_git": true,
		"status": capUTF8String(string(statusOut), maxProjectGitDiffBytes),
		"diff":   capUTF8String(string(diffOut), maxProjectGitDiffBytes),
	})
}

func capUTF8String(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s)[:maxBytes]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}
