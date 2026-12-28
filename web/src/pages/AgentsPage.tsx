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
} from 'lucide-react';
import { api } from '../api/client';
import type {
  Agent,
  AgentSkill,
  AgentToolGrant,
  ScannedSkill,
  ToolMode,
} from '../api/types';
import { useAppStore } from '../stores/appStore';

const DEFAULT_TOOLS = [
  'read_file',
  'write_file',
  'list_dir',
  'run_command',
  'web_search',
  'web_fetch',
  'memory_search',
  'memory_propose',
  'task_create',
];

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
    <div className="h-full flex overflow-hidden">
      {/* Left Agent List */}
      <aside className="w-64 shrink-0 border-r border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 flex flex-col">
        <div className="p-3 border-b border-zinc-200 dark:border-zinc-800/80">
          <button
            onClick={handleCreateAgent}
            className="w-full flex items-center justify-center gap-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium py-2 px-3 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Agent
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-2 space-y-1">
          {agents.map((a) => (
            <div
              key={a.id}
              onClick={() => setSelectedId(a.id)}
              className={`group flex items-center justify-between px-3 py-2.5 rounded-lg text-xs cursor-pointer ${
                a.id === selectedId
                  ? 'bg-indigo-500/12 text-indigo-600 dark:text-indigo-400 font-medium'
                  : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/50'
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
                className="opacity-0 group-hover:opacity-100 p-1 hover:text-red-500 cursor-pointer"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      </aside>

      {/* Right Editor */}
      <div className="flex-1 min-w-0 flex flex-col overflow-hidden">
        {!selectedId ? (
          <div className="h-full flex items-center justify-center text-xs text-zinc-500">
            Select or create an agent.
          </div>
        ) : (
          <>
            <header className="h-14 shrink-0 px-6 border-b border-zinc-200 dark:border-zinc-800/80 flex items-center justify-between">
              <div className="flex items-center gap-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 p-1">
                <button
                  onClick={() => setTab('profile')}
                  className={`flex items-center gap-1.5 px-3 py-1 rounded-md text-xs font-medium cursor-pointer ${
                    tab === 'profile'
                      ? 'bg-white dark:bg-zinc-800 shadow-xs'
                      : 'text-zinc-500'
                  }`}
                >
                  <Bot className="w-3.5 h-3.5" />
                  Profile &amp; Model
                </button>
                <button
                  onClick={() => setTab('skills')}
                  className={`flex items-center gap-1.5 px-3 py-1 rounded-md text-xs font-medium cursor-pointer ${
                    tab === 'skills'
                      ? 'bg-white dark:bg-zinc-800 shadow-xs'
                      : 'text-zinc-500'
                  }`}
                >
                  <Sparkles className="w-3.5 h-3.5" />
                  Skills ({skills.length})
                </button>
                <button
                  onClick={() => setTab('grants')}
                  className={`flex items-center gap-1.5 px-3 py-1 rounded-md text-xs font-medium cursor-pointer ${
                    tab === 'grants'
                      ? 'bg-white dark:bg-zinc-800 shadow-xs'
                      : 'text-zinc-500'
                  }`}
                >
                  <Shield className="w-3.5 h-3.5" />
                  Tool Grants
                </button>
              </div>

              {statusMsg && (
                <span className="text-xs text-emerald-500">{statusMsg}</span>
              )}
            </header>

            <div className="flex-1 overflow-y-auto p-6">
              {tab === 'profile' && (
                <form
                  onSubmit={handleSaveProfile}
                  className="max-w-2xl space-y-4"
                >
                  <div className="grid grid-cols-2 gap-4">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
                        Name
                      </label>
                      <input
                        value={form.name || ''}
                        onChange={(e) =>
                          setForm({ ...form, name: e.target.value })
                        }
                        className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                      />
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
                        Role
                      </label>
                      <input
                        value={form.role || ''}
                        onChange={(e) =>
                          setForm({ ...form, role: e.target.value })
                        }
                        className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                      />
                    </div>
                  </div>

                  <div className="grid grid-cols-2 gap-4">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
                        Provider
                      </label>
                      <select
                        value={currentProvider}
                        onChange={(e) => handleProviderChange(e.target.value)}
                        className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                      >
                        {providerOptions.map((p) => (
                          <option key={p} value={p}>
                            {p}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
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
                          className="flex-1 min-w-0 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm font-mono"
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
                          className="shrink-0 p-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 disabled:opacity-50 cursor-pointer"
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
                          className="mt-2 w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm font-mono"
                        />
                      )}
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs font-medium text-zinc-500 mb-1">
                      Personality
                    </label>
                    <input
                      value={form.personality || ''}
                      onChange={(e) =>
                        setForm({ ...form, personality: e.target.value })
                      }
                      placeholder="Concise, thorough, pragmatic…"
                      className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                    />
                  </div>

                  <div>
                    <label className="block text-xs font-medium text-zinc-500 mb-1">
                      System Prompt
                    </label>
                    <textarea
                      rows={6}
                      value={form.system_prompt || ''}
                      onChange={(e) =>
                        setForm({ ...form, system_prompt: e.target.value })
                      }
                      className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-xs font-mono"
                    />
                  </div>

                  <div className="grid grid-cols-3 gap-4 items-center">
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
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
                        className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                      />
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-zinc-500 mb-1">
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
                        className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 text-sm"
                      />
                    </div>
                    <label className="flex items-center gap-2 text-xs font-medium pt-5 cursor-pointer">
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
                    className="flex items-center gap-2 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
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
                  <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900/50 p-4 space-y-3">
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
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-xs font-medium cursor-pointer disabled:opacity-50"
                      >
                        {scanningSkills ? (
                          <Loader2 className="w-3.5 h-3.5 animate-spin" />
                        ) : (
                          <FolderSearch className="w-3.5 h-3.5 text-indigo-500" />
                        )}
                        {scanningSkills ? 'Scanning…' : 'Scan Local Skills'}
                      </button>
                    </div>

                    {scannedSkills !== null && (
                      <div className="space-y-2 pt-1">
                        {scannedSkills.length === 0 ? (
                          <p className="text-xs text-zinc-500">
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
                                className="flex items-center justify-between gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2"
                              >
                                <div className="min-w-0">
                                  <div className="flex items-center gap-2">
                                    <span className="text-[10px] uppercase font-semibold px-1.5 py-0.5 rounded bg-indigo-500/15 text-indigo-500">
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
                                  className="shrink-0 inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium cursor-pointer"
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
                    className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900/50 p-4 space-y-3"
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
                        className="rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-1.5 text-xs"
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
                        className="rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-1.5 text-xs"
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
                      className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-xs font-mono"
                    />
                    <button
                      type="submit"
                      className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
                    >
                      Add Skill
                    </button>
                  </form>

                  <div className="space-y-2.5">
                    {skills.map((sk) => (
                      <div
                        key={sk.id}
                        className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-4 space-y-1.5"
                      >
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
                            className="p-1 text-zinc-400 hover:text-red-500 cursor-pointer"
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
                </div>
              )}

              {tab === 'grants' && (
                <div className="max-w-2xl space-y-4">
                  <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 overflow-hidden">
                    <table className="w-full text-xs">
                      <thead className="bg-zinc-100 dark:bg-zinc-900 text-zinc-500">
                        <tr>
                          <th className="text-left px-4 py-2.5 font-medium">
                            Tool Name
                          </th>
                          <th className="text-right px-4 py-2.5 font-medium">
                            Permission Mode
                          </th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-zinc-200 dark:divide-zinc-800">
                        {grants.map((g) => (
                          <tr key={g.tool_name}>
                            <td className="px-4 py-2.5 font-mono">
                              {g.tool_name}
                            </td>
                            <td className="px-4 py-2.5 text-right">
                              <div className="inline-flex rounded-lg border border-zinc-200 dark:border-zinc-700 overflow-hidden">
                                {(['allow', 'ask', 'deny'] as ToolMode[]).map(
                                  (mode) => {
                                    const active = g.mode === mode;
                                    const activeColor =
                                      mode === 'allow'
                                        ? 'bg-emerald-600 text-white'
                                        : mode === 'ask'
                                          ? 'bg-amber-500 text-zinc-950'
                                          : 'bg-red-600 text-white';
                                    return (
                                      <button
                                        key={mode}
                                        type="button"
                                        onClick={() =>
                                          handleGrantChange(g.tool_name, mode)
                                        }
                                        className={`px-2.5 py-1 text-[11px] font-medium uppercase cursor-pointer ${
                                          active
                                            ? activeColor
                                            : 'text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800'
                                        }`}
                                      >
                                        {mode}
                                      </button>
                                    );
                                  },
                                )}
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>

                  <div className="flex items-center gap-2">
                    <input
                      value={customTool}
                      onChange={(e) => setCustomTool(e.target.value)}
                      placeholder="Add custom tool name…"
                      className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900 px-3 py-1.5 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={addCustomToolGrant}
                      className="px-3 py-1.5 rounded-lg border border-zinc-300 dark:border-zinc-700 text-xs cursor-pointer"
                    >
                      Add Tool
                    </button>
                  </div>

                  <button
                    onClick={handleSaveGrants}
                    disabled={saving}
                    className="flex items-center gap-2 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer"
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
