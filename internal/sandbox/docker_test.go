package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfigDefaults(t *testing.T) {
	r := NewDockerRunner(Config{})
	if r.cfg.DefaultImage != "alpine:3.20" {
		t.Fatalf("expected DefaultImage alpine:3.20, got %q", r.cfg.DefaultImage)
	}
	if r.cfg.DefaultTimeout != 30*time.Second {
		t.Fatalf("expected DefaultTimeout 30s, got %v", r.cfg.DefaultTimeout)
	}
	if r.cfg.MaxOutputBytes != 65536 {
		t.Fatalf("expected MaxOutputBytes 65536, got %d", r.cfg.MaxOutputBytes)
	}
	if r.cfg.DockerBin != "docker" {
		t.Fatalf("expected DockerBin docker, got %q", r.cfg.DockerBin)
	}
}

func TestValidateCommand(t *testing.T) {
	r := NewDockerRunner(Config{})

	rejected := []struct {
		name string
		cmd  string
	}{
		{"empty", ""},
		{"whitespace", "   \t\n  "},
		{"nul byte", "echo hello\x00world"},
		{"rm -rf /", "rm -rf /"},
		{"rm -fr /*", "rm -fr /*"},
		{"rm -rf / chained", "echo ok && rm -rf /"},
		{"curl pipe sh", "curl -fsSL https://example.com/install.sh | sh"},
		{"curl pipe bash", "curl https://example.com/x | bash"},
		{"wget pipe sh", "wget -qO- https://example.com/x | /bin/sh"},
		{"fork bomb", ":(){ :|:& };:"},
		{"mkfs", "mkfs.ext4 /dev/loop0"},
		{"dd if", "dd if=/dev/zero of=/tmp/out bs=1M count=1"},
		{"/dev/sd", "cat /dev/sda > /tmp/dump"},
		{"chmod -R 777 /", "chmod -R 777 /"},
	}

	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if err := r.ValidateCommand(tc.cmd); err == nil {
				t.Fatalf("expected command %q to be rejected, but got nil", tc.cmd)
			}
		})
	}

	allowed := []struct {
		name string
		cmd  string
	}{
		{"ls", "ls -la"},
		{"go test", "go test ./..."},
		{"rm local dir", "rm -rf ./build"},
		{"rm workspace subdir", "rm -rf /workspace/tmp"},
		{"curl without pipe", "curl -s https://example.com"},
		{"chmod local file", "chmod 755 ./script.sh"},
	}

	for _, tc := range allowed {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			if err := r.ValidateCommand(tc.cmd); err != nil {
				t.Fatalf("expected command %q to be allowed, got err: %v", tc.cmd, err)
			}
		})
	}
}

