import React, { useEffect, useState } from 'react';
import {
  ScrollText,
  BarChart3,
  Plug,
  Workflow as WorkflowIcon,
  Plus,
  Trash2,
  Play,
  RefreshCw,
  Wrench,
  Loader2,
  ArrowUp,
  ArrowDown,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  AuditEntry,
  McpServerConfig,
  McpToolInfo,
  UsageBreakdownItem,
  UsageSummary,
  Workflow,
  WorkflowEdge,
  WorkflowNode,
  WorkflowRun,
} from '../api/types';
import { useAppStore } from '../stores/appStore';

type AuditTab = 'audit' | 'usage' | 'mcp' | 'workflows';

interface BuilderStep {
  key: string;
  kind: 'prompt' | 'condition' | 'delay';
  agent_id: string;
  prompt: string;
  contains: string;
  duration_ms: number;
}

export const AuditPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const [tab, setTab] = useState<AuditTab>('audit');
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // Audit Log state
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [categoryFilter, setCategoryFilter] = useState('');
  const [searchFilter, setSearchFilter] = useState('');
  const [loadingAudit, setLoadingAudit] = useState(false);

  // Usage state
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [loadingUsage, setLoadingUsage] = useState(false);

  // MCP Servers state
  const [mcpServers, setMcpServers] = useState<McpServerConfig[]>([]);
  const [mcpTools, setMcpTools] = useState<McpToolInfo[]>([]);
  const [loadingMcp, setLoadingMcp] = useState(false);
  const [newServer, setNewServer] = useState({
    name: '',
    command: '',
    argsText: '',
  });

  // Workflows state
  const [workflows, setWorkflows] = useState<Workflow[]>([]);
  const [loadingWorkflows, setLoadingWorkflows] = useState(false);
  const [newWorkflow, setNewWorkflow] = useState({
    name: '',
    description: '',
  });
  const [builderSteps, setBuilderSteps] = useState<BuilderStep[]>([
    {
      key: 'init-1',
      kind: 'prompt',
      agent_id: '',
      prompt: '',
      contains: '',
      duration_ms: 1000,
    },
  ]);
  const [runPromptId, setRunPromptId] = useState<string | null>(null);
  const [runInputJson, setRunInputJson] = useState('');
  const [runningWorkflowId, setRunningWorkflowId] = useState<string | null>(null);
  const [lastRun, setLastRun] = useState<WorkflowRun | null>(null);

  useEffect(() => {
    if (tab === 'audit') loadAudit();
    else if (tab === 'usage') loadUsage();
    else if (tab === 'mcp') loadMcp();
    else if (tab === 'workflows') loadWorkflows();
  }, [tab]);

  useEffect(() => {
    if (agents.length > 0) {
      setBuilderSteps((prev) =>
        prev.map((s) => (s.agent_id ? s : { ...s, agent_id: agents[0].id })),
      );
    }
  }, [agents]);

  const loadAudit = async () => {
    setLoadingAudit(true);
    setErrorMsg(null);
    try {
      const res = await api.listAudit({
        category: categoryFilter.trim() || undefined,
        limit: 100,
      });
      setEntries(Array.isArray(res?.entries) ? res.entries : []);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to load audit log');
    } finally {
      setLoadingAudit(false);
    }
  };

  const loadUsage = async () => {
    setLoadingUsage(true);
    setErrorMsg(null);
    try {
      const res = await api.getUsage();
      setUsage(res ?? {});
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to load usage');
    } finally {
      setLoadingUsage(false);
    }
  };

  const loadMcp = async () => {
    setLoadingMcp(true);
    setErrorMsg(null);
    try {
      const [srvRes, toolsRes] = await Promise.all([
        api.listMcpServers(),
        api.listMcpTools().catch(() => ({ tools: [] })),
      ]);
      const servers = Array.isArray(srvRes) ? srvRes : srvRes?.servers;
      const tools = Array.isArray(toolsRes) ? toolsRes : toolsRes?.tools;
      setMcpServers(Array.isArray(servers) ? servers : []);
      setMcpTools(Array.isArray(tools) ? tools : []);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to load MCP servers');
    } finally {
      setLoadingMcp(false);
    }
  };

  const handleAddMcpServer = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newServer.name.trim() || !newServer.command.trim()) return;
    setErrorMsg(null);
    try {
      const args = newServer.argsText
        .trim()
        .split(/\s+/)
        .filter(Boolean);
      await api.createMcpServer({
        name: newServer.name.trim(),
        command: newServer.command.trim(),
        args,
      });
      setNewServer({ name: '', command: '', argsText: '' });
      await loadMcp();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to add MCP server');
    }
  };

  const handleDeleteMcpServer = async (id: string) => {
    setErrorMsg(null);
    try {
      await api.deleteMcpServer(id);
      await loadMcp();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to remove MCP server');
    }
  };

  const loadWorkflows = async () => {
    setLoadingWorkflows(true);
    setErrorMsg(null);
    try {
      const res = await api.listWorkflows();
      const list = Array.isArray(res) ? res : res?.workflows;
      setWorkflows(Array.isArray(list) ? list : []);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to load workflows');
    } finally {
      setLoadingWorkflows(false);
    }
  };

  const addBuilderStep = () => {
    setBuilderSteps((prev) => [
      ...prev,
      {
        key: `step-${Date.now()}-${prev.length}`,
        kind: 'prompt',
        agent_id: agents[0]?.id || '',
        prompt: '',
        contains: '',
        duration_ms: 1000,
      },
    ]);
  };

  const removeBuilderStep = (idx: number) => {
    setBuilderSteps((prev) => (prev.length <= 1 ? prev : prev.filter((_, i) => i !== idx)));
  };

  const moveBuilderStep = (idx: number, dir: -1 | 1) => {
    setBuilderSteps((prev) => {
      const target = idx + dir;
      if (target < 0 || target >= prev.length) return prev;
      const next = [...prev];
      const [item] = next.splice(idx, 1);
      next.splice(target, 0, item);
      return next;
    });
  };

  const updateBuilderStep = (idx: number, patch: Partial<BuilderStep>) => {
    setBuilderSteps((prev) =>
      prev.map((s, i) => (i === idx ? { ...s, ...patch } : s)),
    );
  };

  const handleCreateWorkflow = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newWorkflow.name.trim() || builderSteps.length === 0) return;
    setErrorMsg(null);
    const nodes: WorkflowNode[] = builderSteps.map((s, idx) => {
      const id = `step-${idx + 1}`;
      if (s.kind === 'condition') {
        const prevId = idx > 0 ? `step-${idx}` : 'input';
        const raw = s.contains.trim();
        const expr =
          raw.includes(' contains ') ||
          raw.includes(' not_contains ') ||
          raw.includes('==')
            ? raw
            : `{{${prevId}.output}} contains ${raw}`;
        return {
          id,
          kind: 'condition',
          name: `Step ${idx + 1}`,
          expr,
          config: { contains: raw },
        };
      }
      if (s.kind === 'delay') {
        const ms = Math.max(0, Number(s.duration_ms) || 0);
        return {
          id,
          kind: 'delay',
          name: `Step ${idx + 1}`,
          delay_ms: ms,
          config: { duration_ms: ms },
        };
      }
      return {
        id,
        kind: 'prompt',
        name: `Step ${idx + 1}`,
        agent_id: s.agent_id || agents[0]?.id || '',
        prompt: s.prompt.trim(),
        config: { prompt: s.prompt.trim() },
      };
    });
    const edges: WorkflowEdge[] = nodes.slice(0, -1).map((n, idx) => ({
      from: n.id,
      to: nodes[idx + 1].id,
    }));

    try {
      await api.createWorkflow({
        name: newWorkflow.name.trim(),
        description: newWorkflow.description.trim(),
        enabled: true,
        nodes,
        edges,
      });
      setNewWorkflow({ name: '', description: '' });
      setBuilderSteps([
        {
          key: `reset-${Date.now()}`,
          kind: 'prompt',
          agent_id: agents[0]?.id || '',
          prompt: '',
          contains: '',
          duration_ms: 1000,
        },
      ]);
      await loadWorkflows();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to create workflow');
    }
  };

  const handleDeleteWorkflow = async (id: string) => {
    setErrorMsg(null);
    try {
      await api.deleteWorkflow(id);
      setWorkflows((prev) => prev.filter((w) => w.id !== id));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to delete workflow');
    }
  };

  const handleRunWorkflow = async (id: string) => {
    if (runningWorkflowId) return;
    let parsedInput: Record<string, unknown> | undefined;
    const raw = runInputJson.trim();
    if (raw) {
      try {
        const val = JSON.parse(raw);
        if (!val || typeof val !== 'object' || Array.isArray(val)) {
          setErrorMsg('Run input must be a JSON object.');
          return;
        }
        parsedInput = val as Record<string, unknown>;
      } catch {
        setErrorMsg('Invalid JSON in workflow run input.');
        return;
      }
    }
    setRunningWorkflowId(id);
    setErrorMsg(null);
    try {
      const run = await api.runWorkflow(id, parsedInput);
      setLastRun(run);
      setRunPromptId(null);
      setRunInputJson('');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Workflow run failed');
    } finally {
      setRunningWorkflowId(null);
    }
  };

  const filteredEntries = entries.filter((entry) => {
    const catOk =
      !categoryFilter.trim() ||
      entry.category.toLowerCase().includes(categoryFilter.trim().toLowerCase());
    const q = searchFilter.trim().toLowerCase();
    const searchOk =
      !q ||
      entry.action.toLowerCase().includes(q) ||
      entry.actor.toLowerCase().includes(q) ||
      entry.target_id.toLowerCase().includes(q) ||
      entry.category.toLowerCase().includes(q);
    return catOk && searchOk;
  });

  const categories = Array.from(new Set(entries.map((e) => e.category))).filter(
    Boolean,
  );

  const usageRows = extractUsageRows(usage);
  const totalInput =
    usage?.total_input_tokens ??
    usage?.input_tokens ??
    usageRows.reduce((acc, r) => acc + r.input_tokens, 0);
  const totalOutput =
    usage?.total_output_tokens ??
    usage?.output_tokens ??
    usageRows.reduce((acc, r) => acc + r.output_tokens, 0);
  const totalTokens = usage?.total_tokens ?? totalInput + totalOutput;

  return (
    <div className="h-full min-h-0 flex flex-col overflow-hidden">
      <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] backdrop-blur-xl bg-white/55 dark:bg-white/[0.02] flex items-center justify-between gap-4">
        <div className="flex items-center gap-1 rounded-xl bg-black/[0.04] dark:bg-white/[0.04] border border-black/[0.05] dark:border-white/[0.06] p-1">
          {(
            [
              { id: 'audit', label: 'Audit Log', icon: ScrollText },
              { id: 'usage', label: 'Usage', icon: BarChart3 },
              { id: 'mcp', label: 'MCP Servers', icon: Plug },
              { id: 'workflows', label: 'Workflows', icon: WorkflowIcon },
            ] as const
          ).map((item) => {
            const Icon = item.icon;
            return (
              <button
                key={item.id}
                onClick={() => setTab(item.id)}
                className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                  tab === item.id
                    ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                    : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                {item.label}
              </button>
            );
          })}
        </div>

        <button
          onClick={() => {
            if (tab === 'audit') loadAudit();
            else if (tab === 'usage') loadUsage();
            else if (tab === 'mcp') loadMcp();
            else loadWorkflows();
          }}
          className="h-9 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium text-zinc-600 dark:text-zinc-300 transition-all duration-150 active:scale-[0.98] cursor-pointer"
        >
          <RefreshCw className="w-3.5 h-3.5" />
          Refresh
        </button>
      </header>

      {errorMsg && (
        <div className="mx-6 mt-4 rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-2.5 text-xs text-rose-500">
          {errorMsg}
        </div>
      )}

      <div className="flex-1 min-h-0 overflow-y-auto p-6">
        {tab === 'audit' && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center gap-2">
              <select
                value={categoryFilter}
                onChange={(e) => setCategoryFilter(e.target.value)}
                className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              >
                <option value="">All categories</option>
                {categories.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
              <input
                value={searchFilter}
                onChange={(e) => setSearchFilter(e.target.value)}
                placeholder="Filter by action, actor, or target…"
                className="flex-1 min-w-56 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              />
            </div>

            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] overflow-hidden">
              <table className="w-full text-xs">
                <thead className="bg-black/[0.03] dark:bg-white/[0.03] text-zinc-500 border-b border-black/[0.06] dark:border-white/[0.06]">
                  <tr>
                    <th className="text-left px-4 py-2.5 font-medium">Time</th>
                    <th className="text-left px-4 py-2.5 font-medium">Category</th>
                    <th className="text-left px-4 py-2.5 font-medium">Action</th>
                    <th className="text-left px-4 py-2.5 font-medium">Actor</th>
                    <th className="text-left px-4 py-2.5 font-medium">Target</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-black/[0.06] dark:divide-white/[0.06]">
                  {loadingAudit ? (
                    <tr>
                      <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                        Loading audit entries…
                      </td>
                    </tr>
                  ) : filteredEntries.length === 0 ? (
                    <tr>
                      <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                        No audit entries found.
                      </td>
                    </tr>
                  ) : (
                    filteredEntries.map((entry) => (
                      <tr
                        key={entry.id}
                        className="transition-all duration-150 hover:bg-black/[0.02] dark:hover:bg-white/[0.02]"
                      >
                        <td className="px-4 py-2.5 text-zinc-400 whitespace-nowrap">
                          {new Date(entry.created_at).toLocaleString()}
                        </td>
                        <td className="px-4 py-2.5">
                          <span className="px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-800 dark:text-zinc-200 text-[10px] font-semibold uppercase">
                            {entry.category}
                          </span>
                        </td>
                        <td className="px-4 py-2.5 font-mono text-zinc-800 dark:text-zinc-200">
                          {entry.action}
                        </td>
                        <td className="px-4 py-2.5 text-zinc-600 dark:text-zinc-400">
                          {entry.actor}
                        </td>
                        <td className="px-4 py-2.5 font-mono text-zinc-500">
                          {entry.target_id || '—'}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {tab === 'usage' && (
          <div className="space-y-6 max-w-4xl">
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-4">
                <div className="text-xs text-zinc-500">Total Tokens</div>
                <div className="text-2xl font-semibold mt-1 font-mono">
                  {loadingUsage ? '…' : totalTokens.toLocaleString()}
                </div>
              </div>
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-4">
                <div className="text-xs text-zinc-500">Input Tokens</div>
                <div className="text-2xl font-semibold mt-1 font-mono text-zinc-900 dark:text-white">
                  {loadingUsage ? '…' : totalInput.toLocaleString()}
                </div>
              </div>
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-4">
                <div className="text-xs text-zinc-500">Output Tokens</div>
                <div className="text-2xl font-semibold mt-1 font-mono text-emerald-500">
                  {loadingUsage ? '…' : totalOutput.toLocaleString()}
                </div>
              </div>
            </div>

            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] overflow-hidden">
              <table className="w-full text-xs">
                <thead className="bg-black/[0.03] dark:bg-white/[0.03] text-zinc-500 border-b border-black/[0.06] dark:border-white/[0.06]">
                  <tr>
                    <th className="text-left px-4 py-2.5 font-medium">Provider</th>
                    <th className="text-left px-4 py-2.5 font-medium">Model</th>
                    <th className="text-right px-4 py-2.5 font-medium">Input</th>
                    <th className="text-right px-4 py-2.5 font-medium">Output</th>
                    <th className="text-right px-4 py-2.5 font-medium">Total</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-black/[0.06] dark:divide-white/[0.06]">
                  {usageRows.length === 0 ? (
                    <tr>
                      <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                        No usage records yet.
                      </td>
                    </tr>
                  ) : (
                    usageRows.map((row, idx) => (
                      <tr
                        key={`${row.provider}-${row.model}-${idx}`}
                        className="transition-all duration-150 hover:bg-black/[0.02] dark:hover:bg-white/[0.02]"
                      >
                        <td className="px-4 py-2.5 font-medium">{row.provider}</td>
                        <td className="px-4 py-2.5 font-mono text-zinc-500">
                          {row.model}
                        </td>
                        <td className="px-4 py-2.5 text-right font-mono">
                          {row.input_tokens.toLocaleString()}
                        </td>
                        <td className="px-4 py-2.5 text-right font-mono">
                          {row.output_tokens.toLocaleString()}
                        </td>
                        <td className="px-4 py-2.5 text-right font-mono font-semibold">
                          {row.total_tokens.toLocaleString()}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )}

        {tab === 'mcp' && (
          <div className="space-y-6 max-w-4xl">
            <form
              onSubmit={handleAddMcpServer}
              className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3"
            >
              <h3 className="text-xs font-semibold">Connect External MCP Server</h3>
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
                <input
                  required
                  value={newServer.name}
                  onChange={(e) =>
                    setNewServer({ ...newServer, name: e.target.value })
                  }
                  placeholder="Server name (e.g. filesystem)"
                  className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                />
                <input
                  required
                  value={newServer.command}
                  onChange={(e) =>
                    setNewServer({ ...newServer, command: e.target.value })
                  }
                  placeholder="Command (e.g. npx)"
                  className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                />
                <input
                  value={newServer.argsText}
                  onChange={(e) =>
                    setNewServer({ ...newServer, argsText: e.target.value })
                  }
                  placeholder="Args (space-separated)"
                  className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                />
              </div>
              <button
                type="submit"
                className="h-9 inline-flex items-center gap-1.5 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" />
                Add MCP Server
              </button>
            </form>

            <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
                <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                  Configured Servers ({mcpServers.length})
                </h3>
                {loadingMcp ? (
                  <p className="text-xs text-zinc-500">Loading…</p>
                ) : mcpServers.length === 0 ? (
                  <p className="text-xs text-zinc-500">No MCP servers configured.</p>
                ) : (
                  <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06]">
                    {mcpServers.map((srv) => {
                      const serverKey = srv.id || srv.name;
                      return (
                        <div
                          key={serverKey}
                          className="flex items-center justify-between gap-2 py-2.5 text-xs"
                        >
                          <div className="min-w-0">
                            <div className="font-medium">{srv.name}</div>
                            <div className="text-[11px] font-mono text-zinc-500 truncate">
                              {srv.command} {(srv.args || []).join(' ')}
                            </div>
                          </div>
                          <button
                            onClick={() => handleDeleteMcpServer(serverKey)}
                            className="p-1 text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                            title="Disconnect & remove"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>

              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
                <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                  Discovered Tools ({mcpTools.length})
                </h3>
                {mcpTools.length === 0 ? (
                  <p className="text-xs text-zinc-500">No external tools discovered.</p>
                ) : (
                  <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06] max-h-80 overflow-y-auto">
                    {mcpTools.map((t) => (
                      <div
                        key={t.full_name}
                        className="py-2.5 text-xs space-y-0.5"
                      >
                        <div className="flex items-center gap-2">
                          <Wrench className="w-3 h-3 text-zinc-600 dark:text-zinc-300" />
                          <span className="font-mono font-medium">{t.full_name}</span>
                          <span className="text-[10px] text-zinc-400">
                            ({t.server_name})
                          </span>
                        </div>
                        {t.description && (
                          <p className="text-[11px] text-zinc-500">{t.description}</p>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {tab === 'workflows' && (
          <div className="space-y-6 max-w-4xl">
            <form
              onSubmit={handleCreateWorkflow}
              className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-4"
            >
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold">Workflow Builder</h3>
                <span className="text-[11px] font-mono text-zinc-400">
                  {builderSteps.length}{' '}
                  {builderSteps.length === 1 ? 'step' : 'steps'}
                </span>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <input
                  required
                  value={newWorkflow.name}
                  onChange={(e) =>
                    setNewWorkflow({ ...newWorkflow, name: e.target.value })
                  }
                  placeholder="Workflow name"
                  className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                />
                <input
                  value={newWorkflow.description}
                  onChange={(e) =>
                    setNewWorkflow({ ...newWorkflow, description: e.target.value })
                  }
                  placeholder="Description (optional)"
                  className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                />
              </div>

              <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-b border-black/[0.06] dark:border-white/[0.06]">
                {builderSteps.map((step, idx) => (
                  <div key={step.key} className="py-3 space-y-2.5">
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-black/[0.06] dark:bg-white/[0.1] text-zinc-600 dark:text-zinc-300">
                          step-{idx + 1}
                        </span>
                        <select
                          value={step.kind}
                          onChange={(e) =>
                            updateBuilderStep(idx, {
                              kind: e.target.value as BuilderStep['kind'],
                            })
                          }
                          className="h-7 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2 text-xs focus:outline-none"
                        >
                          <option value="prompt">Prompt</option>
                          <option value="condition">Condition</option>
                          <option value="delay">Delay</option>
                        </select>
                        {step.kind === 'prompt' && (
                          <select
                            value={step.agent_id}
                            onChange={(e) =>
                              updateBuilderStep(idx, { agent_id: e.target.value })
                            }
                            className="h-7 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2 text-xs focus:outline-none"
                          >
                            {agents.length === 0 && (
                              <option value="">Default Agent</option>
                            )}
                            {agents.map((a) => (
                              <option key={a.id} value={a.id}>
                                {a.name}
                              </option>
                            ))}
                          </select>
                        )}
                      </div>
                      <div className="flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => moveBuilderStep(idx, -1)}
                          disabled={idx === 0}
                          title="Move up"
                          className="h-7 w-7 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white disabled:opacity-30 cursor-pointer"
                        >
                          <ArrowUp className="w-3.5 h-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => moveBuilderStep(idx, 1)}
                          disabled={idx === builderSteps.length - 1}
                          title="Move down"
                          className="h-7 w-7 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white disabled:opacity-30 cursor-pointer"
                        >
                          <ArrowDown className="w-3.5 h-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => removeBuilderStep(idx)}
                          disabled={builderSteps.length <= 1}
                          title="Remove step"
                          className="h-7 w-7 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-rose-500 disabled:opacity-30 cursor-pointer"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>

                    {step.kind === 'prompt' && (
                      <textarea
                        required
                        rows={2}
                        value={step.prompt}
                        onChange={(e) =>
                          updateBuilderStep(idx, { prompt: e.target.value })
                        }
                        placeholder="Prompt text (supports {{input.key}} and {{step-1.output}})…"
                        className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    )}
                    {step.kind === 'condition' && (
                      <input
                        required
                        value={step.contains}
                        onChange={(e) =>
                          updateBuilderStep(idx, { contains: e.target.value })
                        }
                        placeholder="Contains substring (or full expression like {{step-1.output}} contains ok)"
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    )}
                    {step.kind === 'delay' && (
                      <div className="flex items-center gap-2">
                        <input
                          required
                          type="number"
                          min={0}
                          value={step.duration_ms}
                          onChange={(e) =>
                            updateBuilderStep(idx, {
                              duration_ms: Number(e.target.value),
                            })
                          }
                          className="w-40 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                        />
                        <span className="text-xs text-zinc-500">ms</span>
                      </div>
                    )}
                  </div>
                ))}
              </div>

              <div className="flex items-center justify-between gap-2">
                <button
                  type="button"
                  onClick={addBuilderStep}
                  className="h-9 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" />
                  Add Step
                </button>
                <button
                  type="submit"
                  className="h-9 inline-flex items-center gap-1.5 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" />
                  Create Workflow
                </button>
              </div>
            </form>

            {lastRun && (
              <div className="rounded-2xl backdrop-blur-xl border border-black/[0.08] dark:border-white/[0.1] bg-black/[0.03] dark:bg-white/[0.04] p-4 space-y-2 text-xs">
                <div className="flex items-center justify-between">
                  <span className="font-semibold text-zinc-900 dark:text-white">
                    Last Run ({lastRun.status})
                  </span>
                  <span className="text-[11px] text-zinc-400">
                    {lastRun.finished_at
                      ? new Date(lastRun.finished_at).toLocaleString()
                      : ''}
                  </span>
                </div>
                {lastRun.error && (
                  <p className="text-rose-500 font-mono">{lastRun.error}</p>
                )}
                {lastRun.outputs && Object.keys(lastRun.outputs).length > 0 && (
                  <pre className="text-[11px] font-mono bg-zinc-950/90 text-zinc-200 p-3 rounded-xl overflow-x-auto">
                    {JSON.stringify(lastRun.outputs, null, 2)}
                  </pre>
                )}
              </div>
            )}

            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
              {loadingWorkflows ? (
                <p className="p-5 text-xs text-zinc-500">Loading workflows…</p>
              ) : workflows.length === 0 ? (
                <p className="p-5 text-xs text-zinc-500">No workflows defined yet.</p>
              ) : (
                workflows.map((wf) => (
                  <div
                    key={wf.id}
                    className="p-4 space-y-2.5 transition-all duration-150 hover:bg-black/[0.015] dark:hover:bg-white/[0.02]"
                  >
                    <div className="flex items-center justify-between gap-4">
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="text-sm font-medium">{wf.name}</span>
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500">
                            {wf.nodes?.length ?? 0} nodes
                          </span>
                        </div>
                        {wf.description && (
                          <p className="text-xs text-zinc-500">{wf.description}</p>
                        )}
                      </div>
                      <div className="flex items-center gap-2 shrink-0">
                        <button
                          onClick={() => {
                            if (runPromptId === wf.id) {
                              setRunPromptId(null);
                              setRunInputJson('');
                            } else {
                              setRunPromptId(wf.id);
                              setRunInputJson('');
                            }
                          }}
                          disabled={runningWorkflowId === wf.id}
                          className="h-8 inline-flex items-center gap-1 px-3 rounded-lg bg-emerald-600/90 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                        >
                          {runningWorkflowId === wf.id ? (
                            <Loader2 className="w-3.5 h-3.5 animate-spin" />
                          ) : (
                            <Play className="w-3.5 h-3.5" />
                          )}
                          Run
                        </button>
                        <button
                          onClick={() => handleDeleteWorkflow(wf.id)}
                          className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                          title="Delete workflow"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>

                    {runPromptId === wf.id && (
                      <div className="flex items-center gap-2 pt-1">
                        <input
                          value={runInputJson}
                          onChange={(e) => setRunInputJson(e.target.value)}
                          placeholder='Optional JSON input, e.g. {"topic":"auth"}'
                          className="flex-1 h-8 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                        />
                        <button
                          type="button"
                          onClick={() => handleRunWorkflow(wf.id)}
                          disabled={runningWorkflowId === wf.id}
                          className="h-8 px-3 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-medium cursor-pointer"
                        >
                          Execute
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            setRunPromptId(null);
                            setRunInputJson('');
                          }}
                          className="h-8 px-2.5 rounded-lg border border-black/[0.08] dark:border-white/[0.1] text-xs text-zinc-500 hover:text-zinc-900 dark:hover:text-white cursor-pointer"
                        >
                          Cancel
                        </button>
                      </div>
                    )}
                  </div>
                ))
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
};

function extractUsageRows(usage: UsageSummary | null): UsageBreakdownItem[] {
  if (!usage) return [];
  if (Array.isArray(usage.items)) return usage.items;
  if (Array.isArray(usage.by_model)) return usage.by_model;
  if (usage.by_model && typeof usage.by_model === 'object') {
    return Object.entries(usage.by_model).map(([key, val]) => {
      const [provider, ...rest] = key.split('/');
      return {
        provider: rest.length > 0 ? provider : 'default',
        model: rest.length > 0 ? rest.join('/') : key,
        input_tokens: val.input_tokens ?? 0,
        output_tokens: val.output_tokens ?? 0,
        total_tokens: val.total_tokens ?? (val.input_tokens ?? 0) + (val.output_tokens ?? 0),
        requests: val.requests,
      };
    });
  }
  if (usage.by_provider && typeof usage.by_provider === 'object') {
    return Object.entries(usage.by_provider).map(([provider, val]) => ({
      provider,
      model: 'all',
      input_tokens: val.input_tokens ?? 0,
      output_tokens: val.output_tokens ?? 0,
      total_tokens: val.total_tokens ?? (val.input_tokens ?? 0) + (val.output_tokens ?? 0),
      requests: val.requests,
    }));
  }
  return [];
}
