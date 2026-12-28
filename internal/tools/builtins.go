package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/sandbox"
)

type funcTool struct {
	name        string
	description string
	parameters  map[string]any
	defaultMode string
	execute     func(ctx context.Context, execCtx ExecContext, rawArgs json.RawMessage) (string, error)
}

func (t *funcTool) Name() string               { return t.name }
func (t *funcTool) Description() string        { return t.description }
func (t *funcTool) Parameters() map[string]any { return t.parameters }
func (t *funcTool) DefaultMode() string        { return t.defaultMode }
func (t *funcTool) Execute(ctx context.Context, execCtx ExecContext, rawArgs json.RawMessage) (string, error) {
	return t.execute(ctx, execCtx, rawArgs)
}

func (r *Registry) registerBuiltins() {
	builtins := []Tool{
		// Memory tools (allow)
		r.newMemoryRecallTool(),
		r.newMemorySaveTool(),
		r.newMemorySupersedeTool(),
		r.newMemoryProposeTool(),
		r.newMemoryHandoffTool(),
		r.newMemoryWhereTool(),
		// Skill guide tool (allow)
		r.newGuideReadTool(),
		// Scoped workspace file tools
		r.newFileReadTool(),
		r.newFileListTool(),
		r.newFileSearchTool(),
		r.newFileWriteTool(),
		// Docker shell tool (ask)
		r.newShellExecTool(),
		// Task & delegation tools
		r.newTaskCreateTool(),
		r.newTaskUpdateTool(),
		r.newDelegateToAgentTool(),
	}
	for _, t := range builtins {
		r.Register(t)
	}
}

func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var args T
	if len(raw) == 0 {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("invalid arguments: %w", err)
	}
	return args, nil
}

func marshalResult(v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("marshal result: %w", err)
	}
	return string(b), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// --- Memory Tools ---