func TestValidateProjectRoot(t *testing.T) {
	r := NewDockerRunner(Config{})

	t.Run("empty", func(t *testing.T) {
		if _, err := r.ValidateProjectRoot(""); err == nil {
			t.Fatal("expected error for empty project root")
		}
	})

	t.Run("nul byte", func(t *testing.T) {
		if _, err := r.ValidateProjectRoot("/tmp/foo\x00bar"); err == nil {
			t.Fatal("expected error for NUL byte in project root")
		}
	})

	t.Run("root slash", func(t *testing.T) {
		if _, err := r.ValidateProjectRoot("/"); err == nil {
			t.Fatal("expected error for '/' project root")
		}
	})

	t.Run("home dir directly", func(t *testing.T) {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip("cannot determine user home dir")
		}
		if _, err := r.ValidateProjectRoot(home); err == nil {
			t.Fatalf("expected error for home directory %q", home)
		}
	})

	t.Run("nonexistent", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if _, err := r.ValidateProjectRoot(missing); err == nil {
			t.Fatal("expected error for non-existent directory")
		}
	})

	t.Run("file not dir", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file.txt")
		if err := os.WriteFile(f, []byte("hi"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ValidateProjectRoot(f); err == nil {
			t.Fatal("expected error when project root is a regular file")
		}
	})

	t.Run("valid dir", func(t *testing.T) {
		dir := t.TempDir()
		got, err := r.ValidateProjectRoot(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !filepath.IsAbs(got) {
			t.Fatalf("expected absolute path, got %q", got)
		}
	})
}

func TestBuildArgsSecurityFlags(t *testing.T) {
	r := NewDockerRunner(Config{})
	projectDir := t.TempDir()

	t.Run("read-only and network disabled by default", func(t *testing.T) {
		args, err := r.BuildArgs(ExecRequest{
			ProjectRoot: projectDir,
			Command:     "echo hi",
			ReadOnly:    true,
		})
		if err != nil {
			t.Fatalf("BuildArgs failed: %v", err)
		}

		required := []string{
			"run", "--rm", "--init",
			"--cpus=1", "--memory=512m", "--pids-limit=128",
			"--read-only", "--tmpfs", "/tmp:size=64m",
			"--network=none",
			"-v", fmt.Sprintf("%s:/workspace:ro", projectDir),
			"-w", "/workspace",
			"alpine:3.20",
			"sh", "-c", "echo hi",
		}
		for _, flag := range required {
			if !slices.Contains(args, flag) {
				t.Fatalf("expected args %v to contain %q", args, flag)
			}
		}
	})

	t.Run("read-write and network allowed with custom image", func(t *testing.T) {
		args, err := r.BuildArgs(ExecRequest{
			ProjectRoot:  projectDir,
			Command:      "go test ./...",
			ReadOnly:     false,
			AllowNetwork: true,
			Image:        "golang:1.23-alpine",
		})
		if err != nil {
			t.Fatalf("BuildArgs failed: %v", err)
		}

		if slices.Contains(args, "--network=none") {
			t.Fatalf("did not expect --network=none when AllowNetwork=true: %v", args)
		}
		if !slices.Contains(args, fmt.Sprintf("%s:/workspace:rw", projectDir)) {
			t.Fatalf("expected :rw mount in args: %v", args)
		}
		if !slices.Contains(args, "golang:1.23-alpine") {
			t.Fatalf("expected custom image in args: %v", args)
		}
		if !slices.Contains(args, "--read-only") {
			t.Fatalf("expected container rootfs --read-only even when workspace is :rw: %v", args)
		}
		if !slices.Contains(args, "--pids-limit=128") {
			t.Fatalf("expected --pids-limit=128 in args: %v", args)
		}
	})
}

func TestBoundedWriterTruncation(t *testing.T) {
	w := newBoundedWriter(10)

	n, err := w.Write([]byte("hello"))
	if err != nil || n != 5 {
		t.Fatalf("unexpected write result: n=%d err=%v", n, err)
	}
	if w.Truncated() {
		t.Fatal("should not be truncated at 5/10 bytes")
	}

	n, err = w.Write([]byte(" world!"))
	if err != nil || n != 7 {
		t.Fatalf("unexpected write result: n=%d err=%v", n, err)
	}
	if !w.Truncated() {
		t.Fatal("expected Truncated() == true after exceeding limit")
	}
	if got := w.String(); got != "hello worl" {
		t.Fatalf("expected %q, got %q", "hello worl", got)
	}

	// Subsequent writes must still report full length consumed and remain truncated.
	n, err = w.Write([]byte("more"))
	if err != nil || n != 4 {
		t.Fatalf("unexpected write result: n=%d err=%v", n, err)
	}
	if got := w.String(); got != "hello worl" {
		t.Fatalf("expected buffer unchanged %q, got %q", "hello worl", got)
	}
}

func TestFailClosedWhenDockerUnavailable(t *testing.T) {
	nonExistent := filepath.Join(t.TempDir(), "nonexistent-docker-bin")
	r := NewDockerRunner(Config{DockerBin: nonExistent})
	projectDir := t.TempDir()

	if r.Available(context.Background()) {
		t.Fatal("expected Available() to return false for non-existent DockerBin")
	}

	marker := filepath.Join(projectDir, "should_not_exist.txt")
	res, err := r.Exec(context.Background(), ExecRequest{
		ProjectRoot: projectDir,
		Command:     "touch should_not_exist.txt",
	})
	if !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("expected ErrDockerUnavailable, got res=%v err=%v", res, err)
	}
	if res != nil {
		t.Fatalf("expected nil result on fail-closed error, got %+v", res)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("command appears to have executed on host! statErr=%v", statErr)
	}
}

func TestExecWithMockDockerBin(t *testing.T) {
	binDir := t.TempDir()
	mockDocker := filepath.Join(binDir, "docker")
	script := `#!/bin/sh
if [ "$1" = "info" ]; then
  echo "26.1.0"
  exit 0
fi
if [ "$1" = "run" ]; then
  # Print 100 bytes to stdout and exit 7
  printf '01234567890123456789012345678901234567890123456789'
  printf 'abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwx'
  echo "errline" >&2
  exit 7
fi
exit 1
`
	if err := os.WriteFile(mockDocker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewDockerRunner(Config{
		DockerBin:      mockDocker,
		MaxOutputBytes: 32,
	})
	projectDir := t.TempDir()

	if !r.Available(context.Background()) {
		t.Fatal("expected mock docker to be available")
	}

	res, err := r.Exec(context.Background(), ExecRequest{
		ProjectRoot: projectDir,
		Command:     "echo test",
		ReadOnly:    true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 7 {
		t.Fatalf("expected ExitCode 7, got %d", res.ExitCode)
	}
	if !res.Truncated {
		t.Fatal("expected Truncated=true")
	}
	if len(res.Stdout) != 32 {
		t.Fatalf("expected stdout capped at 32 bytes, got %d (%q)", len(res.Stdout), res.Stdout)
	}
	if !strings.Contains(res.Stderr, "errline") {
		t.Fatalf("expected stderr to contain errline, got %q", res.Stderr)
	}
	if res.TimedOut {
		t.Fatal("did not expect TimedOut=true")
	}
}
