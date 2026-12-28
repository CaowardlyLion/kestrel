import type {
  Agent,
  AgentExportBundle,
  AgentHandoff,
  AgentSkill,
  AgentToolGrant,
  AttachedFile,
  AuditEntry,
  ChatMessage,
  ChatSession,
  CustomProvider,
  DocChunkHit,
  DocIndexReport,
  DrawerKind,
  HealthResponse,
  ImportReport,
  McpClientName,
  McpInstallResponse,
  McpServerConfig,
  McpToolInfo,
  Meeting,
  Memory,
  MemoryGraph,
  MemoryProposal,
  MemoryVersion,
  MessageSearchHit,
  NightReport,
  OllamaPullResponse,
  OpenQuestion,
  PinnedFact,
  Project,
  ProjectDocItem,
  ProjectFileResponse,
  ProjectGitDiffResponse,
  ProjectSummary,
  ProjectTreeResponse,
  ProviderModelsResponse,
  SSEEvent,
  ScannedSkill,
  SessionCapability,
  SettingsMap,
  SetupStatus,
  Task,
  TaskRun,
  TaskSyncReport,
  ToolApproval,
  UsageSummary,
  Workflow,
  WorkflowRun,
} from './types';

const TOKEN_STORAGE_KEY = 'kestrel_auth_token';

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(handler: () => void) {
  unauthorizedHandler = handler;
}

export function getStoredToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_STORAGE_KEY);
  } catch {
    return null;
  }
}

export function setStoredToken(token: string | null) {
  try {
    if (token) {
      localStorage.setItem(TOKEN_STORAGE_KEY, token);
    } else {
      localStorage.removeItem(TOKEN_STORAGE_KEY);
    }
  } catch {
    // ignore storage errors
  }
}

export class ApiError extends Error {
  status: number;
  body: unknown;

  constructor(status: number, message: string, body?: unknown) {
    super(message);
    this.status = status;
    this.body = body;
  }
}

