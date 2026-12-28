package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/agent"
	"github.com/ericcao/kestrel/internal/audit"
	"github.com/ericcao/kestrel/internal/auth"
	"github.com/ericcao/kestrel/internal/config"
	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/mcp"
	"github.com/ericcao/kestrel/internal/mcpclient"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/ericcao/kestrel/internal/sandbox"
	"github.com/ericcao/kestrel/internal/scheduler"
	"github.com/ericcao/kestrel/internal/tools"
	"github.com/ericcao/kestrel/internal/workflows"
	"github.com/ericcao/kestrel/web"
)

// Server exposes the Kestrel REST/SSE API and embedded React SPA.
type Server struct {
	cfg       *config.Config
	store     *db.Store
	auth      *auth.Service
	router    *llm.Router
	mem       *memory.Engine
	sandbox   sandbox.Runner
	tools     *tools.Registry
	agent     *agent.Engine
	workers   *agent.WorkerPool
	sched     *scheduler.Scheduler
	mcpBridge *mcp.Bridge
	mcpClient *mcpclient.Manager
	audit     *audit.Logger
	workflows *workflows.Engine
	night     *scheduler.NightRunner
	meetings  *agent.MeetingService

	handler http.Handler
}

// NewServer wires all Kestrel subsystems into an HTTP/SSE server.
func NewServer(
	cfg *config.Config,
	store *db.Store,
	authSvc *auth.Service,
	router *llm.Router,
	mem *memory.Engine,
	sb sandbox.Runner,
	toolReg *tools.Registry,
	agentEng *agent.Engine,
	workers *agent.WorkerPool,
	sched *scheduler.Scheduler,
	mcpBridge *mcp.Bridge,
) *Server {
	var auditLog *audit.Logger
	var wfEng *workflows.Engine
	if store != nil && store.DB() != nil {
		auditLog = audit.New(store.DB())
		wfEng = workflows.NewEngine(store.DB(), newServerPromptRunner(store, router))
	} else {
		wfEng = workflows.NewEngine(nil, newServerPromptRunner(store, router))
	}

	s := &Server{
		cfg:       cfg,
		store:     store,
		auth:      authSvc,
		router:    router,
		mem:       mem,
		sandbox:   sb,
		tools:     toolReg,
		agent:     agentEng,
		workers:   workers,
		sched:     sched,
		mcpBridge: mcpBridge,
		mcpClient: mcpclient.NewManager(30 * time.Second),
		audit:     auditLog,
		workflows: wfEng,
		night:     scheduler.NewNightRunner(store, newProjectDocIndexerAdapter(mem)),
		meetings:  agent.NewMeetingService(store, router, mem),
	}

	if toolReg != nil && s.mcpClient != nil {
		toolReg.SetMCPManager(s.mcpClient)
	}
	if s.night != nil && mem != nil {
		s.night.SetRecallTester(mem)
	}

	apiMux := http.NewServeMux()
	s.registerAPIRoutes(apiMux)

	noAuth := cfg != nil && cfg.NoAuth
	var apiHandler http.Handler = apiMux
	if s.auth != nil {
		apiHandler = s.auth.Middleware(noAuth)(apiMux)
	}
	apiHandler = corsMiddleware(apiHandler)

	rootMux := http.NewServeMux()
	rootMux.Handle("/api/", apiHandler)
	rootMux.Handle("/", spaHandler())

	s.handler = rootMux
	if store != nil && router != nil {
		_ = s.LoadCustomProviders(context.Background())
	}
	return s
}

// SetNightRunner sets the NightRunner instance used by night maintenance endpoints.
func (s *Server) SetNightRunner(n *scheduler.NightRunner) {
	s.night = n
}

// SetMeetingService sets the MeetingService instance used by meeting endpoints.
func (s *Server) SetMeetingService(m *agent.MeetingService) {
	s.meetings = m
}

