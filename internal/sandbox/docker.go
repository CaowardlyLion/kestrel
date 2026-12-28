package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultImage          = "alpine:3.20"
	defaultTimeout        = 30 * time.Second
	defaultMaxOutputBytes = 65536
	defaultDockerBin      = "docker"
	availabilityTimeout   = 3 * time.Second
)

// ErrDockerUnavailable is returned when the Docker daemon or CLI is unavailable.
// Sandbox execution is fail-closed and never falls back to the host shell.
var ErrDockerUnavailable = errors.New("sandbox: docker is unavailable (fail-closed, refusing host execution)")

// Config configures the DockerRunner.
type Config struct {
	DefaultImage   string
	DefaultTimeout time.Duration
	MaxOutputBytes int
	DockerBin      string
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.DefaultImage) == "" {
		c.DefaultImage = defaultImage
	}
	if c.DefaultTimeout <= 0 {
		c.DefaultTimeout = defaultTimeout
	}
	if c.MaxOutputBytes <= 0 {
		c.MaxOutputBytes = defaultMaxOutputBytes
	}
	if strings.TrimSpace(c.DockerBin) == "" {
		c.DockerBin = defaultDockerBin
	}
	return c
}

// ExecRequest describes a command to execute inside the sandbox.
type ExecRequest struct {
	ProjectRoot  string
	Command      string
	ReadOnly     bool
	Timeout      time.Duration
	Image        string
	AllowNetwork bool
}

// ExecResult holds the outcome of a sandboxed command execution.
type ExecResult struct {
	Stdout     string
	Stderr     string
	ExitCode   int
	TimedOut   bool
	Truncated  bool
	DurationMs int64
}

// Runner executes commands in an isolated sandbox.
type Runner interface {
	Available(ctx context.Context) bool
	Exec(ctx context.Context, req ExecRequest) (*ExecResult, error)
}

// DockerRunner implements Runner using ephemeral, resource-limited Docker containers.
type DockerRunner struct {
	cfg Config
}

// NewDockerRunner creates a DockerRunner with defaults applied to zero-valued Config fields.
func NewDockerRunner(cfg Config) *DockerRunner {
	return &DockerRunner{cfg: cfg.withDefaults()}
}

var dangerousCommandPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{
		name: "recursive root deletion",
		re:   regexp.MustCompile(`(?i)\brm\s+(-[a-zA-Z]*[rf][a-zA-Z]*\s+)+/(\*|\s|;|&|\||$)`),
	},
	{
		name: "curl piped to shell",
		re:   regexp.MustCompile(`(?i)\bcurl\b[^|\n]*\|\s*(/bin/)?(ba|da|z|a)?sh\b`),
	},
	{
		name: "wget piped to shell",
		re:   regexp.MustCompile(`(?i)\bwget\b[^|\n]*\|\s*(/bin/)?(ba|da|z|a)?sh\b`),
	},
	{
		name: "fork bomb",
		re:   regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;?\s*:`),
	},
	{
		name: "filesystem format (mkfs)",
		re:   regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`),
	},
	{
		name: "raw disk write (dd if=)",
		re:   regexp.MustCompile(`(?i)\bdd\s+([^;\n]*\s+)?if=`),
	},
	{
		name: "block device access (/dev/sd*)",
		re:   regexp.MustCompile(`/dev/sd[a-z0-9]*`),
	},
	{
		name: "recursive world-writable root (chmod -R 777 /)",
		re:   regexp.MustCompile(`(?i)\bchmod\s+(-[a-zA-Z]*R[a-zA-Z]*\s+)+777\s+/(\*|\s|;|&|\||$)`),
	},
}

// ValidateCommand rejects empty commands, NUL bytes, and known dangerous patterns.
func (r *DockerRunner) ValidateCommand(cmd string) error {
	if strings.ContainsRune(cmd, '\x00') {
		return errors.New("sandbox: command contains NUL byte")
	}
	if strings.TrimSpace(cmd) == "" {
		return errors.New("sandbox: command is empty")
	}
	for _, p := range dangerousCommandPatterns {
		if p.re.MatchString(cmd) {
			return fmt.Errorf("sandbox: command rejected (%s)", p.name)
		}
	}
	return nil
}

