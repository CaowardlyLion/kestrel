import React, { useEffect, useState } from 'react';
import { Save, Sun, Moon, Box, Loader2, Plus, Trash2, Server, Download } from 'lucide-react';
import { api } from '../api/client';
import type { CustomProvider, HealthResponse, SettingsMap } from '../api/types';
import { useAppStore } from '../stores/appStore';

const inputCls =
  'w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm font-mono text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 focus:outline-none focus:ring-2 focus:ring-black/10 dark:focus:ring-white/20 focus:border-black/20 dark:focus:border-white/25 transition-all duration-150';

const primaryBtnCls =
  'h-9 inline-flex items-center justify-center gap-2 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40';

export const SettingsPage: React.FC = () => {
  const theme = useAppStore((s) => s.theme);
  const toggleTheme = useAppStore((s) => s.toggleTheme);

  const [settings, setSettings] = useState<SettingsMap>({});
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [saving, setSaving] = useState(false);
  const [savedMsg, setSavedMsg] = useState<string | null>(null);
  const [pullingModel, setPullingModel] = useState(false);
  const [pullStatus, setPullStatus] = useState<{ ok: boolean; message: string } | null>(null);

  const [customProviders, setCustomProviders] = useState<CustomProvider[]>([]);
  const [newProvider, setNewProvider] = useState({
    name: '',
    base_url: '',
    api_key: '',
    is_local: true,
  });
  const [addingProvider, setAddingProvider] = useState(false);
  const [providerErr, setProviderErr] = useState<string | null>(null);

  useEffect(() => {
    Promise.all([
      api.getSettings().catch(() => ({})),
      api.health().catch(() => null),
      api.listCustomProviders().catch(() => []),
    ]).then(([s, h, cp]) => {
      setSettings(s || {});
      setHealth(h);
      setCustomProviders(Array.isArray(cp) ? cp : []);
    });
  }, []);

  const handleAddProvider = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = newProvider.name.trim();
    const base_url = newProvider.base_url.trim();
    if (!name || !base_url) return;
    setAddingProvider(true);
    setProviderErr(null);
    try {
      const created = await api.createCustomProvider({
        name,
        kind: 'openai-compatible',
        base_url,
        api_key: newProvider.api_key,
        is_local: newProvider.is_local,
      });
      setCustomProviders((prev) => [...prev, created]);
      setNewProvider({ name: '', base_url: '', api_key: '', is_local: true });
    } catch (err) {
      setProviderErr(
        err instanceof Error ? err.message : 'Failed to add provider',
      );
    } finally {
      setAddingProvider(false);
    }
  };

  const handleDeleteProvider = async (id: string) => {
    setProviderErr(null);
    try {
      await api.deleteCustomProvider(id);
      setCustomProviders((prev) => prev.filter((p) => p.id !== id));
    } catch (err) {
      setProviderErr(
        err instanceof Error ? err.message : 'Failed to delete provider',
      );
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setSavedMsg(null);
    try {
      const updated = await api.updateSettings(settings);
      setSettings(updated || settings);
      setSavedMsg('Settings saved.');
    } catch (err) {
      setSavedMsg(err instanceof Error ? err.message : 'Save failed');
    } finally {
      setSaving(false);
    }
  };

  const handlePullModel = async () => {
    if (pullingModel) return;
    setPullingModel(true);
    setPullStatus(null);
    const model = String(settings.embedding_model || '').trim() || undefined;
    try {
      const res = await api.pullOllamaModel(model);
      setPullStatus({
        ok: true,
        message: `${res.model}: ${res.status || 'pulled'}`,
      });
    } catch (err) {
      setPullStatus({
        ok: false,
        message: err instanceof Error ? err.message : 'Pull failed',
      });
    } finally {
      setPullingModel(false);
    }
  };

  return (
    <div className="h-full min-h-0 flex flex-col overflow-hidden">
      <div className="flex-1 min-h-0 overflow-y-auto p-6">
        <div className="max-w-2xl mx-auto space-y-6">
          <div className="flex items-center justify-between gap-4">
            <div>
              <h1 className="text-base font-semibold tracking-tight">Settings</h1>
              <p className="text-xs text-zinc-500">
                Providers, local embeddings, sandbox runtime &amp; appearance
              </p>
            </div>

            <div className="h-9 flex items-center gap-2 px-3.5 rounded-full backdrop-blur-xl bg-white/60 dark:bg-white/[0.04] border border-black/[0.07] dark:border-white/[0.08] text-xs">
              <Box className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
              <span>Docker Sandbox:</span>
              <span
                className={`font-medium ${
                  health?.docker_available
                    ? 'text-emerald-500'
                    : 'text-zinc-400'
                }`}
              >
                {health?.docker_available ? 'Available' : 'Unavailable'}
              </span>
            </div>
          </div>

          {/* Appearance */}
          <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 flex items-center justify-between transition-all duration-150">
            <div>
              <div className="text-sm font-medium">Theme</div>
              <div className="text-xs text-zinc-500">
                Dark-first workbench with light mode toggle
              </div>
            </div>
            <button
              onClick={toggleTheme}
              className="h-9 flex items-center gap-2 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
            >
              {theme === 'dark' ? (
                <>
                  <Sun className="w-3.5 h-3.5" />
                  Switch to Light
                </>
              ) : (
                <>
                  <Moon className="w-3.5 h-3.5" />
                  Switch to Dark
                </>
              )}
            </button>
          </div>

          {/* API Keys & Ollama */}
          <form
            onSubmit={handleSave}
            className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-4"
          >
            <h2 className="text-sm font-semibold">Model Providers</h2>

            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                Anthropic API Key
              </label>
              <input
                type="password"
                value={String(settings.anthropic_api_key || '')}
                onChange={(e) =>
                  setSettings({ ...settings, anthropic_api_key: e.target.value })
                }
                placeholder="sk-ant-…"
                className={inputCls}
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                OpenAI API Key
              </label>
              <input
                type="password"
                value={String(settings.openai_api_key || '')}
                onChange={(e) =>
                  setSettings({ ...settings, openai_api_key: e.target.value })
                }
                placeholder="sk-…"
                className={inputCls}
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                Gemini API Key
              </label>
              <input
                type="password"
                value={String(settings.gemini_api_key || '')}
                onChange={(e) =>
                  setSettings({ ...settings, gemini_api_key: e.target.value })
                }
                placeholder="AIza…"
                className={inputCls}
              />
            </div>

            <div className="grid grid-cols-2 gap-4 pt-1">
              <div>
                <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                  oMLX URL (OpenAI-compatible)
                </label>
                <input
                  value={String(settings.omlx_url || '')}
                  onChange={(e) =>
                    setSettings({ ...settings, omlx_url: e.target.value })
                  }
                  placeholder="http://172.16.8.80:8000/v1"
                  className={inputCls}
                />
              </div>

              <div>
                <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                  oMLX API Key
                </label>
                <input
                  type="password"
                  value={String(settings.omlx_api_key || '')}
                  onChange={(e) =>
                    setSettings({ ...settings, omlx_api_key: e.target.value })
                  }
                  placeholder="omlx"
                  className={inputCls}
                />
              </div>
            </div>

            <div className="grid grid-cols-2 gap-4 pt-1">
              <div>
                <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                  Ollama URL
                </label>
                <input
                  value={String(settings.ollama_url || 'http://127.0.0.1:11434')}
                  onChange={(e) =>
                    setSettings({ ...settings, ollama_url: e.target.value })
                  }
                  className={inputCls}
                />
              </div>

              <div>
                <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                  Embedding Model
                </label>
                <div className="flex items-center gap-2">
                  <input
                    value={String(settings.embedding_model || 'nomic-embed-text')}
                    onChange={(e) =>
                      setSettings({ ...settings, embedding_model: e.target.value })
                    }
                    className={inputCls}
                  />
                  <button
                    type="button"
                    onClick={handlePullModel}
                    disabled={pullingModel}
                    className="h-9 shrink-0 inline-flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
                  >
                    {pullingModel ? (
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    ) : (
                      <Download className="w-3.5 h-3.5" />
                    )}
                    {pullingModel ? 'Pulling…' : 'Pull Model'}
                  </button>
                </div>
                {pullStatus && (
                  <p
                    className={`text-[11px] mt-1.5 ${
                      pullStatus.ok ? 'text-emerald-500' : 'text-rose-500'
                    }`}
                  >
                    {pullStatus.message}
                  </p>
                )}
              </div>
            </div>

            <div className="flex items-center justify-between pt-2">
              {savedMsg ? (
                <span className="text-xs text-emerald-500">{savedMsg}</span>
              ) : (
                <span />
              )}
              <button type="submit" disabled={saving} className={primaryBtnCls}>
                {saving ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <Save className="w-3.5 h-3.5" />
                )}
                Save Settings
              </button>
            </div>
          </form>

          {/* Custom OpenAI-Compatible Providers */}
          <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-4">
            <div className="flex items-center gap-2.5">
              <Server className="w-4 h-4 text-zinc-600 dark:text-zinc-300" />
              <div>
                <h2 className="text-sm font-semibold">
                  Custom OpenAI-Compatible Providers
                </h2>
                <p className="text-xs text-zinc-500">
                  Add LM Studio, OpenRouter, vLLM, or additional MLX endpoints
                </p>
              </div>
            </div>

            {customProviders.length > 0 && (
              <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-y border-black/[0.06] dark:border-white/[0.06]">
                {customProviders.map((p) => (
                  <div
                    key={p.id}
                    className="flex items-center justify-between gap-3 py-3 text-xs transition-all duration-150"
                  >
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="font-medium font-mono text-zinc-900 dark:text-zinc-100">
                          {p.name}
                        </span>
                        {Boolean(p.is_local) && (
                          <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-500 text-[10px] font-medium">
                            Local / Private
                          </span>
                        )}
                        {p.api_key && (
                          <span className="text-[10px] text-zinc-400">
                            Key set
                          </span>
                        )}
                      </div>
                      <div className="text-zinc-500 font-mono truncate mt-0.5">
                        {p.base_url}
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={() => handleDeleteProvider(p.id)}
                      title="Delete custom provider"
                      className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-rose-500 hover:bg-rose-500/10 transition-all duration-150 cursor-pointer"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}

            <form onSubmit={handleAddProvider} className="space-y-3 pt-1">
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                    Name
                  </label>
                  <input
                    required
                    value={newProvider.name}
                    onChange={(e) =>
                      setNewProvider({ ...newProvider, name: e.target.value })
                    }
                    placeholder="lmstudio"
                    className={inputCls}
                  />
                </div>
                <div>
                  <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                    Base URL
                  </label>
                  <input
                    required
                    value={newProvider.base_url}
                    onChange={(e) =>
                      setNewProvider({ ...newProvider, base_url: e.target.value })
                    }
                    placeholder="http://127.0.0.1:1234/v1"
                    className={inputCls}
                  />
                </div>
              </div>

              <div className="grid grid-cols-2 gap-3 items-end">
                <div>
                  <label className="block text-xs font-medium text-zinc-500 mb-1.5">
                    API Key
                  </label>
                  <input
                    type="password"
                    value={newProvider.api_key}
                    onChange={(e) =>
                      setNewProvider({ ...newProvider, api_key: e.target.value })
                    }
                    placeholder="Optional"
                    className={inputCls}
                  />
                </div>
                <label className="h-9 flex items-center gap-2 text-xs font-medium cursor-pointer">
                  <input
                    type="checkbox"
                    checked={newProvider.is_local}
                    onChange={(e) =>
                      setNewProvider({
                        ...newProvider,
                        is_local: e.target.checked,
                      })
                    }
                  />
                  Local / Private
                </label>
              </div>

              {providerErr && (
                <p className="text-xs text-rose-500">{providerErr}</p>
              )}

              <div className="flex justify-end">
                <button
                  type="submit"
                  disabled={addingProvider}
                  className={primaryBtnCls}
                >
                  {addingProvider ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Plus className="w-3.5 h-3.5" />
                  )}
                  Add Provider
                </button>
              </div>
            </form>
          </div>
        </div>
      </div>
    </div>
  );
};
