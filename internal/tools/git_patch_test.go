package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func setupGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runTestGit(t, dir, "init")
	runTestGit(t, dir, "config", "user.email", "test@example.com")
	runTestGit(t, dir, "config", "user.name", "Test User")

	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "dup.txt"), []byte("dup\nmid\ndup\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "initial commit")
	return dir
}

func TestGitAndPatchToolsRegistered(t *testing.T) {
	_, reg, _, _, _, _ := setupTestEnv(t)

	expected := map[string]string{
		"file_patch": ModeAsk,
		"git_status": ModeAllow,
		"git_diff":   ModeAllow,
		"git_log":    ModeAllow,
	}
	for name, wantMode := range expected {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("expected tool %q to be registered", name)
		}
		if tool.DefaultMode() != wantMode {
			t.Fatalf("tool %q DefaultMode = %q, want %q", name, tool.DefaultMode(), wantMode)
		}
	}
}

func TestFilePatchAndGitWorkflow(t *testing.T) {
	_, reg, _, _, _, _ := setupTestEnv(t)
	repo := setupGitRepo(t)
	ctx := context.Background()
	execCtx := ExecContext{ProjectRoot: repo}

	patchTool, _ := reg.Get("file_patch")
	statusTool, _ := reg.Get("git_status")
	diffTool, _ := reg.Get("git_diff")
	logTool, _ := reg.Get("git_log")

	// Patch hello.txt.
	patchArgs, _ := json.Marshal(map[string]string{
		"path":     "hello.txt",
		"old_text": "line2",
		"new_text": "line2_patched\nextra_line",
	})
	res, err := patchTool.Execute(ctx, execCtx, patchArgs)
	if err != nil {
		t.Fatalf("file_patch failed: %v", err)
	}
	if res != "patched hello.txt: -1/+2 lines" {
		t.Fatalf("unexpected patch summary: %q", res)
	}

	got, err := os.ReadFile(filepath.Join(repo, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "line1\nline2_patched\nextra_line\nline3\n" {
		t.Fatalf("unexpected file content: %q", string(got))
	}

	// git_status shows modified hello.txt.
	statusOut, err := statusTool.Execute(ctx, execCtx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("git_status failed: %v", err)
	}
	if !strings.Contains(statusOut, "hello.txt") {
		t.Fatalf("expected hello.txt in git_status, got: %q", statusOut)
	}

	// git_diff unstaged.
	diffOut, err := diffTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"hello.txt"}`))
	if err != nil {
		t.Fatalf("git_diff failed: %v", err)
	}
	if !strings.Contains(diffOut, "+line2_patched") || !strings.Contains(diffOut, "-line2") {
		t.Fatalf("unexpected git_diff output: %q", diffOut)
	}

	// Stage hello.txt and check staged diff.
	runTestGit(t, repo, "add", "hello.txt")
	stagedOut, err := diffTool.Execute(ctx, execCtx, json.RawMessage(`{"staged":true}`))
	if err != nil {
		t.Fatalf("git_diff staged failed: %v", err)
	}
	if !strings.Contains(stagedOut, "+line2_patched") {
		t.Fatalf("unexpected staged git_diff output: %q", stagedOut)
	}

	// Path-filtered diff for untouched file is empty.
	emptyDiff, err := diffTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"sub/dup.txt","staged":true}`))
	if err != nil {
		t.Fatalf("git_diff sub/dup.txt failed: %v", err)
	}
	if strings.TrimSpace(emptyDiff) != "" {
		t.Fatalf("expected empty diff for sub/dup.txt, got: %q", emptyDiff)
	}

	// Commit and check git_log.
	runTestGit(t, repo, "commit", "-m", "second commit")
	logOut, err := logTool.Execute(ctx, execCtx, json.RawMessage(`{"limit":1}`))
	if err != nil {
		t.Fatalf("git_log failed: %v", err)
	}
	if !strings.Contains(logOut, "second commit") || strings.Contains(logOut, "initial commit") {
		t.Fatalf("unexpected git_log(limit=1) output: %q", logOut)
	}

	// Default limit returns both commits.
	logAll, err := logTool.Execute(ctx, execCtx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("git_log default failed: %v", err)
	}
	if !strings.Contains(logAll, "second commit") || !strings.Contains(logAll, "initial commit") {
		t.Fatalf("unexpected git_log default output: %q", logAll)
	}
}

func TestFilePatchAmbiguousAndMissing(t *testing.T) {
	_, reg, _, _, _, _ := setupTestEnv(t)
	repo := setupGitRepo(t)
	ctx := context.Background()
	execCtx := ExecContext{ProjectRoot: repo}
	patchTool, _ := reg.Get("file_patch")

	// 0 matches.
	args0, _ := json.Marshal(map[string]string{
		"path":     "hello.txt",
		"old_text": "does_not_exist",
		"new_text": "x",
	})
	if _, err := patchTool.Execute(ctx, execCtx, args0); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got: %v", err)
	}

	// >1 matches.
	argsDup, _ := json.Marshal(map[string]string{
		"path":     "sub/dup.txt",
		"old_text": "dup",
		"new_text": "single",
	})
	if _, err := patchTool.Execute(ctx, execCtx, argsDup); err == nil || !strings.Contains(err.Error(), "matched 2 times") {
		t.Fatalf("expected ambiguous match error, got: %v", err)
	}
}

func TestGitAndPatchSecurityBoundaries(t *testing.T) {
	_, reg, _, _, _, _ := setupTestEnv(t)
	repo := setupGitRepo(t)
	ctx := context.Background()

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "sym.txt")); err != nil {
		t.Fatal(err)
	}

	patchTool, _ := reg.Get("file_patch")
	statusTool, _ := reg.Get("git_status")
	diffTool, _ := reg.Get("git_diff")
	logTool, _ := reg.Get("git_log")

	// Empty ProjectRoot rejected by all 4 tools.
	if _, err := patchTool.Execute(ctx, ExecContext{}, json.RawMessage(`{"path":"hello.txt","old_text":"a","new_text":"b"}`)); err == nil {
		t.Fatal("expected file_patch to reject empty ProjectRoot")
	}
	if _, err := statusTool.Execute(ctx, ExecContext{}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected git_status to reject empty ProjectRoot")
	}
	if _, err := diffTool.Execute(ctx, ExecContext{}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected git_diff to reject empty ProjectRoot")
	}
	if _, err := logTool.Execute(ctx, ExecContext{}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected git_log to reject empty ProjectRoot")
	}

	execCtx := ExecContext{ProjectRoot: repo}

	// Traversal rejected.
	if _, err := patchTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"../escape.txt","old_text":"a","new_text":"b"}`)); err == nil {
		t.Fatal("expected file_patch to reject traversal")
	}
	if _, err := diffTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"../escape.txt"}`)); err == nil {
		t.Fatal("expected git_diff to reject traversal")
	}

	// Symlink rejected.
	if _, err := patchTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"sym.txt","old_text":"secret","new_text":"pwn"}`)); err == nil {
		t.Fatal("expected file_patch to reject symlink")
	}
	if _, err := diffTool.Execute(ctx, execCtx, json.RawMessage(`{"path":"sym.txt"}`)); err == nil {
		t.Fatal("expected git_diff to reject symlink")
	}
}