func (r *Registry) newMemoryRecallTool() Tool {
	return &funcTool{
		name:        "memory_recall",
		description: "Recall relevant memories for a query within the current project or task.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":      map[string]any{"type": "string", "description": "Search query"},
				"project_id": map[string]any{"type": "string", "description": "Optional project ID"},
				"task_id":    map[string]any{"type": "string", "description": "Optional task ID"},
				"limit":      map[string]any{"type": "integer", "description": "Max results (default 10)"},
			},
			"required": []string{"query"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				Query     string `json:"query"`
				ProjectID string `json:"project_id"`
				TaskID    string `json:"task_id"`
				Limit     int    `json:"limit"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Query) == "" {
				return "", errors.New("query is required")
			}
			if args.Limit <= 0 {
				args.Limit = 10
			}
			res, err := r.mem.Recall(
				ctx,
				args.Query,
				firstNonEmpty(args.ProjectID, execCtx.ProjectID),
				firstNonEmpty(args.TaskID, execCtx.TaskID),
				execCtx.IsLocalModel,
				args.Limit,
			)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

func (r *Registry) newMemorySaveTool() Tool {
	return &funcTool{
		name:        "memory_save",
		description: "Save a durable memory entry to a drawer.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"drawer_kind": map[string]any{"type": "string", "description": "Drawer kind (e.g. project, global, agent)"},
				"drawer_key":  map[string]any{"type": "string", "description": "Drawer key (e.g. project ID)"},
				"topic_key":   map[string]any{"type": "string", "description": "Topic key"},
				"content":     map[string]any{"type": "string", "description": "Memory content"},
				"importance":  map[string]any{"type": "integer", "description": "Importance 1-10 (default 5)"},
				"source":      map[string]any{"type": "string", "description": "Source identifier"},
			},
			"required": []string{"topic_key", "content"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				DrawerKind string `json:"drawer_kind"`
				DrawerKey  string `json:"drawer_key"`
				TopicKey   string `json:"topic_key"`
				Content    string `json:"content"`
				Importance int    `json:"importance"`
				Source     string `json:"source"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Content) == "" {
				return "", errors.New("content is required")
			}
			drawerKind := args.DrawerKind
			if drawerKind == "" {
				if execCtx.ProjectID != "" {
					drawerKind = "project"
				} else {
					drawerKind = "global"
				}
			}
			drawerKey := firstNonEmpty(args.DrawerKey, execCtx.ProjectID, "global")
			importance := args.Importance
			if importance <= 0 {
				importance = 5
			}
			source := firstNonEmpty(args.Source, execCtx.AgentID, "agent")
			res, err := r.mem.Save(ctx, drawerKind, drawerKey, args.TopicKey, args.Content, importance, source)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

func (r *Registry) newMemorySupersedeTool() Tool {
	return &funcTool{
		name:        "memory_supersede",
		description: "Supersede an existing memory with updated content and a reason.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"memory_id":   map[string]any{"type": "string", "description": "ID of memory to supersede"},
				"new_content": map[string]any{"type": "string", "description": "Replacement memory content"},
				"changed_by":  map[string]any{"type": "string", "description": "Actor making the change"},
				"reason":      map[string]any{"type": "string", "description": "Reason for superseding"},
			},
			"required": []string{"memory_id", "new_content"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				MemoryID   string `json:"memory_id"`
				NewContent string `json:"new_content"`
				ChangedBy  string `json:"changed_by"`
				Reason     string `json:"reason"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.MemoryID) == "" || strings.TrimSpace(args.NewContent) == "" {
				return "", errors.New("memory_id and new_content are required")
			}
			changedBy := firstNonEmpty(args.ChangedBy, execCtx.AgentID, "agent")
			res, err := r.mem.Supersede(ctx, args.MemoryID, args.NewContent, changedBy, args.Reason)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

func (r *Registry) newMemoryProposeTool() Tool {
	return &funcTool{
		name:        "memory_propose",
		description: "Propose a memory addition or change for owner review.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"drawer_kind": map[string]any{"type": "string", "description": "Drawer kind"},
				"drawer_key":  map[string]any{"type": "string", "description": "Drawer key"},
				"topic_key":   map[string]any{"type": "string", "description": "Topic key"},
				"content":     map[string]any{"type": "string", "description": "Proposed memory content"},
				"reason":      map[string]any{"type": "string", "description": "Reason for proposal"},
				"source":      map[string]any{"type": "string", "description": "Source identifier"},
			},
			"required": []string{"content"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				DrawerKind string `json:"drawer_kind"`
				DrawerKey  string `json:"drawer_key"`
				TopicKey   string `json:"topic_key"`
				Content    string `json:"content"`
				Reason     string `json:"reason"`
				Source     string `json:"source"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Content) == "" {
				return "", errors.New("content is required")
			}
			drawerKind := firstNonEmpty(args.DrawerKind, "project")
			drawerKey := firstNonEmpty(args.DrawerKey, execCtx.ProjectID, "global")
			source := firstNonEmpty(args.Source, execCtx.AgentID, "agent")
			res, err := r.mem.Propose(ctx, drawerKind, drawerKey, args.TopicKey, args.Content, args.Reason, source)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

func (r *Registry) newMemoryHandoffTool() Tool {
	return &funcTool{
		name:        "memory_handoff",
		description: "Record a structured handoff summary of work done, remaining, blockers, files, and questions.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"scope_kind": map[string]any{"type": "string", "description": "Scope kind (task, session, project)"},
				"scope_id":   map[string]any{"type": "string", "description": "Scope ID"},
				"done":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"left":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"next":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"blockers":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"files":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"questions":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				ScopeKind string   `json:"scope_kind"`
				ScopeID   string   `json:"scope_id"`
				Done      []string `json:"done"`
				Left      []string `json:"left"`
				Next      []string `json:"next"`
				Blockers  []string `json:"blockers"`
				Files     []string `json:"files"`
				Questions []string `json:"questions"`
			}](raw)
			if err != nil {
				return "", err
			}
			scopeKind := args.ScopeKind
			if scopeKind == "" {
				if execCtx.TaskID != "" {
					scopeKind = "task"
				} else {
					scopeKind = "session"
				}
			}
			scopeID := firstNonEmpty(args.ScopeID, execCtx.TaskID, execCtx.SessionID, execCtx.ProjectID)
			res, err := r.mem.WriteHandoff(
				ctx, scopeKind, scopeID, execCtx.AgentID,
				args.Done, args.Left, args.Next, args.Blockers, args.Files, args.Questions,
			)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

func (r *Registry) newMemoryWhereTool() Tool {
	return &funcTool{
		name:        "memory_where",
		description: "Check where a memory appears across project scopes.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "string", "description": "Optional project ID"},
				"memory_id":  map[string]any{"type": "string", "description": "Memory ID"},
			},
			"required": []string{"memory_id"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.mem == nil {
				return "", errors.New("memory service is not configured")
			}
			args, err := decodeArgs[struct {
				ProjectID string `json:"project_id"`
				MemoryID  string `json:"memory_id"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.MemoryID) == "" {
				return "", errors.New("memory_id is required")
			}
			res, err := r.mem.WhereAppears(ctx, firstNonEmpty(args.ProjectID, execCtx.ProjectID), args.MemoryID)
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

// --- Skill Guide Tool ---

func (r *Registry) newGuideReadTool() Tool {
	return &funcTool{
		name:        "guide_read",
		description: "Read one of this agent's assigned skill guides by name.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill name"},
			},
			"required": []string{"name"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.store == nil {
				return "", errors.New("store is not configured")
			}
			args, err := decodeArgs[struct {
				Name string `json:"name"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Name) == "" {
				return "", errors.New("name is required")
			}
			skills, err := r.store.ListAgentSkills(ctx, execCtx.AgentID)
			if err != nil {
				return "", fmt.Errorf("list agent skills: %w", err)
			}
			for _, sk := range skills {
				if sk.Name == args.Name {
					return sk.Body, nil
				}
			}
			return "", fmt.Errorf("skill %q not found for agent %q", args.Name, execCtx.AgentID)
		},
	}
}

// --- Scoped Workspace File Tools ---

func resolveScopedPath(projectRoot, relPath string, mustExist bool) (string, error) {
	if strings.ContainsRune(projectRoot, '\x00') || strings.TrimSpace(projectRoot) == "" {
		return "", errors.New("project root is empty or invalid")
	}
	if strings.ContainsRune(relPath, '\x00') {
		return "", errors.New("path contains NUL byte")
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("path %q must be relative to project root", relPath)
	}

	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", fmt.Errorf("resolve project root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("eval project root symlinks: %w", err)
	}
	rootInfo, err := os.Stat(realRoot)
	if err != nil {
		return "", fmt.Errorf("stat project root: %w", err)
	}
	if !rootInfo.IsDir() {
		return "", errors.New("project root is not a directory")
	}

	if strings.TrimSpace(relPath) == "" {
		relPath = "."
	}

	cleaned := filepath.Clean(filepath.Join(realRoot, relPath))
	rel, err := filepath.Rel(realRoot, cleaned)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes project root", relPath)
	}
	if rel == "." {
		if !mustExist {
			return "", errors.New("cannot overwrite project root directory")
		}
		return realRoot, nil
	}

	// Walk each path component from realRoot to reject any symlink inside the workspace.
	cur := realRoot
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, lerr := os.Lstat(cur)
		if lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("symlinks are not allowed inside workspace: %s", part)
			}
			continue
		}
		if os.IsNotExist(lerr) {
			if mustExist {
				return "", fmt.Errorf("path %q does not exist", relPath)
			}
			// For !mustExist, remaining components don't exist yet.
			_ = i
			break
		}
		return "", lerr
	}

	return cleaned, nil
}