// LoadMCPServers connects all enabled external MCP servers from SQLite.
// Failures for individual servers are non-fatal so startup continues.
func (s *Server) LoadMCPServers(ctx context.Context) error {
	if s.store == nil || s.store.DB() == nil || s.mcpClient == nil {
		return nil
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT name, command, args_json, env_json
		FROM mcp_servers
		WHERE enabled = 1
		ORDER BY created_at ASC
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var cfgs []mcpclient.ServerConfig
	for rows.Next() {
		var name, command, argsJSON, envJSON string
		if err := rows.Scan(&name, &command, &argsJSON, &envJSON); err != nil {
			return err
		}
		var args []string
		var env map[string]string
		_ = json.Unmarshal([]byte(argsJSON), &args)
		_ = json.Unmarshal([]byte(envJSON), &env)
		cfgs = append(cfgs, mcpclient.ServerConfig{
			Name:    name,
			Command: command,
			Args:    args,
			Env:     env,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, cfg := range cfgs {
		_, _ = s.mcpClient.Connect(ctx, cfg)
	}
	return nil
}

// Close releases background resources owned by the server (e.g. external MCP processes).
func (s *Server) Close() error {
	if s.mcpClient != nil {
		return s.mcpClient.Close()
	}
	return nil
}

// Handler returns the root http.Handler for the server.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) registerAPIRoutes(mux *http.ServeMux) {
	// System & Auth
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/setup/init", s.handleSetupInit)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	mux.HandleFunc("POST /api/ollama/pull", s.handleOllamaPull)

	// Agents
	mux.HandleFunc("GET /api/agents", s.handleListAgents)
	mux.HandleFunc("POST /api/agents", s.handleCreateAgent)
	mux.HandleFunc("POST /api/agents/import", s.handleImportAgent)
	mux.HandleFunc("GET /api/agents/{id}", s.handleGetAgent)
	mux.HandleFunc("GET /api/agents/{id}/export", s.handleExportAgent)
	mux.HandleFunc("PUT /api/agents/{id}", s.handleUpdateAgent)
	mux.HandleFunc("DELETE /api/agents/{id}", s.handleDeleteAgent)
	mux.HandleFunc("GET /api/agents/{id}/grants", s.handleGetAgentGrants)
	mux.HandleFunc("PUT /api/agents/{id}/grants", s.handleUpdateAgentGrants)
	mux.HandleFunc("GET /api/agents/{id}/skills", s.handleListAgentSkills)
	mux.HandleFunc("POST /api/agents/{id}/skills", s.handleCreateAgentSkill)
	mux.HandleFunc("DELETE /api/agents/{id}/skills/{skillId}", s.handleDeleteAgentSkill)
	mux.HandleFunc("GET /api/providers/models", s.handleListProviderModels)
	mux.HandleFunc("GET /api/providers/custom", s.handleListCustomProviders)
	mux.HandleFunc("POST /api/providers/custom", s.withAudit("provider", "create", s.handleCreateCustomProvider))
	mux.HandleFunc("DELETE /api/providers/custom/{id}", s.withAudit("provider", "delete", s.handleDeleteCustomProvider))

	// Projects & MCP
	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	mux.HandleFunc("PUT /api/projects/{id}", s.handleUpdateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	mux.HandleFunc("GET /api/projects/{id}/tree", s.handleProjectTree)
	mux.HandleFunc("GET /api/projects/{id}/file", s.handleProjectFile)
	mux.HandleFunc("GET /api/projects/{id}/git-diff", s.handleProjectGitDiff)
	mux.HandleFunc("POST /api/projects/{id}/sync-files", s.handleSyncProjectFiles)
	mux.HandleFunc("POST /api/projects/{id}/sync-tasks", s.handleSyncProjectTasks)
	mux.HandleFunc("POST /api/projects/{id}/index-docs", s.handleIndexProjectDocs)
	mux.HandleFunc("GET /api/projects/{id}/docs", s.handleListProjectDocs)
	mux.HandleFunc("POST /api/projects/{id}/docs/search", s.handleSearchProjectDocs)
	mux.HandleFunc("GET /api/projects/{id}/summaries", s.handleListProjectSummaries)
	mux.HandleFunc("POST /api/projects/{id}/mcp/install", s.handleInstallProjectMCP)
	mux.HandleFunc("GET /api/projects/{id}/capabilities", s.handleListProjectCapabilities)
	mux.HandleFunc("POST /api/projects/{id}/capabilities", s.handleCreateProjectCapability)
	mux.HandleFunc("DELETE /api/capabilities/{id}", s.handleRevokeCapability)
	mux.HandleFunc("POST /api/mcp/call", s.handleMCPCall)

	// Chat (SSE)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("PUT /api/sessions/{id}", s.handleUpdateSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.handleListSessionMessages)
	mux.HandleFunc("DELETE /api/sessions/{id}/messages/{msgId}", s.handleDeleteSessionMessage)
	mux.HandleFunc("POST /api/sessions/{id}/chat", s.handleChatSSE)

	// Tasks, Runs & Approvals
	mux.HandleFunc("GET /api/tasks", s.handleListTasks)
	mux.HandleFunc("POST /api/tasks", s.handleCreateTask)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleGetTask)
	mux.HandleFunc("PUT /api/tasks/{id}", s.handleUpdateTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.handleDeleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/run", s.handleRunTask)
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	mux.HandleFunc("GET /api/runs/{id}/events", s.handleRunEventsSSE)
	mux.HandleFunc("POST /api/runs/{id}/cancel", s.handleCancelRun)
	mux.HandleFunc("GET /api/approvals", s.handleListApprovals)
	mux.HandleFunc("POST /api/approvals/{id}/approve", s.handleApproveTool)
	mux.HandleFunc("POST /api/approvals/{id}/deny", s.handleDenyTool)

	// Memory & Handoffs
	mux.HandleFunc("GET /api/memories", s.handleListMemories)
	mux.HandleFunc("POST /api/memories", s.handleCreateMemory)
	mux.HandleFunc("POST /api/memories/search", s.handleSearchMemories)
	mux.HandleFunc("PUT /api/memories/{id}", s.handleUpdateMemory)
	mux.HandleFunc("DELETE /api/memories/{id}", s.handleDeleteMemory)
	mux.HandleFunc("GET /api/memories/{id}/versions", s.handleListMemoryVersions)
	mux.HandleFunc("GET /api/memories/{id}/where", s.handleMemoryWhere)
	mux.HandleFunc("GET /api/pinned-facts", s.handleListPinnedFacts)
	mux.HandleFunc("POST /api/pinned-facts", s.handleCreatePinnedFact)
	mux.HandleFunc("DELETE /api/pinned-facts/{id}", s.handleDeletePinnedFact)
	mux.HandleFunc("GET /api/proposals", s.handleListProposals)
	mux.HandleFunc("POST /api/proposals/{id}/approve", s.handleApproveProposal)
	mux.HandleFunc("POST /api/proposals/{id}/reject", s.handleRejectProposal)
	mux.HandleFunc("GET /api/handoffs", s.handleListHandoffs)
	mux.HandleFunc("POST /api/handoffs", s.handleCreateHandoff)
	mux.HandleFunc("GET /api/memory/places", s.handleListMemoryPlaces)
	mux.HandleFunc("PUT /api/memory/places", s.handleUpdateMemoryPlace)
	mux.HandleFunc("POST /api/memories/import", s.handleImportMemories)

	// Night Work & Meetings
	mux.HandleFunc("POST /api/night/run", s.handleNightRun)
	mux.HandleFunc("GET /api/night/status", s.handleNightStatus)
	mux.HandleFunc("GET /api/meetings", s.handleListMeetings)
	mux.HandleFunc("POST /api/meetings", s.handleCreateMeeting)
	mux.HandleFunc("GET /api/meetings/{id}", s.handleGetMeeting)
	mux.HandleFunc("DELETE /api/meetings/{id}", s.handleDeleteMeeting)
	mux.HandleFunc("PUT /api/meetings/{id}/participants", s.handleUpdateMeetingParticipants)
	mux.HandleFunc("POST /api/meetings/{id}/round", s.handleRunMeetingRound)
	mux.HandleFunc("POST /api/meetings/{id}/decisions/{decisionId}/promote", s.handlePromoteMeetingDecision)

	// Audit, External MCP, Skills, Chat Extras, Usage, Workflows & Memory Depth
	mux.HandleFunc("GET /api/audit", s.handleListAuditLogs)
	mux.HandleFunc("GET /api/mcp-servers", s.handleListMCPServers)
	mux.HandleFunc("POST /api/mcp-servers", s.handleCreateMCPServer)
	mux.HandleFunc("DELETE /api/mcp-servers/{id}", s.handleDeleteMCPServer)
	mux.HandleFunc("GET /api/mcp-servers/tools", s.handleListMCPTools)
	mux.HandleFunc("GET /api/skills/scan", s.handleScanSkills)
	mux.HandleFunc("POST /api/sessions/{id}/btw", s.handleSessionBtw)
	mux.HandleFunc("POST /api/sessions/{id}/fork", s.handleSessionFork)
	mux.HandleFunc("GET /api/sessions/{id}/export", s.handleSessionExport)
	mux.HandleFunc("GET /api/messages/search", s.handleSearchMessages)
	mux.HandleFunc("GET /api/usage", s.handleUsage)
	mux.HandleFunc("GET /api/workflows", s.handleListWorkflows)
	mux.HandleFunc("POST /api/workflows", s.handleCreateWorkflow)
	mux.HandleFunc("DELETE /api/workflows/{id}", s.handleDeleteWorkflow)
	mux.HandleFunc("POST /api/workflows/{id}/run", s.handleRunWorkflow)
	mux.HandleFunc("GET /api/memories/trash", s.handleListMemoryTrash)
	mux.HandleFunc("POST /api/memories/{id}/restore", s.handleRestoreMemory)
	mux.HandleFunc("DELETE /api/memories/{a}/{b}", s.handleDeleteMemoryTwoSeg)
	mux.HandleFunc("GET /api/memories/graph", s.handleMemoryGraph)
	mux.HandleFunc("GET /api/memories/questions", s.handleListMemoryQuestions)
	mux.HandleFunc("POST /api/memories/questions", s.handleCreateMemoryQuestion)
	mux.HandleFunc("POST /api/memories/questions/{id}/answer", s.handleAnswerMemoryQuestion)
	mux.HandleFunc("GET /api/memories/people/{key}/export", s.handleExportPerson)
	mux.HandleFunc("POST /api/memories/import-history", s.handleImportHistory)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "http://localhost:5173" || origin == "http://127.0.0.1:5173" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-Kestrel-Capability, X-Kestrel-Client")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func spaHandler() http.Handler {
	distFS, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(distFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if info, statErr := fs.Stat(distFS, clean); statErr == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}

		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func handleStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, data any) {
	if event == "" {
		event = "message"
	}
	payload, err := json.Marshal(data)
	if err != nil {
		payload = []byte(fmt.Sprintf(`{"error":%q}`, err.Error()))
		event = "error"
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload)
	if flusher != nil {
		flusher.Flush()
	}
}

func prepareSSE(w http.ResponseWriter) http.Flusher {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	return flusher
}
