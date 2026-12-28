package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/api"
	"github.com/ericcao/kestrel/internal/auth"
	"github.com/ericcao/kestrel/internal/config"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/mcp"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/sandbox"
	"github.com/ericcao/kestrel/internal/scheduler"
	"github.com/ericcao/kestrel/internal/tools"
)

func main() {
	subcmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		subcmd = args[0]
		args = args[1:]
	}

	var err error
	switch subcmd {
	case "serve":
		err = runServe(args)
	case "mcp":
		err = runMCP(args)
	case "setup":
		err = runSetup(args)
	case "doctor":
		err = runDoctor(args)
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		printUsage()
		fmt.Fprintf(os.Stderr, "\nunknown subcommand %q\n", subcmd)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "kestrel %s: %v\n", subcmd, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Kestrel — Local-first AI workbench

Usage:
  kestrel [command] [flags]

Commands:
  serve     Start the Kestrel HTTP/SSE server, worker pool, and scheduler (default)
  mcp       Run the stdio MCP memory bridge for coding agents
  setup     Initialize data directory, master key, and SQLite database
  doctor    Check DB, Ollama, embedding model, Docker sandbox, and CLI tools`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	masterKey, err := cfg.EnsureDataDir()
	if err != nil {
		return fmt.Errorf("ensure data dir: %w", err)
	}

	dbPath := filepath.Join(cfg.DataDir, "kestrel.db")
	store, err := db.Open(dbPath, masterKey)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer func() { _ = store.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	anthKey := getSettingOrDefault(ctx, store, "anthropic_api_key", cfg.AnthropicAPIKey)
	oaiKey := getSettingOrDefault(ctx, store, "openai_api_key", cfg.OpenAIAPIKey)
	gemKey := getSettingOrDefault(ctx, store, "gemini_api_key", cfg.GeminiAPIKey)
	ollamaURL := getSettingOrDefault(ctx, store, "ollama_url", cfg.OllamaURL)
	embedModel := getSettingOrDefault(ctx, store, "embedding_model", cfg.EmbedModel)
	omlxURL := getSettingOrDefault(ctx, store, "omlx_url", cfg.OMLXURL)
	omlxKey := getSettingOrDefault(ctx, store, "omlx_api_key", cfg.OMLXAPIKey)

	authSvc := auth.New(store)
	router := llm.NewRouter(anthKey, oaiKey, gemKey, ollamaURL)
	if omlxURL != "" {
		router.SetOMLX(omlxURL, omlxKey)
	}
	embedder := llm.NewOllamaProvider(ollamaURL, embedModel)

	memEng, err := memory.NewEngine(store, embedder)
	if err != nil {
		return fmt.Errorf("init memory engine: %w", err)
	}

	sb := sandbox.NewDockerRunner(sandbox.Config{
		DefaultImage:   cfg.SandboxImage,
		DefaultTimeout: time.Duration(cfg.SandboxTimeoutSec) * time.Second,
	})
	toolReg := tools.NewRegistry(store, sb, agent.NewMemoryAdapter(memEng))
	agentEng := agent.NewEngine(store, router, memEng, toolReg)
	workers := agent.NewWorkerPool(agentEng, 2)
	sched := scheduler.New(store)
	mcpBridge := mcp.NewBridge(store, memEng)
	nightRunner := scheduler.NewNightRunner(store, projectDocIndexerAdapter{mem: memEng})
	nightRunner.SetRecallTester(memEng)
	meetingSvc := agent.NewMeetingService(store, router, memEng)

	srv := api.NewServer(cfg, store, authSvc, router, memEng, sb, toolReg, agentEng, workers, sched, mcpBridge)
	srv.SetNightRunner(nightRunner)
	srv.SetMeetingService(meetingSvc)
	if err := srv.LoadCustomProviders(ctx); err != nil {
		return fmt.Errorf("load custom providers: %w", err)
	}
	_ = srv.LoadMCPServers(ctx)

	workers.Start(ctx)
	if err := sched.Start(ctx); err != nil {
		workers.Stop()
		return fmt.Errorf("start scheduler: %w", err)
	}
	if err := nightRunner.StartDaily(ctx, "0 2 * * *"); err != nil {
		sched.Stop()
		workers.Stop()
		return fmt.Errorf("start night runner: %w", err)
	}

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		nightRunner.Stop()
		sched.Stop()
		workers.Stop()
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("Kestrel listening at http://127.0.0.1:%d (bind %s)\n", cfg.Port, addr)
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		fmt.Println("\nShutting down Kestrel...")
	case serveErr := <-errCh:
		if serveErr != nil {
			nightRunner.Stop()
			sched.Stop()
			workers.Stop()
			return serveErr
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	_ = srv.Close()
	nightRunner.Stop()
	sched.Stop()
	workers.Stop()
	return nil
}

type projectDocIndexerAdapter struct {
	mem *memory.Engine
}

func (a projectDocIndexerAdapter) IndexProjectDocs(ctx context.Context, projectID string) (int, error) {
	rep, err := a.mem.IndexProjectDocs(ctx, projectID)
	if err != nil {
		return 0, err
	}
	return rep.ChunksStored, nil
}

func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	client := fs.String("client", "claude-code", "MCP client name")
	backendURL := fs.String("url", fmt.Sprintf("http://127.0.0.1:%d", config.DefaultPort), "Kestrel backend URL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	capToken := strings.TrimSpace(os.Getenv("KESTREL_SESSION_CAPABILITY"))
	if capToken == "" {
		return errors.New("KESTREL_SESSION_CAPABILITY environment variable is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return mcp.RunStdio(ctx, *backendURL, capToken, *client, os.Stdin, os.Stdout)
}

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	masterKey, err := cfg.EnsureDataDir()
	if err != nil {
		return fmt.Errorf("ensure data dir: %w", err)
	}

	dbPath := filepath.Join(cfg.DataDir, "kestrel.db")
	store, err := db.Open(dbPath, masterKey)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	_ = store.Close()

	fmt.Printf("Kestrel is ready.\n  Data dir: %s\n  Database: %s\n", cfg.DataDir, dbPath)
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	masterKey, err := cfg.EnsureDataDir()
	if err != nil {
		return fmt.Errorf("ensure data dir: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dbPath := filepath.Join(cfg.DataDir, "kestrel.db")
	dbStatus := "OK"
	store, err := db.Open(dbPath, masterKey)
	if err != nil {
		dbStatus = fmt.Sprintf("FAIL (%v)", err)
	} else {
		if pingErr := store.DB().PingContext(ctx); pingErr != nil {
			dbStatus = fmt.Sprintf("FAIL (%v)", pingErr)
		}
		_ = store.Close()
	}

	ollamaStatus, embedStatus := checkOllamaDoctor(ctx, cfg.OllamaURL, cfg.EmbedModel)

	sb := sandbox.NewDockerRunner(sandbox.Config{
		DefaultImage:   cfg.SandboxImage,
		DefaultTimeout: time.Duration(cfg.SandboxTimeoutSec) * time.Second,
	})
	dockerStatus := "UNAVAILABLE (fail-closed)"
	if sb.Available(ctx) {
		dockerStatus = "OK"
	}

	fmt.Println("Kestrel Doctor")
	fmt.Println("------------------------------------------------------------")
	fmt.Printf("%-26s %s\n", "Data Directory:", cfg.DataDir)
	fmt.Printf("%-26s %s\n", "SQLite Database:", dbStatus)
	fmt.Printf("%-26s %s\n", "Ollama ("+cfg.OllamaURL+"):", ollamaStatus)
	fmt.Printf("%-26s %s\n", "Embed Model ("+cfg.EmbedModel+"):", embedStatus)
	if cfg.OMLXURL != "" {
		omlxStatus := checkOMLXDoctor(ctx, cfg.OMLXURL, cfg.OMLXAPIKey)
		fmt.Printf("%-26s %s\n", "oMLX ("+cfg.OMLXURL+"):", omlxStatus)
	}
	fmt.Printf("%-26s %s\n", "Docker Sandbox:", dockerStatus)
	for _, bin := range []string{"claude", "codex", "agy"} {
		status := "NOT FOUND"
		if p, err := exec.LookPath(bin); err == nil {
			status = "OK (" + p + ")"
		}
		fmt.Printf("%-26s %s\n", "CLI "+bin+":", status)
	}
	return nil
}

func checkOllamaDoctor(ctx context.Context, ollamaURL, embedModel string) (string, string) {
	url := strings.TrimRight(ollamaURL, "/") + "/api/tags"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Sprintf("FAIL (%v)", err), "UNKNOWN"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("UNAVAILABLE (%v)", err), "UNAVAILABLE"
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("FAIL (HTTP %d)", resp.StatusCode), "UNKNOWN"
	}

	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "OK", fmt.Sprintf("UNKNOWN (%v)", err)
	}

	for _, m := range payload.Models {
		if m.Name == embedModel || strings.HasPrefix(m.Name, embedModel+":") {
			return "OK", "OK"
		}
	}
	return "OK", "MISSING (run: ollama pull " + embedModel + ")"
}

func checkOMLXDoctor(ctx context.Context, omlxURL, apiKey string) string {
	p := llm.NewNamedOpenAIProvider("omlx", apiKey, llm.NormalizeOpenAIBaseURL(omlxURL), true)
	models, err := p.ListModels(ctx)
	if err != nil {
		return fmt.Sprintf("UNAVAILABLE (%v)", err)
	}
	return fmt.Sprintf("OK (%d models)", len(models))
}

func getSettingOrDefault(ctx context.Context, store *db.Store, key, fallback string) string {
	st, err := store.GetSetting(ctx, key)
	if err == nil && strings.TrimSpace(st.Value) != "" {
		return st.Value
	}
	return fallback
}