func (r *Registry) newFileReadTool() Tool {
	return &funcTool{
		name:        "file_read",
		description: "Read a file inside the project workspace.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "Relative path within project root"},
				"offset": map[string]any{"type": "integer", "description": "Optional 1-based starting line"},
				"limit":  map[string]any{"type": "integer", "description": "Optional max lines to return"},
			},
			"required": []string{"path"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Path) == "" {
				return "", errors.New("path is required")
			}
			target, err := resolveScopedPath(execCtx.ProjectRoot, args.Path, true)
			if err != nil {
				return "", err
			}
			info, err := os.Stat(target)
			if err != nil {
				return "", err
			}
			if info.IsDir() {
				return "", fmt.Errorf("%q is a directory", args.Path)
			}
			data, err := os.ReadFile(target)
			if err != nil {
				return "", err
			}
			if args.Offset <= 0 && args.Limit <= 0 {
				return string(data), nil
			}
			lines := strings.Split(string(data), "\n")
			start := 0
			if args.Offset > 1 {
				start = args.Offset - 1
			}
			if start >= len(lines) {
				return "", nil
			}
			end := len(lines)
			if args.Limit > 0 && start+args.Limit < end {
				end = start + args.Limit
			}
			return strings.Join(lines[start:end], "\n"), nil
		},
	}
}

