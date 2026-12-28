package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	gitCmdTimeout    = 10 * time.Second
	gitStatusMaxOut  = 16 * 1024
	gitDiffMaxOut    = 32 * 1024
	gitLogMaxOut     = 16 * 1024
	gitLogDefaultLim = 15
	gitLogMaxLim     = 50
)

func (r *Registry) newFilePatchTool() Tool {
	return &funcTool{
		name:        "file_patch",
		description: "Replace an exact unique text block in a file inside the project workspace.",
		defaultMode: ModeAsk,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":     map[string]any{"type": "string", "description": "Relative file path within project root"},
				"old_text": map[string]any{"type": "string", "description": "Exact text to replace (must occur once)"},
				"new_text": map[string]any{"type": "string", "description": "Replacement text"},
			},
			"required": []string{"path", "old_text", "new_text"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Path    string `json:"path"`
				OldText string `json:"old_text"`
				NewText string `json:"new_text"`
			}](raw)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Path) == "" {
				return "", errors.New("path is required")
			}
			if args.OldText == "" {
				return "", errors.New("old_text is required")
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
			content := string(data)
			count := strings.Count(content, args.OldText)
			if count == 0 {
				return "", fmt.Errorf("old_text not found in %s", args.Path)
			}
			if count > 1 {
				return "", fmt.Errorf("old_text matched %d times in %s; must match exactly once", count, args.Path)
			}

			updated := strings.Replace(content, args.OldText, args.NewText, 1)
			if err := writeFileAtomic(target, updated, info.Mode().Perm()); err != nil {
				return "", err
			}

			return fmt.Sprintf("patched %s: -%d/+%d lines", args.Path, countLines(args.OldText), countLines(args.NewText)), nil
		},
	}
}

func (r *Registry) newGitStatusTool() Tool {
	return &funcTool{
		name:        "git_status",
		description: "Show working tree git status (--short --branch) in the project workspace.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			return runGit(ctx, execCtx.ProjectRoot, gitStatusMaxOut, "status", "--short", "--branch")
		},
	}
}

func (r *Registry) newGitDiffTool() Tool {
	return &funcTool{
		name:        "git_diff",
		description: "Show git diff for the project workspace or a specific scoped path.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "Optional relative path within project root"},
				"staged": map[string]any{"type": "boolean", "description": "Show staged changes (--cached)"},
			},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Path   string `json:"path"`
				Staged bool   `json:"staged"`
			}](raw)
			if err != nil {
				return "", err
			}

			gitArgs := []string{"diff"}
			if args.Staged {
				gitArgs = append(gitArgs, "--cached")
			}

			if strings.TrimSpace(args.Path) != "" {
				realRoot, err := resolveScopedPath(execCtx.ProjectRoot, ".", true)
				if err != nil {
					return "", err
				}
				var relPath string
				if filepath.Clean(args.Path) != "." {
					target, err := resolveScopedPath(execCtx.ProjectRoot, args.Path, false)
					if err != nil {
						return "", err
					}
					rel, err := filepath.Rel(realRoot, target)
					if err != nil {
						return "", err
					}
					relPath = rel
				}
				if relPath != "" && relPath != "." {
					gitArgs = append(gitArgs, "--", filepath.ToSlash(relPath))
				}
			}

			return runGit(ctx, execCtx.ProjectRoot, gitDiffMaxOut, gitArgs...)
		},
	}
}

func (r *Registry) newGitLogTool() Tool {
	return &funcTool{
		name:        "git_log",
		description: "Show recent git commit history (--oneline --decorate) in the project workspace.",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "integer", "description": "Max commits to show (default 15, max 50)"},
			},
		},
		execute: func(ctx context.Context, execCtx ExecContext, raw json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Limit int `json:"limit"`
			}](raw)
			if err != nil {
				return "", err
			}
			limit := args.Limit
			if limit <= 0 {
				limit = gitLogDefaultLim
			}
			if limit > gitLogMaxLim {
				limit = gitLogMaxLim
			}
			return runGit(ctx, execCtx.ProjectRoot, gitLogMaxOut, "log", "-n", strconv.Itoa(limit), "--oneline", "--decorate")
		},
	}
}

func writeFileAtomic(target, content string, perm os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".kestrel-patch-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func runGit(ctx context.Context, projectRoot string, maxBytes int, args ...string) (string, error) {
	realRoot, err := resolveScopedPath(projectRoot, ".", true)
	if err != nil {
		return "", err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, gitCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Dir = realRoot

	var stdout, stderr limitedBuffer
	stdout.max = maxBytes
	stderr.max = 4096
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	if cmdCtx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("git %s timed out after %s", args[0], gitCmdTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}

	out := stdout.String()
	if stdout.truncated {
		out += "\n... (output truncated)"
	}
	return out, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.max <= 0 {
		return len(p), nil
	}
	rem := b.max - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		b.buf.Write(p[:rem])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
