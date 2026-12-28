package memory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxSafeFileBytes = 1 << 20 // 1 MB

	kestrelStartMarker = "<!-- kestrel:start -->"
	kestrelEndMarker   = "<!-- kestrel:end -->"
	kestrelManagedTag  = "<!-- kestrel:managed -->"
)

// SyncReport summarizes the files written or skipped during SyncProjectFiles.
type SyncReport struct {
	ProjectID    string
	RootPath     string
	WrittenFiles []string
	SkippedFiles []string
}

// SafeWriteFile atomically writes content to relPath under rootDir.
// It rejects traversal (".."), absolute relPath, NUL bytes, payloads > 1 MB,
// and symlinks anywhere along the relative path.
func SafeWriteFile(rootDir, relPath string, content []byte) error {
	if len(content) > maxSafeFileBytes {
		return fmt.Errorf("content size %d exceeds 1 MB limit", len(content))
	}
	if rootDir == "" || relPath == "" {
		return errors.New("rootDir and relPath must be non-empty")
	}
	if strings.ContainsRune(rootDir, '\x00') || strings.ContainsRune(relPath, '\x00') {
		return errors.New("path contains NUL byte")
	}
	if filepath.IsAbs(relPath) {
		return fmt.Errorf("relPath %q must be relative", relPath)
	}

	// Reject any ".." segment before cleaning.
	slashPath := filepath.ToSlash(relPath)
	for _, seg := range strings.Split(slashPath, "/") {
		if seg == ".." {
			return fmt.Errorf("path traversal rejected in %q", relPath)
		}
	}

	cleanRel := filepath.Clean(relPath)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("invalid relative path %q", relPath)
	}

	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return fmt.Errorf("abs rootDir: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return fmt.Errorf("resolve rootDir: %w", err)
	}

	// Check every path component inside rootDir for symlinks.
	parts := strings.Split(filepath.ToSlash(cleanRel), "/")
	cur := realRoot
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Remaining directories/file do not exist yet; safe to create below.
				if i < len(parts)-1 {
					continue
				}
				break
			}
			return fmt.Errorf("lstat %q: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink rejected at %q", cur)
		}
	}

	targetPath := filepath.Join(realRoot, cleanRel)
	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("mkdir %q: %w", targetDir, err)
	}

	// Verify resolved targetDir is still within realRoot.
	realTargetDir, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		return fmt.Errorf("resolve targetDir: %w", err)
	}
	if realTargetDir != realRoot && !strings.HasPrefix(realTargetDir, realRoot+string(filepath.Separator)) {
		return fmt.Errorf("target directory %q escapes root %q", realTargetDir, realRoot)
	}

	tmp, err := os.CreateTemp(realTargetDir, ".kestrel-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(content); err != nil {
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
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

// SyncProjectFiles writes .kestrel/brief.md, updates the managed section in AGENTS.md,
// creates thin @AGENTS.md pointers in CLAUDE.md and GEMINI.md if absent or managed,
// and ensures .kestrel/ is in .git/info/exclude if .git exists.
func (e *Engine) SyncProjectFiles(ctx context.Context, projectID string) (*SyncReport, error) {
	proj, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if proj.RootPath == "" {
		return nil, fmt.Errorf("project %s has empty root_path", projectID)
	}

	brief, err := e.BuildProjectBrief(ctx, projectID, true)
	if err != nil {
		return nil, err
	}

	report := &SyncReport{
		ProjectID: projectID,
		RootPath:  proj.RootPath,
	}

	briefRel := filepath.Join(".kestrel", "brief.md")
	if err := SafeWriteFile(proj.RootPath, briefRel, []byte(brief)); err != nil {
		return nil, fmt.Errorf("write %s: %w", briefRel, err)
	}
	report.WrittenFiles = append(report.WrittenFiles, briefRel)

	// Update AGENTS.md managed block while preserving user text outside markers.
	managedBlock := kestrelStartMarker + "\n" + strings.TrimRight(brief, "\n") + "\n" + kestrelEndMarker
	agentsContent, err := mergeManagedSection(filepath.Join(proj.RootPath, "AGENTS.md"), managedBlock)
	if err != nil {
		return nil, fmt.Errorf("merge AGENTS.md: %w", err)
	}
	if err := SafeWriteFile(proj.RootPath, "AGENTS.md", agentsContent); err != nil {
		return nil, fmt.Errorf("write AGENTS.md: %w", err)
	}
	report.WrittenFiles = append(report.WrittenFiles, "AGENTS.md")

	// Write thin @AGENTS.md pointers in CLAUDE.md and GEMINI.md if absent or managed.
	pointerContent := []byte(kestrelManagedTag + "\n@AGENTS.md\n")
	for _, pointerFile := range []string{"CLAUDE.md", "GEMINI.md"} {
		full := filepath.Join(proj.RootPath, pointerFile)
		existing, readErr := os.ReadFile(full)
		if readErr == nil {
			trimmed := strings.TrimSpace(string(existing))
			if !strings.Contains(trimmed, kestrelManagedTag) && trimmed != "@AGENTS.md" && trimmed != "" {
				report.SkippedFiles = append(report.SkippedFiles, pointerFile)
				continue
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", pointerFile, readErr)
		}

		if err := SafeWriteFile(proj.RootPath, pointerFile, pointerContent); err != nil {
			return nil, fmt.Errorf("write %s: %w", pointerFile, err)
		}
		report.WrittenFiles = append(report.WrittenFiles, pointerFile)
	}

	// Add .kestrel/ to .git/info/exclude if .git exists.
	gitDir := filepath.Join(proj.RootPath, ".git")
	if info, err := os.Stat(gitDir); err == nil && info.IsDir() {
		excludeRel := filepath.Join(".git", "info", "exclude")
		excludePath := filepath.Join(proj.RootPath, excludeRel)
		existing, readErr := os.ReadFile(excludePath)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", excludeRel, readErr)
		}
		if !containsLine(existing, ".kestrel/") {
			var buf bytes.Buffer
			buf.Write(existing)
			if len(existing) > 0 && existing[len(existing)-1] != '\n' {
				buf.WriteByte('\n')
			}
			buf.WriteString(".kestrel/\n")
			if err := SafeWriteFile(proj.RootPath, excludeRel, buf.Bytes()); err != nil {
				return nil, fmt.Errorf("write %s: %w", excludeRel, err)
			}
			report.WrittenFiles = append(report.WrittenFiles, excludeRel)
		}
	}

	return report, nil
}

func mergeManagedSection(path, managedBlock string) ([]byte, error) {
	existing, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []byte(managedBlock + "\n"), nil
		}
		return nil, err
	}

	text := string(existing)
	startIdx := strings.Index(text, kestrelStartMarker)
	endIdx := strings.Index(text, kestrelEndMarker)
	if startIdx >= 0 && endIdx > startIdx {
		before := text[:startIdx]
		after := text[endIdx+len(kestrelEndMarker):]
		return []byte(before + managedBlock + after), nil
	}

	if strings.TrimSpace(text) == "" {
		return []byte(managedBlock + "\n"), nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return []byte(text + "\n" + managedBlock + "\n"), nil
}

func containsLine(data []byte, target string) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}
