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
} from 'lucide-react';
import { api } from '../api/client';
import type { Project, SessionCapability } from '../api/types';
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

  useEffect(() => {
    if (!selectedId && projects.length > 0) {
      setSelectedId(projects[0].id);
    }
  }, [projects, selectedId]);

  useEffect(() => {
    if (selectedId) {
      loadCapabilities(selectedId);
      setMintedToken(null);
      setSyncMsg(null);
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
    <div className="h-full flex overflow-hidden">
      {/* Left Project List */}
      <aside className="w-64 shrink-0 border-r border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 flex flex-col">
        <div className="p-3 border-b border-zinc-200 dark:border-zinc-800/80">
          <button
            onClick={() => setCreateOpen(true)}
            className="w-full flex items-center justify-center gap-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium py-2 px-3 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Project
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-2 space-y-1">
          {projects.map((p) => (
            <div
              key={p.id}
              onClick={() => setSelectedId(p.id)}
              className={`group flex items-center justify-between px-3 py-2.5 rounded-lg text-xs cursor-pointer ${
                p.id === selectedId
                  ? 'bg-indigo-500/12 text-indigo-600 dark:text-indigo-400 font-medium'
                  : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/50'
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
                className="opacity-0 group-hover:opacity-100 p-1 hover:text-red-500 cursor-pointer"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      </aside>

      {/* Right Project Details */}
      <div className="flex-1 min-w-0 overflow-y-auto p-6">
        {!selectedProject ? (
          <div className="h-full flex items-center justify-center text-xs text-zinc-500">
            Select or create a project.
          </div>
        ) : (
          <div className="max-w-3xl space-y-6">
            <div className="flex items-start justify-between gap-4">
              <div>
                <h1 className="text-base font-semibold">
                  {selectedProject.name}
                </h1>
                <p className="text-xs font-mono text-zinc-500 mt-0.5">
                  {selectedProject.root_path || 'No root_path configured'}
                </p>
                <div className="flex items-center gap-2 mt-2">
                  {Boolean(selectedProject.sync_files) && (
                    <span className="text-[10px] px-2 py-0.5 rounded bg-indigo-500/15 text-indigo-500">
                      sync_files
                    </span>
                  )}
                  {Boolean(selectedProject.local_only) && (
                    <span className="text-[10px] px-2 py-0.5 rounded bg-amber-500/15 text-amber-500">
                      local_only
                    </span>
                  )}
                </div>
              </div>

              <button
                onClick={handleSyncFiles}
                className="flex items-center gap-1.5 px-3 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
              >
                <RefreshCw className="w-3.5 h-3.5" />
                Sync AGENTS.md
              </button>
            </div>

            {syncMsg && (
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-500">
                {syncMsg}
              </div>
            )}

            {/* Mint Capability Token */}
            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-4 space-y-3">
              <h2 className="text-xs font-semibold flex items-center gap-1.5">
                <KeyRound className="w-3.5 h-3.5 text-indigo-500" />
                Session Capability Tokens
              </h2>

              <form onSubmit={handleMintCapability} className="flex gap-2">
                <input
                  value={clientName}
                  onChange={(e) => setClientName(e.target.value)}
                  placeholder="Client (e.g. claude-code, cursor)"
                  className="w-40 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-2.5 py-1.5 text-xs"
                />
                <input
                  value={scopesInput}
                  onChange={(e) => setScopesInput(e.target.value)}
                  placeholder="Comma-separated scopes"
                  className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-2.5 py-1.5 text-xs font-mono"
                />
                <button
                  type="submit"
                  className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
                >
                  Mint Token
                </button>
              </form>

              {mintedToken && (
                <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 p-3 space-y-1">
                  <div className="text-[11px] font-medium text-emerald-500">
                    New Capability Token (copy now):
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <code className="text-xs font-mono break-all text-zinc-200">
                      {mintedToken}
                    </code>
                    <button
                      onClick={() => copyText('token', mintedToken)}
                      className="p-1.5 rounded bg-zinc-800 text-zinc-200 cursor-pointer shrink-0"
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

              <div className="space-y-1.5 pt-1">
                {capabilities.map((c) => (
                  <div
                    key={c.id}
                    className="flex items-center justify-between px-3 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs"
                  >
                    <div>
                      <span className="font-medium">{c.client_name}</span>
                      <span className="text-zinc-400 ml-2 text-[11px]">
                        expires {new Date(c.expires_at).toLocaleString()}
                      </span>
                    </div>
                    {c.revoked_at ? (
                      <span className="text-[10px] text-red-500 uppercase">
                        revoked
                      </span>
                    ) : (
                      <button
                        onClick={() => handleRevoke(c.id)}
                        className="text-xs text-red-500 hover:underline cursor-pointer"
                      >
                        Revoke
                      </button>
                    )}
                  </div>
                ))}
              </div>
            </div>

            {/* MCP JSON Snippet */}
            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-4 space-y-2">
              <div className="flex items-center justify-between">
                <h2 className="text-xs font-semibold">
                  MCP Config (Claude Code / Cursor / Antigravity)
                </h2>
                <button
                  onClick={() => copyText('mcp', mcpSnippet)}
                  className="flex items-center gap-1 px-2.5 py-1 rounded-lg border border-zinc-200 dark:border-zinc-700 text-xs cursor-pointer"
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
              <pre className="font-mono text-xs bg-zinc-950 text-zinc-200 p-3 rounded-lg overflow-x-auto">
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
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-6 space-y-4"
      >
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">Create Project</h2>
          <button
            type="button"
            onClick={onClose}
            className="p-1 text-zinc-400 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <input
          required
          placeholder="Project name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm"
        />
        <input
          placeholder="Root path (e.g. /Users/you/code/app)"
          value={rootPath}
          onChange={(e) => setRootPath(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm font-mono"
        />
        <textarea
          rows={2}
          placeholder="Description"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm"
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
            className="px-3 py-1.5 rounded-lg border border-zinc-300 dark:border-zinc-700 text-xs cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="submit"
            className="px-4 py-1.5 rounded-lg bg-indigo-600 text-white text-xs font-medium cursor-pointer"
          >
            Create
          </button>
        </div>
      </form>
    </div>
  );
};