// ValidateProjectRoot resolves the absolute path of root, verifies it is an existing directory,
// and rejects mounting "/" or the user's home directory directly.
func (r *DockerRunner) ValidateProjectRoot(root string) (string, error) {
	if strings.ContainsRune(root, '\x00') {
		return "", errors.New("sandbox: project root contains NUL byte")
	}
	if strings.TrimSpace(root) == "" {
		return "", errors.New("sandbox: project root is empty")
	}

	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("sandbox: resolve project root: %w", err)
	}
	abs = filepath.Clean(abs)

	if abs == string(filepath.Separator) {
		return "", errors.New("sandbox: refusing to mount filesystem root '/'")
	}
	if home, err := os.UserHomeDir(); err == nil && abs == filepath.Clean(home) {
		return "", errors.New("sandbox: refusing to mount home directory directly; specify a project subdirectory")
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("sandbox: stat project root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("sandbox: project root %q is not a directory", abs)
	}

	return abs, nil
}

// Available checks whether the Docker daemon is reachable within 3 seconds.
func (r *DockerRunner) Available(ctx context.Context) bool {
	checkCtx, cancel := context.WithTimeout(ctx, availabilityTimeout)
	defer cancel()

	cmd := exec.CommandContext(checkCtx, r.cfg.DockerBin, "info", "--format", "{{.ServerVersion}}")
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}

// BuildArgs validates the request and constructs the `docker run` argument slice.
func (r *DockerRunner) BuildArgs(req ExecRequest) ([]string, error) {
	if err := r.ValidateCommand(req.Command); err != nil {
		return nil, err
	}
	absRoot, err := r.ValidateProjectRoot(req.ProjectRoot)
	if err != nil {
		return nil, err
	}

	image := strings.TrimSpace(req.Image)
	if image == "" {
		image = r.cfg.DefaultImage
	}

	mountMode := "rw"
	if req.ReadOnly {
		mountMode = "ro"
	}

	args := []string{
		"run",
		"--rm",
		"--init",
		"--cpus=1",
		"--memory=512m",
		"--pids-limit=128",
		"--read-only",
		"--tmpfs", "/tmp:size=64m",
	}

	if !req.AllowNetwork {
		args = append(args, "--network=none")
	}

	args = append(args,
		"-v", fmt.Sprintf("%s:/workspace:%s", absRoot, mountMode),
		"-w", "/workspace",
		image,
		"sh", "-c", req.Command,
	)

	return args, nil
}

// Exec runs the requested command in an isolated Docker container.
// It is fail-closed: if Docker is unavailable, it returns ErrDockerUnavailable
// and never falls back to the host shell.
func (r *DockerRunner) Exec(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	args, err := r.BuildArgs(req)
	if err != nil {
		return nil, err
	}

	if !r.Available(ctx) {
		return nil, ErrDockerUnavailable
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = r.cfg.DefaultTimeout
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, r.cfg.DockerBin, args...)
	stdoutBuf := newBoundedWriter(r.cfg.MaxOutputBytes)
	stderrBuf := newBoundedWriter(r.cfg.MaxOutputBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	start := time.Now()
	runErr := cmd.Run()
	durationMs := time.Since(start).Milliseconds()

	res := &ExecResult{
		Stdout:     stdoutBuf.String(),
		Stderr:     stderrBuf.String(),
		Truncated:  stdoutBuf.Truncated() || stderrBuf.Truncated(),
		DurationMs: durationMs,
	}

	if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}

	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return nil, fmt.Errorf("sandbox: execute docker: %w", runErr)
	}

	return res, nil
}

// boundedWriter is an io.Writer that retains at most limit bytes and discards
// any excess while recording that truncation occurred.
type boundedWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newBoundedWriter(limit int) *boundedWriter {
	if limit < 0 {
		limit = 0
	}
	return &boundedWriter{limit: limit}
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.buf.Len()
	if remaining <= 0 {
		if len(p) > 0 {
			w.truncated = true
		}
		return len(p), nil
	}
	if len(p) > remaining {
		w.buf.Write(p[:remaining])
		w.truncated = true
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}

func (w *boundedWriter) String() string {
	return w.buf.String()
}

func (w *boundedWriter) Truncated() bool {
	return w.truncated
}

// Ensure boundedWriter implements io.Writer at compile time.
var _ io.Writer = (*boundedWriter)(nil)