func (r *Registry) newFileListTool() Tool {
	return &funcTool{
		name:        "file_list",
		description: "List files and directories inside a project workspace directory.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Relative directory path (default '.')"},
			},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Path string `json:"path"`
			}](raw)
			if err != nil {
				return "", err
			}
			target, err := resolveScopedPath(execCtx.ProjectRoot, args.Path, true)
			if err != nil {
				return "", err
			}
			entries, err := os.ReadDir(target)
			if err != nil {
				return "", err
			}
			type entry struct {
				Name  string `json:"name"`
				IsDir bool   `json:"is_dir"`
				Size  int64  `json:"size,omitempty"`
			}
			out := make([]entry, 0, len(entries))
			for _, e := range entries {
				if e.Type()&os.ModeSymlink != 0 {
					continue
				}
				var sz int64
				if !e.IsDir() {
					if info, err := e.Info(); err == nil {
						sz = info.Size()
					}
				}
				out = append(out, entry{
					Name:  e.Name(),
					IsDir: e.IsDir(),
					Size:  sz,
				})
			}
			return marshalResult(out)
		},
	}
}

func (r *Registry) newFileSearchTool() Tool {
	return &funcTool{
		name:        "file_search",
		description: "Search for a substring or regex pattern across files in the project workspace.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":     map[string]any{"type": "string", "description": "Substring or regex pattern"},
				"path":        map[string]any{"type": "string", "description": "Relative directory or file path (default '.')"},
				"regex":       map[string]any{"type": "boolean", "description": "Interpret pattern as regex"},
				"max_results": map[string]any{"type": "integer", "description": "Maximum matches to return (default 100)"},
			},
			"required": []string{"pattern"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Pattern    string `json:"pattern"`
				Path       string `json:"path"`
				Regex      bool   `json:"regex"`
				MaxResults int    `json:"max_results"`
			}](raw)
			if err != nil {
				return "", err
			}
			if args.Pattern == "" {
				return "", errors.New("pattern is required")
			}
			if args.MaxResults <= 0 {
				args.MaxResults = 100
			}
			var re *regexp.Regexp
			if args.Regex {
				re, err = regexp.Compile(args.Pattern)
				if err != nil {
					return "", fmt.Errorf("invalid regex: %w", err)
				}
			}

			rootTarget, err := resolveScopedPath(execCtx.ProjectRoot, args.Path, true)
			if err != nil {
				return "", err
			}
			realRoot, err := filepath.EvalSymlinks(execCtx.ProjectRoot)
			if err != nil {
				return "", err
			}

			type match struct {
				Path string `json:"path"`
				Line int    `json:"line"`
				Text string `json:"text"`
			}
			var matches []match

			err = filepath.WalkDir(rootTarget, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if d.Type()&os.ModeSymlink != 0 {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					if d.Name() == ".git" {
						return filepath.SkipDir
					}
					return nil
				}

				f, err := os.Open(p)
				if err != nil {
					return nil
				}
				defer f.Close()

				relPath, err := filepath.Rel(realRoot, p)
				if err != nil {
					relPath = p
				}

				scanner := bufio.NewScanner(f)
				lineNum := 0
				for scanner.Scan() {
					lineNum++
					line := scanner.Text()
					matched := false
					if re != nil {
						matched = re.MatchString(line)
					} else {
						matched = strings.Contains(line, args.Pattern)
					}
					if matched {
						matches = append(matches, match{
							Path: filepath.ToSlash(relPath),
							Line: lineNum,
							Text: line,
						})
						if len(matches) >= args.MaxResults {
							return fs.SkipAll
						}
					}
				}
				return nil
			})
			if err != nil && !errors.Is(err, fs.SkipAll) {
				return "", err
			}
			return marshalResult(matches)
		},
	}
}

