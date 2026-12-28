import React, { useEffect, useState } from 'react';
import {
  Plus,
  Trash2,
  Save,
  Bot,
  Sparkles,
  Shield,
  Loader2,
  RefreshCw,
  FolderSearch,
  Download,
  Upload,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  Agent,
  AgentExportBundle,
  AgentSkill,
  AgentToolGrant,
  ScannedSkill,
  ToolMode,
} from '../api/types';
import { useAppStore } from '../stores/appStore';

const TOOL_GROUPS: { label: string; tools: string[] }[] = [
  {
    label: 'Files',
    tools: ['file_read', 'file_write', 'file_patch', 'file_list', 'file_search'],
  },
  {
    label: 'Git',
    tools: ['git_status', 'git_diff', 'git_log'],
  },
  {
    label: 'Shell & Web',
    tools: ['shell_exec', 'web_search', 'web_fetch'],
  },
  {
    label: 'Memory',
    tools: [
      'memory_recall',
      'memory_save',
      'memory_supersede',
      'memory_propose',
      'memory_handoff',
      'memory_where',
    ],
  },
  {
    label: 'Tasks & Skills',
    tools: ['guide_read', 'task_create', 'task_update', 'delegate_to_agent'],
  },
];

const DEFAULT_TOOLS = TOOL_GROUPS.flatMap((g) => g.tools);

const BUILTIN_PROVIDERS = ['omlx', 'ollama', 'anthropic', 'openai', 'gemini', 'cli:claude', 'cli:codex', 'cli:agy'];

const FALLBACK_MODELS: Record<string, string[]> = {
  anthropic: [
    'claude-sonnet-4-20250514',
    'claude-opus-4-20250514',
    'claude-3-5-haiku-20241022',
  ],
  openai: ['gpt-4.1', 'gpt-4.1-mini', 'o3-mini'],
  gemini: ['gemini-2.5-pro', 'gemini-2.5-flash'],
  ollama: ['qwen3:8b'],
  'cli:claude': ['sonnet', 'opus', 'haiku'],
  'cli:codex': ['default'],
  'cli:agy': ['default'],
};

function getModelsForProvider(
  provider: string,
  liveMap: Record<string, string[]>,
): string[] {
  const live = liveMap[provider];
  if (Array.isArray(live) && live.length > 0) {
    return live;
  }
  return FALLBACK_MODELS[provider] ?? [];
}

