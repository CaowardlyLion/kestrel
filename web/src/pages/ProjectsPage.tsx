import React, { useEffect, useState } from 'react';
import {
  Plus,
  FolderGit2,
  RefreshCw,
  KeyRound,
  Copy,
  Check,
  Trash2,
  X,
  FileText,
  Plug,
  CalendarClock,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  DocIndexReport,
  McpClientName,
  Project,
  ProjectDocItem,
  ProjectSummary,
  SessionCapability,
} from '../api/types';
import { useAppStore } from '../stores/appStore';

export const ProjectsPage: React.FC = () => {
  const projects = useAppStore((s) => s.projects);
  const refreshGlobalData = useAppStore((s) => s.refreshGlobalData);

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [capabilities, setCapabilities] = useState<SessionCapability[]>([]);
  const [createOpen, setCreateOpen] = useState(false);

  // Mint token state
  const [clientName, setClientName] = useState('claude-code');
  const [scopesInput, setScopesInput] = useState('memory:read,memory:propose,handoff:write');
  const [mintedToken, setMintedToken] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [syncMsg, setSyncMsg] = useState<string | null>(null);

  // Docs indexing state
  const [docs, setDocs] = useState<ProjectDocItem[]>([]);
  const [indexingDocs, setIndexingDocs] = useState(false);
  const [docReport, setDocReport] = useState<DocIndexReport | null>(null);
  const [docError, setDocError] = useState<string | null>(null);

  // Summaries state
  const [summaries, setSummaries] = useState<ProjectSummary[]>([]);
  const [summariesLoading, setSummariesLoading] = useState(false);
  const [summariesError, setSummariesError] = useState<string | null>(null);

  // MCP auto-install state
  const [installingClient, setInstallingClient] = useState<McpClientName | null>(null);
  const [installResult, setInstallResult] = useState<{
    client: McpClientName;
    configPath: string;
  } | null>(null);
  const [installError, setInstallError] = useState<string | null>(null);

  useEffect(() => {
    if (!selectedId && projects.length > 0) {
      setSelectedId(projects[0].id);
    }
  }, [projects, selectedId]);

  useEffect(() => {
    if (selectedId) {
      loadCapabilities(selectedId);
      loadProjectDocs(selectedId);
      loadProjectSummaries(selectedId);
      setMintedToken(null);
      setSyncMsg(null);
      setDocReport(null);
      setDocError(null);
      setInstallResult(null);
      setInstallError(null);
    }
  }, [selectedId]);

  const loadCapabilities = async (projectId: string) => {
    try {
      const list = await api.listProjectCapabilities(projectId);
      setCapabilities(Array.isArray(list) ? list : []);
    } catch {
      setCapabilities([]);
    }
  };

  const loadProjectDocs = async (projectId: string) => {
    try {
      const res = await api.listProjectDocs(projectId);
      setDocs(Array.isArray(res?.docs) ? res.docs : []);
    } catch {
      setDocs([]);
    }
  };

  const loadProjectSummaries = async (projectId: string) => {
    setSummariesLoading(true);
    setSummariesError(null);
    try {
      const res = await api.listProjectSummaries(projectId);
      setSummaries(Array.isArray(res?.summaries) ? res.summaries : []);
    } catch (err) {
      setSummaries([]);
      setSummariesError(
        err instanceof Error ? err.message : 'Failed to load project summaries',
      );
    } finally {
      setSummariesLoading(false);
    }
  };

  const selectedProject = projects.find((p) => p.id === selectedId) || null;

  const handleSyncFiles = async () => {
    if (!selectedProject) return;
    setSyncMsg(null);
    try {
      const res = await api.syncProjectFiles(selectedProject.id);
      setSyncMsg(res?.message || 'Synced AGENTS.md & project context.');
    } catch (err) {
      setSyncMsg(err instanceof Error ? err.message : 'Sync failed');
    }
  };

  const handleIndexDocs = async () => {
    if (!selectedProject || indexingDocs) return;
    setIndexingDocs(true);
    setDocError(null);
    try {
      const report = await api.indexProjectDocs(selectedProject.id);
      setDocReport(report);
      await loadProjectDocs(selectedProject.id);
    } catch (err) {
      setDocError(err instanceof Error ? err.message : 'Failed to index docs');
    } finally {
      setIndexingDocs(false);
    }
  };

  const handleInstallMcp = async (client: McpClientName) => {
    if (!selectedProject || installingClient) return;
    setInstallingClient(client);
    setInstallError(null);
    try {
      const res = await api.installProjectMcp(selectedProject.id, {
        client,
        capability_token: mintedToken || undefined,
      });
      setInstallResult({ client, configPath: res.config_path });
      if (res.token && !mintedToken) {
        setMintedToken(res.token);
        loadCapabilities(selectedProject.id);
      }
    } catch (err) {
      setInstallError(
        err instanceof Error ? err.message : `Failed to install ${client} MCP`,
      );
    } finally {
      setInstallingClient(null);
    }
  };

  const handleMintCapability = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedProject) return;
    try {
      const scopes = scopesInput
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const created = await api.createProjectCapability(selectedProject.id, {
        client_name: clientName.trim() || 'coding-app',
        scopes,
        ttl_hours: 24,
      });
      if (created.token) {
        setMintedToken(created.token);
      }
      loadCapabilities(selectedProject.id);
    } catch {
      // ignore
    }
  };

  const handleRevoke = async (capId: string) => {
    if (!selectedProject) return;
    try {
      await api.revokeCapability(capId);
      loadCapabilities(selectedProject.id);
    } catch {
      // ignore
    }
  };

  const handleDeleteProject = async (id: string) => {
    try {
      await api.deleteProject(id);
      if (selectedId === id) setSelectedId(null);
      await refreshGlobalData();
    } catch {
      // ignore
    }
  };

  const copyText = (key: string, text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(null), 1800);
  };

  const mcpSnippet = selectedProject
    ? JSON.stringify(
        {
          mcpServers: {
            kestrel: {
              url: `${window.location.origin}/mcp`,
              headers: {
                Authorization: `Bearer ${mintedToken || '<YOUR_CAPABILITY_TOKEN>'}`,
                'X-Kestrel-Project': selectedProject.slug || selectedProject.id,
              },
            },
          },
        },
        null,
        2,
      )
    : '';

  return (
    <div className="h-full min-h-0 flex overflow-hidden">
      {/* Left Project List */}
      <aside className="w-64 shrink-0 border-r border-black/[0.06] dark:border-white/[0.06] bg-white/40 dark:bg-white/[0.02] backdrop-blur-xl flex flex-col min-h-0">
        <div className="p-3 border-b border-black/[0.06] dark:border-white/[0.06]">
          <button
            onClick={() => setCreateOpen(true)}
            className="w-full h-9 flex items-center justify-center gap-1.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium px-3 transition-all duration-150 active:scale-[0.98] cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Project
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto p-2 space-y-1">
          {projects.map((p) => (
            <div
              key={p.id}
              onClick={() => setSelectedId(p.id)}
              className={`group flex items-center justify-between px-3 py-2.5 rounded-xl text-xs cursor-pointer transition-all duration-150 ${
                p.id === selectedId
                  ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white font-medium'
                  : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05]'
              }`}
            >
              <div className="min-w-0">
                <div className="flex items-center gap-1.5 truncate">
                  <FolderGit2 className="w-3.5 h-3.5 shrink-0" />
                  {p.name}
                </div>
                <div className="text-[10px] font-mono text-zinc-400 truncate mt-0.5">
                  {p.root_path || 'No root path'}
                </div>
              </div>
              <button
                onClick={(e) => {
                  e.stopPropagation();
                  handleDeleteProject(p.id);
                }}
                className="opacity-0 group-hover:opacity-100 p-1 hover:text-rose-500 transition-all duration-150 cursor-pointer"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      </aside>

      {/* Right Project Details */}
      <div className="flex-1 min-w-0 min-h-0 overflow-y-auto p-6">
        {!selectedProject ? (
          <div className="h-full flex items-center justify-center text-xs text-zinc-500">
            Select or create a project.
          </div>
        ) : (
          <div className="max-w-3xl space-y-6">
            <div className="flex items-start justify-between gap-4">
              <div>
                <h1 className="text-base font-semibold tracking-tight">
                  {selectedProject.name}
                </h1>
                <p className="text-xs font-mono text-zinc-500 mt-0.5">
                  {selectedProject.root_path || 'No root_path configured'}
                </p>
                <div className="flex items-center gap-2 mt-2">
                  {Boolean(selectedProject.sync_files) && (
                    <span className="text-[10px] px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-700 dark:text-zinc-200">
                      sync_files
                    </span>
                  )}
                  {Boolean(selectedProject.local_only) && (
                    <span className="text-[10px] px-2 py-0.5 rounded-md bg-amber-500/15 text-amber-500">
                      local_only
                    </span>
                  )}
                </div>
              </div>

              <div className="flex items-center gap-2 shrink-0">
                <button
                  onClick={handleIndexDocs}
                  disabled={indexingDocs}
                  className="h-9 flex items-center gap-1.5 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                >
                  <FileText className="w-3.5 h-3.5" />
                  {indexingDocs ? 'Indexing…' : 'Index Docs'}
                </button>
                <button
                  onClick={handleSyncFiles}
                  className="h-9 flex items-center gap-1.5 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                >
                  <RefreshCw className="w-3.5 h-3.5" />
                  Sync AGENTS.md
                </button>
              </div>
            </div>

            {syncMsg && (
              <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3.5 py-2.5 text-xs text-emerald-500">
                {syncMsg}
              </div>
            )}

            {/* Indexed Docs */}
            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-xs font-semibold flex items-center gap-1.5">
                  <FileText className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                  Indexed Docs
                  <span className="ml-1 px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] text-[10px] font-mono text-zinc-500">
                    {docs.length} {docs.length === 1 ? 'file' : 'files'}
                  </span>
                </h2>
                <button
                  onClick={handleIndexDocs}
                  disabled={indexingDocs}
                  className="text-xs text-zinc-600 dark:text-zinc-300 hover:text-zinc-950 dark:hover:text-white hover:underline cursor-pointer disabled:opacity-40 transition-all duration-150"
                >
                  {indexingDocs ? 'Indexing…' : 'Re-index'}
                </button>
              </div>

              {docError && (
                <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
                  {docError}
                </div>
              )}

              {docReport && (
                <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-500">
                  Scanned {docReport.FilesScanned} · Indexed {docReport.FilesIndexed} · Chunks {docReport.ChunksStored} · Skipped {docReport.FilesSkipped} · Removed {docReport.FilesRemoved}
                </div>
              )}

              {docs.length === 0 ? (
                <p className="text-xs text-zinc-500">
                  No documentation files indexed yet. Click "Index Docs" to scan Markdown, text, JSON, YAML, and CSV files.
                </p>
              ) : (
                <div className="max-h-48 overflow-y-auto divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06]">
                  {docs.map((d) => (
                    <div
                      key={d.rel_path}
                      className="flex items-center justify-between py-2 text-xs"
                    >
                      <span className="font-mono truncate text-zinc-700 dark:text-zinc-300">
                        {d.rel_path}
                      </span>
                      <span className="text-[11px] text-zinc-400 shrink-0 ml-2">
                        {d.chunk_count} {d.chunk_count === 1 ? 'chunk' : 'chunks'}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>

            {/* Recent Summaries */}
            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-xs font-semibold flex items-center gap-1.5">
                  <CalendarClock className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                  Recent Summaries
                  <span className="ml-1 px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] text-[10px] font-mono text-zinc-500">
                    {summaries.length}
                  </span>
                </h2>
                <button
                  onClick={() => loadProjectSummaries(selectedProject.id)}
                  disabled={summariesLoading}
                  className="text-xs text-zinc-600 dark:text-zinc-300 hover:text-zinc-950 dark:hover:text-white hover:underline cursor-pointer disabled:opacity-40 transition-all duration-150"
                >
                  {summariesLoading ? 'Loading…' : 'Refresh'}
                </button>
              </div>

              {summariesError && (
                <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
                  {summariesError}
                </div>
              )}

              {summariesLoading && summaries.length === 0 ? (
                <p className="text-xs text-zinc-500">Loading summaries…</p>
              ) : summaries.length === 0 ? (
                <p className="text-xs text-zinc-500">
                  No daily night summaries recorded for this project yet.
                </p>
              ) : (
                <div className="max-h-64 overflow-y-auto divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06]">
                  {summaries.map((s) => {
                    const text = s.summary ?? s.summary_text ?? s.content ?? '';
                    return (
                      <div key={s.id} className="py-3 space-y-1.5 text-xs">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-[10px] uppercase tracking-wider font-medium px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] text-zinc-600 dark:text-zinc-300">
                            {s.kind || 'daily'}
                          </span>
                          <span className="text-[11px] font-mono text-zinc-400">
                            {s.summary_date ||
                              new Date(s.created_at).toLocaleString()}
                          </span>
                        </div>
                        <p className="text-zinc-700 dark:text-zinc-300 whitespace-pre-wrap leading-relaxed">
                          {text}
                        </p>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {/* Mint Capability Token */}
            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
              <h2 className="text-xs font-semibold flex items-center gap-1.5">
                <KeyRound className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                Session Capability Tokens
              </h2>

              <form onSubmit={handleMintCapability} className="flex gap-2">
                <input
                  value={clientName}
                  onChange={(e) => setClientName(e.target.value)}
                  placeholder="Client (e.g. claude-code, cursor)"
                  className="w-40 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                />
                <input
                  value={scopesInput}
                  onChange={(e) => setScopesInput(e.target.value)}
                  placeholder="Comma-separated scopes"
                  className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                />
                <button
                  type="submit"
                  className="h-9 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                >
                  Mint Token
                </button>
              </form>

              {mintedToken && (
                <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3 space-y-1">
                  <div className="text-[11px] font-medium text-emerald-500">
                    New Capability Token (copy now):
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <code className="text-xs font-mono break-all text-zinc-800 dark:text-zinc-200">
                      {mintedToken}
                    </code>
                    <button
                      onClick={() => copyText('token', mintedToken)}
                      className="h-8 w-8 inline-flex items-center justify-center rounded-lg bg-zinc-900 text-zinc-200 cursor-pointer shrink-0"
                    >
                      {copiedKey === 'token' ? (
                        <Check className="w-3.5 h-3.5 text-emerald-400" />
                      ) : (
                        <Copy className="w-3.5 h-3.5" />
                      )}
                    </button>
                  </div>
                </div>
              )}

              {capabilities.length > 0 && (
                <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06] pt-1">
                  {capabilities.map((c) => (
                    <div
                      key={c.id}
                      className="flex items-center justify-between py-2.5 text-xs"
                    >
                      <div>
                        <span className="font-medium">{c.client_name}</span>
                        <span className="text-zinc-400 ml-2 text-[11px]">
                          expires {new Date(c.expires_at).toLocaleString()}
                        </span>
                      </div>
                      {c.revoked_at ? (
                        <span className="text-[10px] text-rose-500 uppercase">
                          revoked
                        </span>
                      ) : (
                        <button
                          onClick={() => handleRevoke(c.id)}
                          className="text-xs text-rose-500 hover:underline cursor-pointer"
                        >
                          Revoke
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>

            {/* Auto-Install MCP & Config */}
            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
              <div className="flex items-center justify-between flex-wrap gap-2">
                <h2 className="text-xs font-semibold flex items-center gap-1.5">
                  <Plug className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                  Auto-Install MCP
                </h2>
                <div className="flex items-center gap-1.5">
                  {(
                    [
                      { id: 'claude-code', label: 'Claude Code' },
                      { id: 'cursor', label: 'Cursor' },
                      { id: 'antigravity', label: 'Antigravity' },
                    ] as { id: McpClientName; label: string }[]
                  ).map((c) => (
                    <button
                      key={c.id}
                      onClick={() => handleInstallMcp(c.id)}
                      disabled={installingClient !== null}
                      className="h-8 px-3 rounded-lg bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                    >
                      {installingClient === c.id ? 'Installing…' : c.label}
                    </button>
                  ))}
                </div>
              </div>

              {installError && (
                <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
                  {installError}
                </div>
              )}

              {installResult && (
                <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-500">
                  Installed {installResult.client} MCP config at{' '}
                  <code className="font-mono underline">
                    {installResult.configPath}
                  </code>
                </div>
              )}

              <div className="flex items-center justify-between pt-1">
                <span className="text-[11px] text-zinc-500">
                  Manual MCP JSON snippet
                </span>
                <button
                  onClick={() => copyText('mcp', mcpSnippet)}
                  className="h-8 flex items-center gap-1 px-2.5 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs transition-all duration-150 cursor-pointer"
                >
                  {copiedKey === 'mcp' ? (
                    <>
                      <Check className="w-3 h-3 text-emerald-500" />
                      Copied
                    </>
                  ) : (
                    <>
                      <Copy className="w-3 h-3" />
                      Copy JSON
                    </>
                  )}
                </button>
              </div>
              <pre className="font-mono text-xs bg-zinc-950/90 text-zinc-200 p-3.5 rounded-xl border border-white/[0.06] overflow-x-auto">
                {mcpSnippet}
              </pre>
            </div>
          </div>
        )}
      </div>

      {createOpen && (
        <CreateProjectModal
          onClose={() => setCreateOpen(false)}
          onCreated={async (p) => {
            setCreateOpen(false);
            await refreshGlobalData();
            setSelectedId(p.id);
          }}
        />
      )}
    </div>
  );
};

const CreateProjectModal: React.FC<{
  onClose: () => void;
  onCreated: (p: Project) => void;
}> = ({ onClose, onCreated }) => {
  const [name, setName] = useState('');
  const [rootPath, setRootPath] = useState('');
  const [description, setDescription] = useState('');
  const [syncFiles, setSyncFiles] = useState(true);
  const [localOnly, setLocalOnly] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    const created = await api.createProject({
      name: name.trim(),
      root_path: rootPath.trim(),
      description: description.trim(),
      sync_files: syncFiles,
      local_only: localOnly,
    });
    onCreated(created);
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-6 space-y-4 shadow-2xl transition-all duration-150"
      >
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">Create Project</h2>
          <button
            type="button"
            onClick={onClose}
            className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <input
          required
          placeholder="Project name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
        />
        <input
          placeholder="Root path (e.g. /Users/you/code/app)"
          value={rootPath}
          onChange={(e) => setRootPath(e.target.value)}
          className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
        />
        <textarea
          rows={2}
          placeholder="Description"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
        />

        <div className="flex items-center gap-4 text-xs">
          <label className="flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={syncFiles}
              onChange={(e) => setSyncFiles(e.target.checked)}
            />
            Sync AGENTS.md
          </label>
          <label className="flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={localOnly}
              onChange={(e) => setLocalOnly(e.target.checked)}
            />
            Local Only
          </label>
        </div>

        <div className="flex justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            className="h-9 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] text-xs font-medium hover:bg-black/[0.04] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="submit"
            className="h-9 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
          >
            Create
          </button>
        </div>
      </form>
    </div>
  );
};