func (r *Registry) newFileWriteTool() Tool {
	return &funcTool{
		name:        "file_write",
		description: "Atomically write content to a file inside the project workspace.",
		defaultMode: ModeAsk,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Relative file path within project root"},
				"content": map[string]any{"type": "string", "description": "File content to write"},
			},
			"required": []string{"path", "content"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Path) == "" {
				return "", errors.New("path is required")
			}
			target, err := resolveScopedPath(execCtx.ProjectRoot, args.Path, false)
			if err != nil {
				return "", err
			}
			dir := filepath.Dir(target)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", fmt.Errorf("create parent directories: %w", err)
			}

			tmp, err := os.CreateTemp(dir, ".kestrel-write-*")
			if err != nil {
				return "", fmt.Errorf("create temp file: %w", err)
			}
			tmpName := tmp.Name()
			cleanup := true
			defer func() {
				if cleanup {
					_ = os.Remove(tmpName)
				}
			}()

			if _, err := tmp.WriteString(args.Content); err != nil {
				_ = tmp.Close()
				return "", fmt.Errorf("write temp file: %w", err)
			}
			if err := tmp.Sync(); err != nil {
				_ = tmp.Close()
				return "", fmt.Errorf("sync temp file: %w", err)
			}
			if err := tmp.Close(); err != nil {
				return "", fmt.Errorf("close temp file: %w", err)
			}
			if err := os.Chmod(tmpName, 0o644); err != nil {
				return "", fmt.Errorf("chmod temp file: %w", err)
			}
			if err := os.Rename(tmpName, target); err != nil {
				return "", fmt.Errorf("rename temp file: %w", err)
			}
			cleanup = false

			return marshalResult(map[string]any{
				"path":  args.Path,
				"bytes": len(args.Content),
			})
		},
	}
}

// --- Docker Shell Tool ---

func (r *Registry) newShellExecTool() Tool {
	return &funcTool{
		name:        "shell_exec",
		description: "Execute a shell command inside an isolated Docker sandbox rooted at the project workspace.",
		defaultMode: ModeAsk,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":         map[string]any{"type": "string", "description": "Shell command to run"},
				"writable":        map[string]any{"type": "boolean", "description": "Mount workspace read-write (default false / read-only)"},
				"timeout_seconds": map[string]any{"type": "integer", "description": "Optional timeout in seconds"},
				"allow_network":   map[string]any{"type": "boolean", "description": "Allow container network access (default false)"},
			},
			"required": []string{"command"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.sb == nil {
				return "", errors.New("sandbox runner is not configured")
			}
			args, err := decodeArgs[struct {
				Command        string `json:"command"`
				Writable       bool   `json:"writable"`
				TimeoutSeconds int    `json:"timeout_seconds"`
				AllowNetwork   bool   `json:"allow_network"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Command) == "" {
				return "", errors.New("command is required")
			}
			var timeout time.Duration
			if args.TimeoutSeconds > 0 {
				timeout = time.Duration(args.TimeoutSeconds) * time.Second
			}
			res, err := r.sb.Exec(ctx, sandbox.ExecRequest{
				ProjectRoot:  execCtx.ProjectRoot,
				Command:      args.Command,
				ReadOnly:     !args.Writable,
				Timeout:      timeout,
				AllowNetwork: args.AllowNetwork,
			})
			if err != nil {
				return "", err
			}
			return marshalResult(res)
		},
	}
}

// --- Task & Delegation Tools ---

func (r *Registry) newTaskCreateTool() Tool {
	return &funcTool{
		name:        "task_create",
		description: "Create a new task in the workspace.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "description": "Task title"},
				"description": map[string]any{"type": "string", "description": "Task description"},
				"priority":    map[string]any{"type": "integer", "description": "Priority (1=high, 2=medium, 3=low)"},
				"agent_id":    map[string]any{"type": "string", "description": "Optional assigned agent ID"},
				"project_id":  map[string]any{"type": "string", "description": "Optional project ID"},
			},
			"required": []string{"title"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.store == nil {
				return "", errors.New("store is not configured")
			}
			args, err := decodeArgs[struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				Priority    int    `json:"priority"`
				AgentID     string `json:"agent_id"`
				ProjectID   string `json:"project_id"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Title) == "" {
				return "", errors.New("title is required")
			}
			t := &db.Task{
				ProjectID:   firstNonEmpty(args.ProjectID, execCtx.ProjectID),
				AgentID:     firstNonEmpty(args.AgentID, execCtx.AgentID),
				Title:       args.Title,
				Description: args.Description,
				Priority:    args.Priority,
			}
			if err := r.store.CreateTask(ctx, t); err != nil {
				return "", err
			}
			return marshalResult(t)
		},
	}
}