export const AgentsPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const refreshGlobalData = useAppStore((s) => s.refreshGlobalData);

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [tab, setTab] = useState<'profile' | 'skills' | 'grants'>('profile');

  // Form state
  const [form, setForm] = useState<Partial<Agent>>({});
  const [saving, setSaving] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);

  // Provider models map
  const [providerModels, setProviderModels] = useState<Record<string, string[]>>(
    {},
  );
  const [customProviderNames, setCustomProviderNames] = useState<string[]>([]);
  const [refreshingModels, setRefreshingModels] = useState(false);
  const [customModelMode, setCustomModelMode] = useState(false);

  // Skills state
  const [skills, setSkills] = useState<AgentSkill[]>([]);
  const [newSkill, setNewSkill] = useState({
    name: '',
    description: '',
    body: '',
  });
  const [scannedSkills, setScannedSkills] = useState<ScannedSkill[] | null>(null);
  const [scanningSkills, setScanningSkills] = useState(false);
  const [importingSkillPath, setImportingSkillPath] = useState<string | null>(null);

  // Grants state
  const [grants, setGrants] = useState<AgentToolGrant[]>([]);
  const [customTool, setCustomTool] = useState('');
  const importInputRef = React.useRef<HTMLInputElement | null>(null);

  const fetchProviderModels = async () => {
    setRefreshingModels(true);
    try {
      const [res, custom] = await Promise.all([
        api.listProviderModels().catch(() => null),
        api.listCustomProviders().catch(() => []),
      ]);
      const map: Record<string, string[]> = {};
      if (res?.providers) {
        for (const [k, v] of Object.entries(res.providers)) {
          map[k] = Array.isArray(v)
            ? v.map((item) => (typeof item === 'string' ? item : item.id))
            : [];
        }
      }
      if (Array.isArray(res?.models)) {
        for (const m of res.models) {
          if (!map[m.provider]) map[m.provider] = [];
          if (!map[m.provider].includes(m.id)) map[m.provider].push(m.id);
        }
      }
      setProviderModels(map);
      setCustomProviderNames(
        Array.isArray(custom) ? custom.map((c) => c.name).filter(Boolean) : [],
      );
    } catch {
      // ignore
    } finally {
      setRefreshingModels(false);
    }
  };

  useEffect(() => {
    fetchProviderModels();
  }, []);

  useEffect(() => {
    if (!selectedId && agents.length > 0) {
      setSelectedId(agents[0].id);
    }
  }, [agents, selectedId]);

  useEffect(() => {
    const current = agents.find((a) => a.id === selectedId);
    if (current) {
      setForm({ ...current });
      loadSkillsAndGrants(current.id);
    } else {
      setForm({});
      setSkills([]);
      setGrants([]);
    }
    setCustomModelMode(false);
    setStatusMsg(null);
  }, [selectedId, agents]);

  const loadSkillsAndGrants = async (agentId: string) => {
    try {
      const [sk, gr] = await Promise.all([
        api.listAgentSkills(agentId).catch(() => []),
        api.getAgentGrants(agentId).catch(() => []),
      ]);
      setSkills(Array.isArray(sk) ? sk : []);

      const existing = Array.isArray(gr) ? gr : [];
      const merged: AgentToolGrant[] = [...existing];
      for (const tool of DEFAULT_TOOLS) {
        if (!merged.some((g) => g.tool_name === tool)) {
          merged.push({ tool_name: tool, mode: 'ask' });
        }
      }
      setGrants(merged);
    } catch {
      // ignore
    }
  };

  const handleCreateAgent = async () => {
    try {
      const created = await api.createAgent({
        name: `agent-${Date.now().toString().slice(-4)}`,
        role: 'assistant',
        provider: 'ollama',
        model: 'qwen3:8b',
        temperature: 0.7,
        max_tokens: 4096,
      });
      await refreshGlobalData();
      setSelectedId(created.id);
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to create agent',
      );
    }
  };

  const handleDeleteAgent = async (id: string) => {
    try {
      await api.deleteAgent(id);
      if (selectedId === id) setSelectedId(null);
      await refreshGlobalData();
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to delete agent',
      );
    }
  };

  const handleSaveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedId) return;
    setSaving(true);
    setStatusMsg(null);
    try {
      await api.updateAgent(selectedId, form);
      await refreshGlobalData();
      setStatusMsg('Agent saved.');
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : 'Save failed');
    } finally {
      setSaving(false);
    }
  };

  const handleAddSkill = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedId || !newSkill.name.trim() || !newSkill.body.trim()) return;
    try {
      const created = await api.createAgentSkill(selectedId, newSkill);
      setSkills((prev) => [...prev, created]);
      setNewSkill({ name: '', description: '', body: '' });
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to add skill',
      );
    }
  };

  const handleDeleteSkill = async (skillId: string) => {
    if (!selectedId) return;
    try {
      await api.deleteAgentSkill(selectedId, skillId);
      setSkills((prev) => prev.filter((s) => s.id !== skillId));
    } catch {
      // ignore
    }
  };

  const handleScanLocalSkills = async () => {
    setScanningSkills(true);
    setStatusMsg(null);
    try {
      const res = await api.scanLocalSkills();
      setScannedSkills(Array.isArray(res?.skills) ? res.skills : []);
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to scan local skills',
      );
    } finally {
      setScanningSkills(false);
    }
  };

  const handleImportScannedSkill = async (sk: ScannedSkill) => {
    if (!selectedId) return;
    setImportingSkillPath(sk.path);
    setStatusMsg(null);
    try {
      const created = await api.createAgentSkill(selectedId, {
        name: sk.name,
        description: sk.description,
        body: sk.body,
      });
      setSkills((prev) => [...prev, created]);
      setStatusMsg(`Imported skill "${sk.name}".`);
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to import skill',
      );
    } finally {
      setImportingSkillPath(null);
    }
  };

  const handleGrantChange = (toolName: string, mode: ToolMode) => {
    setGrants((prev) =>
      prev.map((g) => (g.tool_name === toolName ? { ...g, mode } : g)),
    );
  };

  const handleSaveGrants = async () => {
    if (!selectedId) return;
    setSaving(true);
    setStatusMsg(null);
    try {
      await api.updateAgentGrants(selectedId, grants);
      setStatusMsg('Tool grants updated.');
    } catch (err) {
      setStatusMsg(
        err instanceof Error ? err.message : 'Failed to save grants',
      );
    } finally {
      setSaving(false);
    }
  };

  const addCustomToolGrant = () => {
    const name = customTool.trim();
    if (!name || grants.some((g) => g.tool_name === name)) return;
    setGrants((prev) => [...prev, { tool_name: name, mode: 'ask' }]);
    setCustomTool('');
  };

  const handleExportAgent = async () => {
    if (!selectedId) return;
    setStatusMsg(null);
    try {
      const bundle = await api.exportAgent(selectedId);
      const rawName = String(bundle.agent?.name || form.name || 'agent')
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9._-]+/g, '-');
      const blob = new Blob([JSON.stringify(bundle, null, 2)], {
        type: 'application/json',
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `${rawName || 'agent'}.kestrel-agent.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setStatusMsg('Agent exported.');
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : 'Export failed');
    }
  };

  const handleImportAgentFile = async (
    e: React.ChangeEvent<HTMLInputElement>,
  ) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    setStatusMsg(null);
    try {
      const text = await file.text();
      const bundle = JSON.parse(text) as AgentExportBundle;
      const created = await api.importAgent(bundle);
      await refreshGlobalData();
      if (created?.id) setSelectedId(created.id);
      setStatusMsg(`Imported agent "${created.name}".`);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : 'Import failed');
    }
  };

  const currentProvider = form.provider || 'ollama';
  const providerOptions = Array.from(
    new Set([
      ...BUILTIN_PROVIDERS,
      ...customProviderNames,
      ...Object.keys(providerModels),
      ...(form.provider ? [form.provider] : []),
    ]),
  );
  const baseModels = getModelsForProvider(currentProvider, providerModels);
  const modelOptions =
    !customModelMode && form.model && !baseModels.includes(form.model)
      ? [form.model, ...baseModels]
      : baseModels;

  const handleProviderChange = (newProvider: string) => {
    const nextModels = getModelsForProvider(newProvider, providerModels);
    const currentModel = form.model || '';
    const belongsToNewProvider =
      currentModel !== '' && nextModels.includes(currentModel);
    const nextModel = belongsToNewProvider
      ? currentModel
      : (nextModels[0] ?? '');
    setCustomModelMode(false);
    setForm({
      ...form,
      provider: newProvider,
      model: nextModel,
    });
  };

  return (
    <div className="h-full min-h-0 flex overflow-hidden">
      {/* Left Agent List */}
      <aside className="w-64 shrink-0 border-r border-black/[0.06] dark:border-white/[0.06] bg-white/40 dark:bg-white/[0.02] backdrop-blur-xl flex flex-col min-h-0">
        <div className="p-3 border-b border-black/[0.06] dark:border-white/[0.06]">
          <button
            onClick={handleCreateAgent}
            className="w-full h-9 flex items-center justify-center gap-1.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium px-3 transition-all duration-150 active:scale-[0.98] cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Agent
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto p-2 space-y-1">
          {agents.map((a) => (
            <div
              key={a.id}
              onClick={() => setSelectedId(a.id)}
              className={`group flex items-center justify-between px-3 py-2.5 rounded-xl text-xs cursor-pointer transition-all duration-150 ${
                a.id === selectedId
                  ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white font-medium'
                  : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05]'
              }`}
            >
              <div className="min-w-0">
                <div className="truncate flex items-center gap-1.5">
                  <Bot className="w-3.5 h-3.5 shrink-0" />
                  {a.name}
                </div>
                <div className="text-[10px] text-zinc-400 truncate mt-0.5">
                  {a.provider}/{a.model}
                </div>
              </div>
              <button
                onClick={(e) => {
                  e.stopPropagation();
                  handleDeleteAgent(a.id);
                }}
                className="opacity-0 group-hover:opacity-100 p-1 hover:text-rose-500 transition-all duration-150 cursor-pointer"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      </aside>

      {/* Right Editor */}
      <div className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
        <input
          ref={importInputRef}
          type="file"
          accept=".json,application/json"
          onChange={handleImportAgentFile}
          className="hidden"
        />
        {!selectedId ? (
          <div className="h-full flex flex-col items-center justify-center gap-3 text-xs text-zinc-500">
            <span>Select or create an agent.</span>
            <button
              type="button"
              onClick={() => importInputRef.current?.click()}
              className="h-8 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium text-zinc-700 dark:text-zinc-200 transition-all duration-150 cursor-pointer"
            >
              <Upload className="w-3.5 h-3.5" />
              Import
            </button>
          </div>
        ) : (
          <>
            <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] backdrop-blur-xl bg-white/55 dark:bg-white/[0.02] flex items-center justify-between gap-3">
              <div className="flex items-center gap-1 rounded-xl bg-black/[0.04] dark:bg-white/[0.04] border border-black/[0.05] dark:border-white/[0.06] p-1">
                <button
                  onClick={() => setTab('profile')}
                  className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                    tab === 'profile'
                      ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                      : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                  }`}
                >
                  <Bot className="w-3.5 h-3.5" />
                  Profile &amp; Model
                </button>
                <button
                  onClick={() => setTab('skills')}
                  className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                    tab === 'skills'
                      ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                      : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                  }`}
                >
                  <Sparkles className="w-3.5 h-3.5" />
                  Skills ({skills.length})
                </button>
                <button
                  onClick={() => setTab('grants')}
                  className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                    tab === 'grants'
                      ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                      : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                  }`}
                >
                  <Shield className="w-3.5 h-3.5" />
                  Tool Grants
                </button>
              </div>

              <div className="flex items-center gap-2">
                {statusMsg && (
                  <span className="text-xs text-emerald-500">{statusMsg}</span>
                )}
                <button
                  type="button"
                  onClick={handleExportAgent}
                  className="h-8 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                >
                  <Download className="w-3.5 h-3.5" />
                  Export
                </button>
                <button
                  type="button"
                  onClick={() => importInputRef.current?.click()}
                  className="h-8 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                >
                  <Upload className="w-3.5 h-3.5" />
                  Import
                </button>
              </div>
            </header>

            <div className="flex-1 min-h-0 overflow-y-auto p-6">
              {tab === 'profile' && (
                <form
                  onSubmit={handleSaveProfile}
                  className="max-w-2xl rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-6 space-y-4"
                >
                  <div className="grid grid-cols-2 gap-4">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Name
                      </label>
                      <input
                        value={form.name || ''}
                        onChange={(e) =>
                          setForm({ ...form, name: e.target.value })
                        }
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Role
                      </label>
                      <input
                        value={form.role || ''}
                        onChange={(e) =>
                          setForm({ ...form, role: e.target.value })
                        }
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    </div>
                  </div>

                  <div className="grid grid-cols-2 gap-4">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Provider
                      </label>
                      <select
                        value={currentProvider}
                        onChange={(e) => handleProviderChange(e.target.value)}
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                      >
                        {providerOptions.map((p) => (
                          <option key={p} value={p}>
                            {p}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Model
                      </label>
                      <div className="flex items-center gap-1.5">
                        <select
                          value={customModelMode ? '__custom__' : form.model || ''}
                          onChange={(e) => {
                            const val = e.target.value;
                            if (val === '__custom__') {
                              setCustomModelMode(true);
                            } else {
                              setCustomModelMode(false);
                              setForm({ ...form, model: val });
                            }
                          }}
                          className="flex-1 min-w-0 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                        >
                          {!customModelMode &&
                            !form.model &&
                            modelOptions.length === 0 && (
                              <option value="" disabled>
                                Select a model…
                              </option>
                            )}
                          {modelOptions.map((m) => (
                            <option key={m} value={m}>
                              {m}
                            </option>
                          ))}
                          <option value="__custom__">Custom model...</option>
                        </select>
                        <button
                          type="button"
                          onClick={fetchProviderModels}
                          disabled={refreshingModels}
                          title="Refresh available models"
                          className="shrink-0 h-9 w-9 inline-flex items-center justify-center rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 disabled:opacity-40 transition-all duration-150 cursor-pointer"
                        >
                          <RefreshCw
                            className={`w-4 h-4 ${refreshingModels ? 'animate-spin' : ''}`}
                          />
                        </button>
                      </div>
                      {customModelMode && (
                        <input
                          type="text"
                          autoFocus
                          value={form.model || ''}
                          onChange={(e) =>
                            setForm({ ...form, model: e.target.value })
                          }
                          placeholder="Enter custom model ID…"
                          className="mt-2 w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                        />
                      )}
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                      Personality
                    </label>
                    <input
                      value={form.personality || ''}
                      onChange={(e) =>
                        setForm({ ...form, personality: e.target.value })
                      }
                      placeholder="Concise, thorough, pragmatic…"
                      className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                    />
                  </div>

                  <div>
                    <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                      System Prompt
                    </label>
                    <textarea
                      rows={6}
                      value={form.system_prompt || ''}
                      onChange={(e) =>
                        setForm({ ...form, system_prompt: e.target.value })
                      }
                      className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                    />
                  </div>

                  <div className="grid grid-cols-3 gap-4 items-center">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Temperature
                      </label>
                      <input
                        type="number"
                        step="0.1"
                        min={0}
                        max={2}
                        value={form.temperature ?? 0.7}
                        onChange={(e) =>
                          setForm({
                            ...form,
                            temperature: Number(e.target.value),
                          })
                        }
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                        Max Tokens
                      </label>
                      <input
                        type="number"
                        value={form.max_tokens ?? 4096}
                        onChange={(e) =>
                          setForm({
                            ...form,
                            max_tokens: Number(e.target.value),
                          })
                        }
                        className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    </div>
                    <label className="h-9 flex items-center gap-2 text-xs font-medium mt-5 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={Boolean(form.is_default)}
                        onChange={(e) =>
                          setForm({ ...form, is_default: e.target.checked })
                        }
                      />
                      Default Agent
                    </label>
                  </div>

                  <button
                    type="submit"
                    disabled={saving}
                    className="h-9 flex items-center gap-2 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                  >
                    {saving ? (
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    ) : (
                      <Save className="w-3.5 h-3.5" />
                    )}
                    Save Agent
                  </button>
                </form>
              )}

              {tab === 'skills' && (
                <div className="max-w-2xl space-y-6">
                  <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
                    <div className="flex items-center justify-between gap-2">
                      <div>
                        <h3 className="text-xs font-semibold">
                          Local Skills Scanner
                        </h3>
                        <p className="text-[11px] text-zinc-500">
                          Discover SKILL.md files in ~/.claude/skills, ~/.codex/skills, and ~/.agents/skills.
                        </p>
                      </div>
                      <button
                        type="button"
                        onClick={handleScanLocalSkills}
                        disabled={scanningSkills}
                        className="h-9 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                      >
                        {scanningSkills ? (
                          <Loader2 className="w-3.5 h-3.5 animate-spin" />
                        ) : (
                          <FolderSearch className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                        )}
                        {scanningSkills ? 'Scanning…' : 'Scan Local Skills'}
                      </button>
                    </div>

                    {scannedSkills !== null && (
                      <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06] pt-1">
                        {scannedSkills.length === 0 ? (
                          <p className="py-2 text-xs text-zinc-500">
                            No local skills found.
                          </p>
                        ) : (
                          scannedSkills.map((sk) => {
                            const alreadyAdded = skills.some(
                              (s) => s.name === sk.name,
                            );
                            return (
                              <div
                                key={sk.path}
                                className="flex items-center justify-between gap-3 py-2.5"
                              >
                                <div className="min-w-0">
                                  <div className="flex items-center gap-2">
                                    <span className="text-[10px] uppercase font-semibold px-1.5 py-0.5 rounded bg-black/[0.06] dark:bg-white/[0.1] text-zinc-800 dark:text-zinc-200">
                                      {sk.source}
                                    </span>
                                    <span className="text-xs font-mono font-medium truncate">
                                      {sk.name}
                                    </span>
                                  </div>
                                  {sk.description && (
                                    <p className="text-[11px] text-zinc-500 truncate mt-0.5">
                                      {sk.description}
                                    </p>
                                  )}
                                  <p className="text-[10px] font-mono text-zinc-400 truncate">
                                    {sk.path}
                                  </p>
                                </div>
                                <button
                                  type="button"
                                  onClick={() => handleImportScannedSkill(sk)}
                                  disabled={
                                    alreadyAdded ||
                                    importingSkillPath === sk.path
                                  }
                                  className="shrink-0 h-8 inline-flex items-center gap-1 px-2.5 rounded-lg bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 disabled:opacity-40 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                                >
                                  <Download className="w-3 h-3" />
                                  {alreadyAdded
                                    ? 'Imported'
                                    : importingSkillPath === sk.path
                                      ? 'Importing…'
                                      : 'Import'}
                                </button>
                              </div>
                            );
                          })
                        )}
                      </div>
                    )}
                  </div>

                  <form
                    onSubmit={handleAddSkill}
                    className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3"
                  >
                    <h3 className="text-xs font-semibold">Add Skill</h3>
                    <div className="grid grid-cols-2 gap-3">
                      <input
                        required
                        placeholder="Skill name (e.g. code-review)"
                        value={newSkill.name}
                        onChange={(e) =>
                          setNewSkill({ ...newSkill, name: e.target.value })
                        }
                        className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                      <input
                        placeholder="Short description"
                        value={newSkill.description}
                        onChange={(e) =>
                          setNewSkill({
                            ...newSkill,
                            description: e.target.value,
                          })
                        }
                        className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                    </div>
                    <textarea
                      required
                      rows={4}
                      placeholder="Skill markdown instructions…"
                      value={newSkill.body}
                      onChange={(e) =>
                        setNewSkill({ ...newSkill, body: e.target.value })
                      }
                      className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                    />
                    <button
                      type="submit"
                      className="h-9 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                    >
                      Add Skill
                    </button>
                  </form>

                  {skills.length > 0 && (
                    <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
                      {skills.map((sk) => (
                        <div key={sk.id} className="p-4 space-y-1.5">
                          <div className="flex items-center justify-between">
                            <div>
                              <span className="text-xs font-semibold font-mono">
                                {sk.name}
                              </span>
                              {sk.description && (
                                <span className="text-xs text-zinc-500 ml-2">
                                  — {sk.description}
                                </span>
                              )}
                            </div>
                            <button
                              onClick={() => handleDeleteSkill(sk.id)}
                              className="p-1 text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                          <pre className="text-[11px] font-mono text-zinc-500 whitespace-pre-wrap">
                            {sk.body}
                          </pre>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {tab === 'grants' && (
                <div className="max-w-2xl space-y-4">
                  <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] overflow-hidden">
                    <table className="w-full text-xs">
                      <thead className="bg-black/[0.03] dark:bg-white/[0.03] text-zinc-500 border-b border-black/[0.06] dark:border-white/[0.06]">
                        <tr>
                          <th className="text-left px-4 py-2.5 font-medium">
                            Tool Name
                          </th>
                          <th className="text-right px-4 py-2.5 font-medium">
                            Permission Mode
                          </th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-black/[0.06] dark:divide-white/[0.06]">
                        {[
                          ...TOOL_GROUPS.map((grp) => ({
                            label: grp.label,
                            items: grp.tools
                              .map((name) =>
                                grants.find((g) => g.tool_name === name),
                              )
                              .filter((g): g is AgentToolGrant => Boolean(g)),
                          })),
                          {
                            label: 'Custom',
                            items: grants.filter(
                              (g) => !DEFAULT_TOOLS.includes(g.tool_name),
                            ),
                          },
                        ]
                          .filter((grp) => grp.items.length > 0)
                          .map((grp) => (
                            <React.Fragment key={grp.label}>
                              <tr className="bg-black/[0.02] dark:bg-white/[0.02]">
                                <td
                                  colSpan={2}
                                  className="px-4 py-1.5 text-[10px] font-semibold uppercase tracking-wider text-zinc-500 dark:text-zinc-400"
                                >
                                  {grp.label}
                                </td>
                              </tr>
                              {grp.items.map((g) => (
                                <tr key={g.tool_name}>
                                  <td className="px-4 py-2.5 font-mono">
                                    {g.tool_name}
                                  </td>
                                  <td className="px-4 py-2.5 text-right">
                                    <div className="inline-flex rounded-lg border border-black/[0.08] dark:border-white/[0.1] overflow-hidden">
                                      {(
                                        ['allow', 'ask', 'deny'] as ToolMode[]
                                      ).map((mode) => {
                                        const active = g.mode === mode;
                                        const activeColor =
                                          mode === 'allow'
                                            ? 'bg-emerald-600 text-white'
                                            : mode === 'ask'
                                              ? 'bg-amber-500 text-zinc-950'
                                              : 'bg-rose-600 text-white';
                                        return (
                                          <button
                                            key={mode}
                                            type="button"
                                            onClick={() =>
                                              handleGrantChange(
                                                g.tool_name,
                                                mode,
                                              )
                                            }
                                            className={`h-7 px-2.5 text-[11px] font-medium uppercase transition-all duration-150 cursor-pointer ${
                                              active
                                                ? activeColor
                                                : 'text-zinc-500 hover:bg-black/[0.04] dark:hover:bg-white/[0.06]'
                                            }`}
                                          >
                                            {mode}
                                          </button>
                                        );
                                      })}
                                    </div>
                                  </td>
                                </tr>
                              ))}
                            </React.Fragment>
                          ))}
                      </tbody>
                    </table>
                  </div>

                  <div className="flex items-center gap-2">
                    <input
                      value={customTool}
                      onChange={(e) => setCustomTool(e.target.value)}
                      placeholder="Add custom tool name…"
                      className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
                    />
                    <button
                      type="button"
                      onClick={addCustomToolGrant}
                      className="h-9 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 cursor-pointer"
                    >
                      Add Tool
                    </button>
                  </div>

                  <button
                    onClick={handleSaveGrants}
                    disabled={saving}
                    className="h-9 flex items-center gap-2 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                  >
                    <Save className="w-3.5 h-3.5" />
                    Save Tool Matrix
                  </button>
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </div>
  );
};