function buildHeaders(extra?: HeadersInit): Headers {
  const headers = new Headers(extra);
  if (!headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const token = getStoredToken();
  if (token && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${token}`);
  }
  return headers;
}

export async function apiFetch<T = unknown>(
  path: string,
  init: RequestInit = {},
): Promise<T> {
  const res = await fetch(path, {
    ...init,
    credentials: 'include',
    headers: buildHeaders(init.headers),
  });

  if (res.status === 401) {
    setStoredToken(null);
    unauthorizedHandler?.();
    throw new ApiError(401, 'Unauthorized');
  }

  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = text;
    }
  }

  if (!res.ok) {
    const msg =
      (parsed && typeof parsed === 'object' && 'error' in parsed
        ? String((parsed as { error: unknown }).error)
        : null) ||
      (typeof parsed === 'string' && parsed) ||
      `Request failed (${res.status})`;
    throw new ApiError(res.status, msg, parsed);
  }

  return parsed as T;
}

export async function streamSSE<T = Record<string, unknown>>(
  path: string,
  options: {
    method?: 'GET' | 'POST';
    body?: unknown;
    signal?: AbortSignal;
  },
  onEvent: (ev: SSEEvent<T>) => void,
): Promise<void> {
  const res = await fetch(path, {
    method: options.method ?? 'GET',
    credentials: 'include',
    headers: buildHeaders({ Accept: 'text/event-stream' }),
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    signal: options.signal,
  });

  if (res.status === 401) {
    setStoredToken(null);
    unauthorizedHandler?.();
    throw new ApiError(401, 'Unauthorized');
  }

  if (!res.ok) {
    const text = await res.text();
    throw new ApiError(res.status, text || `SSE failed (${res.status})`);
  }

  if (!res.body) {
    return;
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let currentEvent = 'message';
  let dataLines: string[] = [];

  const dispatch = () => {
    if (dataLines.length === 0) return;
    const raw = dataLines.join('\n');
    let parsed: unknown = raw;
    try {
      parsed = JSON.parse(raw);
    } catch {
      parsed = { text: raw };
    }
    onEvent({ event: currentEvent || 'message', data: parsed as T });
    currentEvent = 'message';
    dataLines = [];
  };

  while (true) {
    const { done, value } = await reader.read();
    if (done) {
      dispatch();
      break;
    }

    buffer += decoder.decode(value, { stream: true });
    const lines = buffer.split(/\r?\n/);
    buffer = lines.pop() ?? '';

    for (const line of lines) {
      if (line === '') {
        dispatch();
        continue;
      }
      if (line.startsWith(':')) {
        continue;
      }
      if (line.startsWith('event:')) {
        currentEvent = line.slice(6).trim();
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart());
      }
    }
  }
}

export const api = {
  // System & Auth
  health: () => apiFetch<HealthResponse>('/api/health'),
  setupStatus: () => apiFetch<SetupStatus>('/api/setup/status'),
  setupInit: (password: string) =>
    apiFetch<{ token?: string; ok?: boolean }>('/api/setup/init', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  login: (password: string) =>
    apiFetch<{ token?: string; ok?: boolean }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  logout: () =>
    apiFetch<{ ok?: boolean }>('/api/auth/logout', { method: 'POST' }),
  getSettings: () => apiFetch<SettingsMap>('/api/settings'),
  updateSettings: (settings: SettingsMap) =>
    apiFetch<SettingsMap>('/api/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    }),
  pullOllamaModel: (model?: string) =>
    apiFetch<OllamaPullResponse>('/api/ollama/pull', {
      method: 'POST',
      body: JSON.stringify(model ? { model } : {}),
    }),

  // Agents
  listAgents: () => apiFetch<Agent[]>('/api/agents'),
  createAgent: (data: Partial<Agent>) =>
    apiFetch<Agent>('/api/agents', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getAgent: (id: string) => apiFetch<Agent>(`/api/agents/${id}`),
  updateAgent: (id: string, data: Partial<Agent>) =>
    apiFetch<Agent>(`/api/agents/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteAgent: (id: string) =>
    apiFetch<void>(`/api/agents/${id}`, { method: 'DELETE' }),
  exportAgent: (id: string) =>
    apiFetch<AgentExportBundle>(`/api/agents/${id}/export`),
  importAgent: (bundle: AgentExportBundle) =>
    apiFetch<Agent>('/api/agents/import', {
      method: 'POST',
      body: JSON.stringify(bundle),
    }),
  getAgentGrants: (id: string) =>
    apiFetch<AgentToolGrant[]>(`/api/agents/${id}/grants`),
  updateAgentGrants: (id: string, grants: AgentToolGrant[]) =>
    apiFetch<AgentToolGrant[]>(`/api/agents/${id}/grants`, {
      method: 'PUT',
      body: JSON.stringify({ grants }),
    }),
  listAgentSkills: (id: string) =>
    apiFetch<AgentSkill[]>(`/api/agents/${id}/skills`),
  createAgentSkill: (
    id: string,
    data: { name: string; description: string; body: string },
  ) =>
    apiFetch<AgentSkill>(`/api/agents/${id}/skills`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  deleteAgentSkill: (id: string, skillId: string) =>
    apiFetch<void>(`/api/agents/${id}/skills/${skillId}`, {
      method: 'DELETE',
    }),
  listProviderModels: () =>
    apiFetch<ProviderModelsResponse>('/api/providers/models'),
  listCustomProviders: () =>
    apiFetch<CustomProvider[]>('/api/providers/custom'),
  createCustomProvider: (data: {
    name: string;
    kind?: string;
    base_url: string;
    api_key?: string;
    is_local: boolean;
  }) =>
    apiFetch<CustomProvider>('/api/providers/custom', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  deleteCustomProvider: (id: string) =>
    apiFetch<void>(`/api/providers/custom/${id}`, { method: 'DELETE' }),

  // Projects & MCP
  listProjects: () => apiFetch<Project[]>('/api/projects'),
  createProject: (data: Partial<Project>) =>
    apiFetch<Project>('/api/projects', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getProject: (id: string) => apiFetch<Project>(`/api/projects/${id}`),
  updateProject: (id: string, data: Partial<Project>) =>
    apiFetch<Project>(`/api/projects/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteProject: (id: string) =>
    apiFetch<void>(`/api/projects/${id}`, { method: 'DELETE' }),
  syncProjectFiles: (id: string) =>
    apiFetch<{ ok?: boolean; files?: string[]; message?: string }>(
      `/api/projects/${id}/sync-files`,
      { method: 'POST' },
    ),
  syncProjectTasks: (id: string) =>
    apiFetch<TaskSyncReport>(`/api/projects/${id}/sync-tasks`, {
      method: 'POST',
    }),
  listProjectCapabilities: (id: string) =>
    apiFetch<SessionCapability[]>(`/api/projects/${id}/capabilities`),
  createProjectCapability: (
    id: string,
    data: { client_name: string; scopes: string[]; ttl_hours?: number },
  ) =>
    apiFetch<SessionCapability>(`/api/projects/${id}/capabilities`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  revokeCapability: (id: string) =>
    apiFetch<void>(`/api/capabilities/${id}`, { method: 'DELETE' }),
  indexProjectDocs: (id: string) =>
    apiFetch<DocIndexReport>(`/api/projects/${id}/index-docs`, {
      method: 'POST',
    }),
  listProjectDocs: (id: string) =>
    apiFetch<{ docs: ProjectDocItem[] }>(`/api/projects/${id}/docs`),
  searchProjectDocs: (
    id: string,
    data: { query: string; limit?: number; local_only?: boolean },
  ) =>
    apiFetch<{ hits: DocChunkHit[] }>(`/api/projects/${id}/docs/search`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  listProjectSummaries: (id: string) =>
    apiFetch<{ summaries: ProjectSummary[] }>(`/api/projects/${id}/summaries`),
  installProjectMcp: (
    id: string,
    data: { client: McpClientName; capability_token?: string },
  ) =>
    apiFetch<McpInstallResponse>(`/api/projects/${id}/mcp/install`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getProjectTree: (id: string, path?: string) =>
    apiFetch<ProjectTreeResponse>(
      `/api/projects/${id}/tree${path ? `?path=${encodeURIComponent(path)}` : ''}`,
    ),
  getProjectFile: (id: string, path: string) =>
    apiFetch<ProjectFileResponse>(
      `/api/projects/${id}/file?path=${encodeURIComponent(path)}`,
    ),
  getProjectGitDiff: (id: string) =>
    apiFetch<ProjectGitDiffResponse>(`/api/projects/${id}/git-diff`),

  // Chat
  listSessions: () => apiFetch<ChatSession[]>('/api/sessions'),
  createSession: (data: {
    title?: string;
    agent_id: string;
    project_id?: string | null;
  }) =>
    apiFetch<ChatSession>('/api/sessions', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getSession: (id: string) => apiFetch<ChatSession>(`/api/sessions/${id}`),
  updateSession: (
    id: string,
    data: {
      title?: string;
      agent_id?: string;
      project_id?: string | null;
      pinned?: boolean;
      archived?: boolean;
    },
  ) =>
    apiFetch<ChatSession>(`/api/sessions/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteSession: (id: string) =>
    apiFetch<void>(`/api/sessions/${id}`, { method: 'DELETE' }),
  getSessionMessages: (id: string) =>
    apiFetch<ChatMessage[]>(`/api/sessions/${id}/messages`),
  deleteSessionMessage: (
    sessionId: string,
    msgId: string,
    truncateAfter?: boolean,
  ) =>
    apiFetch<void>(
      `/api/sessions/${sessionId}/messages/${msgId}${truncateAfter ? '?truncate_after=1' : ''}`,
      { method: 'DELETE' },
    ),
  chatStream: (
    sessionId: string,
    data: {
      content: string;
      images?: string[];
      files?: AttachedFile[];
      model_override?: string;
    },
    onEvent: (ev: SSEEvent<Record<string, unknown>>) => void,
    signal?: AbortSignal,
  ) => {
    const body: Record<string, unknown> = { content: data.content };
    if (data.images && data.images.length > 0) body.images = data.images;
    if (data.files && data.files.length > 0) body.files = data.files;
    if (data.model_override) body.model_override = data.model_override;
    return streamSSE<Record<string, unknown>>(
      `/api/sessions/${sessionId}/chat`,
      {
        method: 'POST',
        body,
        signal,
      },
      onEvent,
    );
  },
  btwSession: (sessionId: string, question: string) =>
    apiFetch<{ answer: string }>(`/api/sessions/${sessionId}/btw`, {
      method: 'POST',
      body: JSON.stringify({ question }),
    }),
  forkSession: (
    sessionId: string,
    data: { up_to_message_id?: string; title?: string },
  ) =>
    apiFetch<ChatSession & { session?: ChatSession }>(
      `/api/sessions/${sessionId}/fork`,
      {
        method: 'POST',
        body: JSON.stringify(data),
      },
    ),
  exportSession: (sessionId: string) =>
    apiFetch<{ markdown: string }>(`/api/sessions/${sessionId}/export`),
  searchMessages: (query: string) =>
    apiFetch<{ hits: MessageSearchHit[] }>(
      `/api/messages/search?q=${encodeURIComponent(query)}`,
    ),
  getUsage: () => apiFetch<UsageSummary>('/api/usage'),

  // Tasks & Runs
  listTasks: (params?: { status?: string; project_id?: string }) => {
    const q = new URLSearchParams();
    if (params?.status) q.set('status', params.status);
    if (params?.project_id) q.set('project_id', params.project_id);
    const qs = q.toString();
    return apiFetch<Task[]>(`/api/tasks${qs ? `?${qs}` : ''}`);
  },
  createTask: (data: Partial<Task>) =>
    apiFetch<Task>('/api/tasks', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getTask: (id: string) => apiFetch<Task>(`/api/tasks/${id}`),
  updateTask: (id: string, data: Partial<Task>) =>
    apiFetch<Task>(`/api/tasks/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteTask: (id: string) =>
    apiFetch<void>(`/api/tasks/${id}`, { method: 'DELETE' }),
  runTask: (id: string) =>
    apiFetch<TaskRun>(`/api/tasks/${id}/run`, { method: 'POST' }),
  listRuns: (taskId?: string) =>
    apiFetch<TaskRun[]>(
      `/api/runs${taskId ? `?task_id=${encodeURIComponent(taskId)}` : ''}`,
    ),
  getRun: (id: string) => apiFetch<TaskRun>(`/api/runs/${id}`),
  cancelRun: (id: string) =>
    apiFetch<{ ok?: boolean }>(`/api/runs/${id}/cancel`, { method: 'POST' }),

  // Approvals
  listApprovals: (status = 'pending') =>
    apiFetch<ToolApproval[]>(
      `/api/approvals${status ? `?status=${encodeURIComponent(status)}` : ''}`,
    ),
  approveTool: (id: string) =>
    apiFetch<ToolApproval>(`/api/approvals/${id}/approve`, { method: 'POST' }),
  denyTool: (id: string) =>
    apiFetch<ToolApproval>(`/api/approvals/${id}/deny`, { method: 'POST' }),

  // Memory & Handoffs
  listMemories: (params?: { drawer_kind?: string; drawer_key?: string }) => {
    const q = new URLSearchParams();
    if (params?.drawer_kind) q.set('drawer_kind', params.drawer_kind);
    if (params?.drawer_key) q.set('drawer_key', params.drawer_key);
    const qs = q.toString();
    return apiFetch<Memory[]>(`/api/memories${qs ? `?${qs}` : ''}`);
  },
  createMemory: (data: Partial<Memory>) =>
    apiFetch<Memory>('/api/memories', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  searchMemories: (data: {
    query: string;
    drawer_kind?: string;
    drawer_key?: string;
    limit?: number;
  }) =>
    apiFetch<Memory[]>('/api/memories/search', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  updateMemory: (id: string, data: Partial<Memory> & { reason?: string }) =>
    apiFetch<Memory>(`/api/memories/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),
  deleteMemory: (id: string) =>
    apiFetch<void>(`/api/memories/${id}`, { method: 'DELETE' }),
  getMemoryVersions: (id: string) =>
    apiFetch<MemoryVersion[]>(`/api/memories/${id}/versions`),
  getMemoryWhere: (id: string) =>
    apiFetch<Record<string, unknown>>(`/api/memories/${id}/where`),
  listPinnedFacts: () => apiFetch<PinnedFact[]>('/api/pinned-facts'),
  createPinnedFact: (data: {
    scope_kind: 'global' | 'project';
    scope_key?: string;
    content: string;
  }) =>
    apiFetch<PinnedFact>('/api/pinned-facts', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  deletePinnedFact: (id: string) =>
    apiFetch<void>(`/api/pinned-facts/${id}`, { method: 'DELETE' }),
  listProposals: (status = 'pending') =>
    apiFetch<MemoryProposal[]>(
      `/api/proposals${status ? `?status=${encodeURIComponent(status)}` : ''}`,
    ),
  approveProposal: (id: string) =>
    apiFetch<MemoryProposal>(`/api/proposals/${id}/approve`, {
      method: 'POST',
    }),
  rejectProposal: (id: string) =>
    apiFetch<MemoryProposal>(`/api/proposals/${id}/reject`, { method: 'POST' }),
  listHandoffs: (params?: { scope_kind?: string; scope_id?: string }) => {
    const q = new URLSearchParams();
    if (params?.scope_kind) q.set('scope_kind', params.scope_kind);
    if (params?.scope_id) q.set('scope_id', params.scope_id);
    const qs = q.toString();
    return apiFetch<AgentHandoff[]>(`/api/handoffs${qs ? `?${qs}` : ''}`);
  },
  createHandoff: (data: Partial<AgentHandoff>) =>
    apiFetch<AgentHandoff>('/api/handoffs', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  importNotes: (data: {
    drawer_kind: DrawerKind;
    drawer_key: string;
    source: string;
    text: string;
  }) =>
    apiFetch<ImportReport>('/api/memories/import', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  importHistory: (data: {
    drawer_kind: DrawerKind;
    drawer_key: string;
    format: string;
    data: string;
  }) =>
    apiFetch<ImportReport>('/api/memories/import-history', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  listMemoryTrash: () =>
    apiFetch<{ memories: Memory[] }>('/api/memories/trash'),
  restoreMemory: (id: string) =>
    apiFetch<{ ok?: boolean }>(`/api/memories/${id}/restore`, {
      method: 'POST',
    }),
  purgeMemory: (id: string) =>
    apiFetch<void>(`/api/memories/${id}/purge`, { method: 'DELETE' }),
  getMemoryGraph: () => apiFetch<MemoryGraph>('/api/memories/graph'),
  listOpenQuestions: () =>
    apiFetch<{ questions: OpenQuestion[] } | OpenQuestion[]>(
      '/api/memories/questions',
    ),
  createOpenQuestion: (data: { project_id?: string; question: string }) =>
    apiFetch<OpenQuestion | { id: string }>('/api/memories/questions', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  answerOpenQuestion: (id: string, answer: string) =>
    apiFetch<Memory | { memory?: Memory }>(
      `/api/memories/questions/${id}/answer`,
      {
        method: 'POST',
        body: JSON.stringify({ answer }),
      },
    ),

  // Night Summary
  runNightSummary: () =>
    apiFetch<NightReport>('/api/night/run', { method: 'POST' }),
  getNightStatus: () =>
    apiFetch<{ last_report: NightReport | null }>('/api/night/status'),

  // Meetings
  listMeetings: () => apiFetch<Meeting[]>('/api/meetings'),
  createMeeting: (data: {
    title: string;
    topic?: string;
    project_id?: string;
    participant_ids: string[];
  }) =>
    apiFetch<Meeting>('/api/meetings', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getMeeting: (id: string) => apiFetch<Meeting>(`/api/meetings/${id}`),
  deleteMeeting: (id: string) =>
    apiFetch<void>(`/api/meetings/${id}`, { method: 'DELETE' }),
  runMeetingRound: (id: string, prompt: string) =>
    apiFetch<Meeting>(`/api/meetings/${id}/round`, {
      method: 'POST',
      body: JSON.stringify({ prompt }),
    }),
  streamMeetingRound: (
    id: string,
    prompt: string,
    onEvent: (ev: SSEEvent<Record<string, unknown>>) => void,
    signal?: AbortSignal,
  ) =>
    streamSSE<Record<string, unknown>>(
      `/api/meetings/${id}/round`,
      {
        method: 'POST',
        body: { prompt },
        signal,
      },
      onEvent,
    ),
  updateMeetingParticipants: (id: string, participantIds: string[]) =>
    apiFetch<Meeting>(`/api/meetings/${id}/participants`, {
      method: 'PUT',
      body: JSON.stringify({ participant_ids: participantIds }),
    }),
  promoteMeetingDecision: (
    id: string,
    decisionId: string,
    agentId?: string,
  ) =>
    apiFetch<Task>(`/api/meetings/${id}/decisions/${decisionId}/promote`, {
      method: 'POST',
      body: JSON.stringify({ agent_id: agentId || '' }),
    }),

  // Audit, MCP Client, Workflows & Skill Scan
  listAudit: (params?: { category?: string; limit?: number }) => {
    const q = new URLSearchParams();
    if (params?.category) q.set('category', params.category);
    if (params?.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return apiFetch<{ entries: AuditEntry[] }>(
      `/api/audit${qs ? `?${qs}` : ''}`,
    );
  },
  listMcpServers: () =>
    apiFetch<{ servers: McpServerConfig[] } | McpServerConfig[]>(
      '/api/mcp-servers',
    ),
  createMcpServer: (data: McpServerConfig) =>
    apiFetch<McpServerConfig>('/api/mcp-servers', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  deleteMcpServer: (id: string) =>
    apiFetch<void>(`/api/mcp-servers/${id}`, { method: 'DELETE' }),
  listMcpTools: () =>
    apiFetch<{ tools: McpToolInfo[] } | McpToolInfo[]>(
      '/api/mcp-servers/tools',
    ),
  listWorkflows: () =>
    apiFetch<{ workflows: Workflow[] } | Workflow[]>('/api/workflows'),
  createWorkflow: (data: Partial<Workflow>) =>
    apiFetch<Workflow>('/api/workflows', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  deleteWorkflow: (id: string) =>
    apiFetch<void>(`/api/workflows/${id}`, { method: 'DELETE' }),
  runWorkflow: (id: string, input?: Record<string, unknown>) =>
    apiFetch<WorkflowRun>(`/api/workflows/${id}/run`, {
      method: 'POST',
      body: JSON.stringify(input ? { input } : {}),
    }),
  scanLocalSkills: () =>
    apiFetch<{ skills: ScannedSkill[] }>('/api/skills/scan'),
};