func (r *Registry) newTaskUpdateTool() Tool {
	return &funcTool{
		name:        "task_update",
		description: "Update an existing task's status, title, description, priority, or assignee.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id":     map[string]any{"type": "string", "description": "Task ID"},
				"status":      map[string]any{"type": "string", "description": "New status"},
				"title":       map[string]any{"type": "string", "description": "New title"},
				"description": map[string]any{"type": "string", "description": "New description"},
				"priority":    map[string]any{"type": "integer", "description": "New priority"},
				"agent_id":    map[string]any{"type": "string", "description": "New assigned agent ID"},
			},
			"required": []string{"task_id"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.store == nil {
				return "", errors.New("store is not configured")
			}
			args, err := decodeArgs[struct {
				TaskID      string `json:"task_id"`
				Status      string `json:"status"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Priority    int    `json:"priority"`
				AgentID     string `json:"agent_id"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.TaskID) == "" {
				return "", errors.New("task_id is required")
			}
			t, err := r.store.GetTask(ctx, args.TaskID)
			if err != nil {
				return "", err
			}
			if args.Status != "" {
				t.Status = args.Status
			}
			if args.Title != "" {
				t.Title = args.Title
			}
			if args.Description != "" {
				t.Description = args.Description
			}
			if args.Priority != 0 {
				t.Priority = args.Priority
			}
			if args.AgentID != "" {
				t.AgentID = args.AgentID
			}
			if err := r.store.UpdateTask(ctx, t); err != nil {
				return "", err
			}
			return marshalResult(t)
		},
	}
}

func (r *Registry) newDelegateToAgentTool() Tool {
	return &funcTool{
		name:        "delegate_to_agent",
		description: "Delegate a subtask to another agent, creating a child task and queued task run.",
		defaultMode: ModeAsk,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id":    map[string]any{"type": "string", "description": "Target agent ID"},
				"title":       map[string]any{"type": "string", "description": "Child task title"},
				"description": map[string]any{"type": "string", "description": "Child task instructions"},
				"priority":    map[string]any{"type": "integer", "description": "Priority (default 2)"},
			},
			"required": []string{"agent_id", "title"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			if r.store == nil {
				return "", errors.New("store is not configured")
			}
			args, err := decodeArgs[struct {
				AgentID     string `json:"agent_id"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Priority    int    `json:"priority"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.AgentID) == "" || strings.TrimSpace(args.Title) == "" {
				return "", errors.New("agent_id and title are required")
			}
			if _, err := r.store.GetAgent(ctx, args.AgentID); err != nil {
				return "", fmt.Errorf("target agent %q not found: %w", args.AgentID, err)
			}

			parentCtx := fmt.Sprintf("[delegated_by agent=%s task=%s run=%s]", execCtx.AgentID, execCtx.TaskID, execCtx.RunID)
			desc := args.Description
			if desc != "" {
				desc = parentCtx + "\n" + desc
			} else {
				desc = parentCtx
			}

			task := &db.Task{
				ProjectID:    execCtx.ProjectID,
				ParentTaskID: execCtx.TaskID,
				AgentID:      args.AgentID,
				Title:        args.Title,
				Description:  desc,
				Status:       "todo",
				Priority:     args.Priority,
			}
			if err := r.store.CreateTask(ctx, task); err != nil {
				return "", fmt.Errorf("create delegated task: %w", err)
			}

			run := &db.TaskRun{
				TaskID:  task.ID,
				AgentID: args.AgentID,
				Status:  "queued",
			}
			if err := r.store.CreateTaskRun(ctx, run); err != nil {
				return "", fmt.Errorf("create delegated task run: %w", err)
			}

			task.LastRunID = run.ID
			if err := r.store.UpdateTask(ctx, task); err != nil {
				return "", fmt.Errorf("link delegated task run: %w", err)
			}

			return marshalResult(map[string]any{
				"task":            task,
				"run":             run,
				"parent_agent_id": execCtx.AgentID,
				"parent_task_id":  execCtx.TaskID,
				"parent_run_id":   execCtx.RunID,
			})
		},
	}
}
