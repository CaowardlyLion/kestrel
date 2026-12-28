package db

// Setting represents a row in the settings table.
type Setting struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Encrypted bool   `json:"encrypted"`
	UpdatedAt string `json:"updated_at"`
}

// Project represents a row in the projects table.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	RootPath    string `json:"root_path"`
	Description string `json:"description"`
	SyncFiles   bool   `json:"sync_files"`
	LocalOnly   bool   `json:"local_only"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// Agent represents a row in the agents table.
type Agent struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Role         string  `json:"role"`
	Description  string  `json:"description"`
	Personality  string  `json:"personality"`
	SystemPrompt string  `json:"system_prompt"`
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`
	IsDefault    bool    `json:"is_default"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

// AgentSkill represents a row in the agent_skills table.
type AgentSkill struct {
	ID          string `json:"id"`
	AgentID     string `json:"agent_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	ContentHash string `json:"content_hash"`
	CreatedAt   string `json:"created_at"`
}

// AgentToolGrant represents a row in the agent_tool_grants table.
type AgentToolGrant struct {
	AgentID    string `json:"agent_id"`
	ToolName   string `json:"tool_name"`
	Mode       string `json:"mode"`
	ConfigJSON string `json:"config_json"`
}

// ChatSession represents a row in the chat_sessions table.
type ChatSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	AgentID   string `json:"agent_id"`
	ProjectID string `json:"project_id,omitempty"`
	Pinned    bool   `json:"pinned"`
	Archived  bool   `json:"archived"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// ChatMessage represents a row in the chat_messages table.
type ChatMessage struct {
	ID            string `json:"id"`
	SessionID     string `json:"session_id"`
	Role          string `json:"role"`
	Content       string `json:"content"`
	ToolCallsJSON string `json:"tool_calls_json"`
	ToolCallID    string `json:"tool_call_id,omitempty"`
	MetadataJSON  string `json:"metadata_json"`
	CreatedAt     string `json:"created_at"`
}

// Task represents a row in the tasks table.
type Task struct {
	ID           string `json:"id"`
	Code         string `json:"code"`
	ProjectID    string `json:"project_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	Priority     int    `json:"priority"`
	CronExpr     string `json:"cron_expr,omitempty"`
	CronEnabled  bool   `json:"cron_enabled"`
	LastRunID    string `json:"last_run_id,omitempty"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// TaskRun represents a row in the task_runs table.
type TaskRun struct {
	ID             string `json:"id"`
	TaskID         string `json:"task_id"`
	AgentID        string `json:"agent_id"`
	Status         string `json:"status"`
	LeaseOwner     string `json:"lease_owner,omitempty"`
	LeaseExpiresAt string `json:"lease_expires_at,omitempty"`
	Iteration      int    `json:"iteration"`
	ResultText     string `json:"result_text,omitempty"`
	ErrorText      string `json:"error_text,omitempty"`
	StartedAt      string `json:"started_at,omitempty"`
	FinishedAt     string `json:"finished_at,omitempty"`
	CreatedAt      string `json:"created_at"`
}

// TaskRunStep represents a row in the task_run_steps table.
type TaskRunStep struct {
	ID         string `json:"id"`
	RunID      string `json:"run_id"`
	StepIndex  int    `json:"step_index"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	InputJSON  string `json:"input_json"`
	OutputJSON string `json:"output_json"`
	ErrorText  string `json:"error_text,omitempty"`
	DurationMs int64  `json:"duration_ms"`
	CreatedAt  string `json:"created_at"`
}

// ToolApproval represents a row in the tool_approvals table.
type ToolApproval struct {
	ID         string `json:"id"`
	RunID      string `json:"run_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	AgentID    string `json:"agent_id"`
	ToolName   string `json:"tool_name"`
	ParamsJSON string `json:"params_json"`
	Reason     string `json:"reason,omitempty"`
	Status     string `json:"status"`
	DecidedAt  string `json:"decided_at,omitempty"`
	ExpiresAt  string `json:"expires_at"`
	CreatedAt  string `json:"created_at"`
}

// Memory represents a row in the memories table.
type Memory struct {
	ID             string `json:"id"`
	DrawerKind     string `json:"drawer_kind"`
	DrawerKey      string `json:"drawer_key"`
	TopicKey       string `json:"topic_key"`
	Layer          string `json:"layer"`
	Content        string `json:"content"`
	Importance     int    `json:"importance"`
	Source         string `json:"source"`
	Trust          string `json:"trust"`
	Status         string `json:"status"`
	ValidFrom      string `json:"valid_from"`
	ValidTo        string `json:"valid_to,omitempty"`
	SupersededBy   string `json:"superseded_by,omitempty"`
	Embedding      []byte `json:"-"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	EmbeddingDims  int    `json:"embedding_dims"`
	Version        int    `json:"version"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// MemoryVersion represents a row in the memory_versions table.
type MemoryVersion struct {
	ID        string `json:"id"`
	MemoryID  string `json:"memory_id"`
	Version   int    `json:"version"`
	Content   string `json:"content"`
	ChangedBy string `json:"changed_by"`
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"created_at"`
}

// PinnedFact represents a row in the memory_pinned_facts table.
type PinnedFact struct {
	ID        string `json:"id"`
	ScopeKind string `json:"scope_kind"`
	ScopeKey  string `json:"scope_key"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// MemoryProposal represents a row in the memory_proposals table.
type MemoryProposal struct {
	ID             string `json:"id"`
	DrawerKind     string `json:"drawer_kind"`
	DrawerKey      string `json:"drawer_key"`
	TopicKey       string `json:"topic_key"`
	TargetMemoryID string `json:"target_memory_id,omitempty"`
	Content        string `json:"content"`
	Reason         string `json:"reason,omitempty"`
	Source         string `json:"source"`
	Status         string `json:"status"`
	CreatedAt      string `json:"created_at"`
	DecidedAt      string `json:"decided_at,omitempty"`
}

// Handoff represents a row in the agent_handoffs table.
type Handoff struct {
	ID            string `json:"id"`
	ScopeKind     string `json:"scope_kind"`
	ScopeID       string `json:"scope_id"`
	AgentID       string `json:"agent_id,omitempty"`
	Source        string `json:"source"`
	DoneJSON      string `json:"done_json"`
	LeftJSON      string `json:"left_json"`
	NextJSON      string `json:"next_json"`
	BlockersJSON  string `json:"blockers_json"`
	FilesJSON     string `json:"files_json"`
	QuestionsJSON string `json:"questions_json"`
	CreatedAt     string `json:"created_at"`
}

// SessionCapability represents a row in the session_capabilities table.
type SessionCapability struct {
	ID         string `json:"id"`
	TokenHash  string `json:"token_hash"`
	ProjectID  string `json:"project_id"`
	AgentID    string `json:"agent_id,omitempty"`
	ClientName string `json:"client_name,omitempty"`
	ScopesJSON string `json:"scopes_json"`
	ExpiresAt  string `json:"expires_at"`
	RevokedAt  string `json:"revoked_at,omitempty"`
	CreatedAt  string `json:"created_at"`
}

// MemoryPlaceSetting represents a row in the memory_place_settings table.
type MemoryPlaceSetting struct {
	DrawerKind string `json:"drawer_kind"`
	DrawerKey  string `json:"drawer_key"`
	LocalOnly  bool   `json:"local_only"`
}
