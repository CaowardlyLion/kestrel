export interface HealthResponse {
  status: string;
  version?: string;
  docker_available?: boolean;
  docker_status?: string;
  ollama_available?: boolean;
  db_ok?: boolean;
}

export interface SetupStatus {
  initialized?: boolean;
  needsSetup?: boolean;
  needs_setup?: boolean;
  noAuth?: boolean;
  no_auth?: boolean;
  authenticated?: boolean;
}

export interface SettingsMap {
  anthropic_api_key?: string;
  openai_api_key?: string;
  gemini_api_key?: string;
  ollama_url?: string;
  embedding_model?: string;
  default_provider?: string;
  default_model?: string;
  docker_sandbox_enabled?: string | boolean;
  [key: string]: unknown;
}

export type ToolMode = 'allow' | 'ask' | 'deny';

export interface Agent {
  id: string;
  name: string;
  role: string;
  description: string;
  personality: string;
  system_prompt: string;
  provider: string;
  model: string;
  temperature: number;
  max_tokens: number;
  is_default: boolean | number;
  created_at: string;
  updated_at: string;
}

export interface AgentSkill {
  id: string;
  agent_id: string;
  name: string;
  description: string;
  body: string;
  content_hash?: string;
  created_at: string;
}

export interface AgentExportBundle {
  schema_version: number;
  agent: Partial<Agent> & Record<string, unknown>;
  skills: Array<Partial<AgentSkill> & Record<string, unknown>>;
}

export interface AgentToolGrant {
  agent_id?: string;
  tool_name: string;
  mode: ToolMode;
  config_json?: string;
}

export interface ProviderModelInfo {
  id: string;
  name?: string;
  provider: string;
  available?: boolean;
  context_window?: number;
}

export interface ProviderModelsResponse {
  providers?: Record<string, string[] | ProviderModelInfo[]>;
  models?: ProviderModelInfo[];
}

export interface CustomProvider {
  id: string;
  name: string;
  kind: string;
  base_url: string;
  api_key?: string;
  is_local: boolean | number;
  created_at: string;
  updated_at: string;
}

export interface Project {
  id: string;
  name: string;
  slug: string;
  root_path: string;
  description: string;
  sync_files: boolean | number;
  local_only: boolean | number;
  created_at: string;
  updated_at: string;
}

export interface ProjectTreeEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
}

export interface ProjectTreeResponse {
  path: string;
  entries: ProjectTreeEntry[];
}

export interface ProjectFileResponse {
  path: string;
  content: string;
  size: number;
}

export interface ProjectGitDiffResponse {
  is_git: boolean;
  status: string;
  diff: string;
}

export interface SessionCapability {
  id: string;
  project_id: string;
  agent_id?: string;
  client_name: string;
  scopes?: string[];
  scopes_json?: string;
  token?: string;
  expires_at: string;
  revoked_at?: string;
  created_at: string;
}

export interface AttachedFile {
  name: string;
  content: string;
}

export interface ChatSession {
  id: string;
  title: string;
  agent_id: string;
  project_id?: string | null;
  pinned?: boolean;
  archived?: boolean;
  created_at: string;
  updated_at: string;
}

export interface ToolCallItem {
  id?: string;
  name: string;
  arguments?: unknown;
  result?: unknown;
  error?: string;
  status?: 'running' | 'done' | 'error' | 'waiting_approval';
}

export interface ChatMessage {
  id: string;
  session_id: string;
  role: 'user' | 'assistant' | 'tool' | 'system';
  content: string;
  images?: string[];
  files?: AttachedFile[];
  tool_calls_json?: string;
  tool_calls?: ToolCallItem[];
  tool_call_id?: string;
  metadata_json?: string;
  created_at: string;
}

export type ChatSSEEventType =
  | 'meta'
  | 'delta'
  | 'tool_start'
  | 'tool_result'
  | 'approval_required'
  | 'done'
  | 'error';

export interface SSEEvent<T = Record<string, unknown>> {
  event: string;
  data: T;
}

export type TaskStatus =
  | 'backlog'
  | 'todo'
  | 'in_progress'
  | 'waiting_approval'
  | 'blocked'
  | 'done'
  | 'failed';

export interface Task {
  id: string;
  code: string;
  project_id?: string | null;
  agent_id?: string | null;
  parent_task_id?: string;
  title: string;
  description: string;
  status: TaskStatus;
  priority: number;
  cron_expr: string;
  cron_enabled: boolean | number;
  last_run_id?: string;
  created_at: string;
  updated_at: string;
}

export type TaskRunStatus =
  | 'queued'
  | 'running'
  | 'waiting_approval'
  | 'completed'
  | 'failed'
  | 'cancelled';

export interface TaskRun {
  id: string;
  task_id: string;
  agent_id: string;
  status: TaskRunStatus;
  iteration: number;
  result_text?: string;
  error_text?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  steps?: TaskRunStep[];
}

export interface TaskRunStep {
  id: string;
  run_id: string;
  step_index: number;
  kind: 'model' | 'tool' | 'approval';
  name: string;
  input_json: string;
  output_json: string;
  error_text?: string;
  duration_ms: number;
  created_at: string;
}

export interface ToolApproval {
  id: string;
  run_id?: string;
  session_id?: string;
  agent_id: string;
  tool_name: string;
  params_json: string;
  reason?: string;
  status: 'pending' | 'approved' | 'denied' | 'expired' | 'executed';
  decided_at?: string;
  expires_at: string;
  created_at: string;
}

export type DrawerKind = 'owner' | 'project' | 'experience' | 'task' | 'people';
export type MemoryLayer = 'working' | 'experiential' | 'factual';
export type MemorySource = 'owner' | 'agent' | 'coding_app' | 'import';
export type MemoryTrust = 'verified' | 'unchecked' | 'imported';

export interface Memory {
  id: string;
  drawer_kind: DrawerKind;
  drawer_key: string;
  topic_key: string;
  layer: MemoryLayer;
  content: string;
  importance: number;
  source: MemorySource;
  trust: MemoryTrust;
  status: 'active' | 'replaced' | 'deleted';
  valid_from: string;
  valid_to?: string;
  superseded_by?: string;
  version: number;
  score?: number;
  created_at: string;
  updated_at: string;
}

export interface MemoryVersion {
  id: string;
  memory_id: string;
  version: number;
  content: string;
  changed_by: string;
  reason: string;
  created_at: string;
}

export interface PinnedFact {
  id: string;
  scope_kind: 'global' | 'project';
  scope_key: string;
  content: string;
  created_at: string;
  updated_at: string;
}

export interface MemoryProposal {
  id: string;
  drawer_kind: DrawerKind;
  drawer_key: string;
  topic_key: string;
  target_memory_id?: string;
  content: string;
  reason: string;
  source: string;
  status: 'pending' | 'approved' | 'rejected';
  created_at: string;
  decided_at?: string;
}

export interface AgentHandoff {
  id: string;
  scope_kind: 'conversation' | 'task' | 'project';
  scope_id: string;
  agent_id: string;
  source: string;
  done?: string[];
  left?: string[];
  next?: string[];
  blockers?: string[];
  files?: string[];
  questions?: string[];
  done_json?: string;
  left_json?: string;
  next_json?: string;
  blockers_json?: string;
  files_json?: string;
  questions_json?: string;
  created_at: string;
}

export interface DocIndexReport {
  ProjectID: string;
  FilesScanned: number;
  FilesIndexed: number;
  FilesSkipped: number;
  ChunksStored: number;
  FilesRemoved: number;
}

export interface ProjectDocItem {
  rel_path: string;
  file_hash: string;
  chunk_count: number;
  updated_at: string;
}

export interface DocChunkHit {
  ID: string;
  ProjectID: string;
  RelPath: string;
  Heading: string;
  Content: string;
  ChunkIndex: number;
  Score: number;
}

export interface NightReport {
  started_at: string;
  finished_at: string;
  projects_indexed: number;
  chunks_indexed: number;
  summaries_written: number;
  duplicate_memories: number;
  self_tests_passed?: number;
  self_tests_total?: number;
  errors?: string[];
}

export interface ProjectSummary {
  id: string;
  project_id: string;
  kind?: string;
  summary?: string;
  summary_date?: string;
  summary_text?: string;
  content?: string;
  created_at: string;
  [key: string]: unknown;
}

export type McpClientName =
  | 'claude-code'
  | 'cursor'
  | 'antigravity'
  | 'codex'
  | 'copilot'
  | 'gemini';

export interface TaskSyncReport {
  file_path: string;
  exported: number;
  imported: number;
  updated: number;
}

export interface OllamaPullResponse {
  ok: boolean;
  model: string;
  status: string;
}

export interface McpInstallResponse {
  config_path: string;
  token?: string;
}

export interface ImportReport {
  proposals_created: number;
  secrets_redacted: number;
}

export interface MeetingMessage {
  id: string;
  speaker_type: 'user' | 'agent' | string;
  agent_id?: string;
  agent_name: string;
  content: string;
  created_at: string;
}

export interface MeetingDecision {
  id: string;
  text: string;
  task_id?: string;
  status: string;
}

export interface Meeting {
  id: string;
  title: string;
  topic: string;
  project_id?: string;
  status: string;
  created_at: string;
  updated_at: string;
  participant_ids: string[];
  messages: MeetingMessage[];
  decisions: MeetingDecision[];
}

export interface MessageSearchHit {
  message_id: string;
  session_id: string;
  session_title: string;
  role: string;
  content: string;
  snippet: string;
  created_at: string;
}

export interface UsageBreakdownItem {
  provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  requests?: number;
}

export interface UsageSummary {
  total_input_tokens?: number;
  total_output_tokens?: number;
  total_tokens?: number;
  input_tokens?: number;
  output_tokens?: number;
  by_provider?: Record<string, { input_tokens: number; output_tokens: number; total_tokens?: number; requests?: number }>;
  by_model?: UsageBreakdownItem[] | Record<string, { input_tokens: number; output_tokens: number; total_tokens?: number; requests?: number }>;
  items?: UsageBreakdownItem[];
  [key: string]: unknown;
}

export interface MemoryGraphNode {
  id: string;
  type: 'memory' | 'entity' | string;
  label: string;
}

export interface MemoryGraphEdge {
  id: string;
  source: string;
  target: string;
  relation: string;
  weight: number;
  created_at: string;
}

export interface MemoryGraph {
  nodes: MemoryGraphNode[];
  edges: MemoryGraphEdge[];
  node_count?: number;
  edge_count?: number;
}

export interface OpenQuestion {
  id: string;
  project_id?: string;
  question: string;
  answer?: string;
  status: 'open' | 'answered' | string;
  memory_id?: string;
  created_at: string;
  answered_at?: string;
}

export interface AuditEntry {
  id: string;
  category: string;
  action: string;
  actor: string;
  target_id: string;
  details?: Record<string, unknown>;
  details_json?: string;
  created_at: string;
}

export interface McpServerConfig {
  id?: string;
  name: string;
  command: string;
  args?: string[];
  env?: Record<string, string>;
  status?: string;
}

export interface McpToolInfo {
  full_name: string;
  server_name: string;
  tool_name: string;
  description: string;
  input_schema?: Record<string, unknown>;
}

export interface WorkflowNode {
  id: string;
  kind: 'prompt' | 'condition' | 'delay' | string;
  name?: string;
  agent_id?: string;
  prompt?: string;
  expr?: string;
  delay_ms?: number;
  config?: Record<string, unknown>;
}

export interface WorkflowEdge {
  from: string;
  to: string;
  condition?: string;
}

export interface Workflow {
  id: string;
  name: string;
  description?: string;
  nodes: WorkflowNode[];
  edges: WorkflowEdge[];
  enabled: boolean;
}

export interface WorkflowRun {
  id: string;
  workflow_id: string;
  status: string;
  outputs?: Record<string, string>;
  error?: string;
  started_at: string;
  finished_at: string;
}

export interface ScannedSkill {
  source: string;
  name: string;
  description: string;
  body: string;
  path: string;
}
