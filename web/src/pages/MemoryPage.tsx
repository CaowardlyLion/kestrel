import React, { useEffect, useState } from 'react';
import {
  Search,
  Plus,
  Trash2,
  History,
  MapPin,
  Pin,
  ArrowRightLeft,
  X,
  Edit3,
  Moon,
  FileUp,
  RotateCcw,
  HelpCircle,
  Share2,
  Check,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  AgentHandoff,
  DrawerKind,
  ImportReport,
  Memory,
  MemoryGraph,
  MemoryLayer,
  MemoryVersion,
  NightReport,
  OpenQuestion,
  PinnedFact,
} from '../api/types';
import { useAppStore } from '../stores/appStore';

const DRAWERS: { id: DrawerKind | 'all'; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'owner', label: 'Owner' },
  { id: 'project', label: 'Project' },
  { id: 'experience', label: 'Experience' },
  { id: 'task', label: 'Task' },
  { id: 'people', label: 'People' },
];

export const MemoryPage: React.FC = () => {
  const [subTab, setSubTab] = useState<'active' | 'trash' | 'questions' | 'graph'>('active');
  const [drawer, setDrawer] = useState<DrawerKind | 'all'>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [memories, setMemories] = useState<Memory[]>([]);
  const [trashMemories, setTrashMemories] = useState<Memory[]>([]);
  const [questions, setQuestions] = useState<OpenQuestion[]>([]);
  const [newQuestion, setNewQuestion] = useState('');
  const [questionAnswers, setQuestionAnswers] = useState<Record<string, string>>({});
  const [graphData, setGraphData] = useState<MemoryGraph | null>(null);
  const [pinnedFacts, setPinnedFacts] = useState<PinnedFact[]>([]);
  const [handoffs, setHandoffs] = useState<AgentHandoff[]>([]);

  const [newFact, setNewFact] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [editingMemory, setEditingMemory] = useState<Memory | null>(null);
  const [versionsModal, setVersionsModal] = useState<{
    memory: Memory;
    versions: MemoryVersion[];
  } | null>(null);
  const [whereModal, setWhereModal] = useState<Record<string, unknown> | null>(
    null,
  );
  const [nightReport, setNightReport] = useState<NightReport | null>(null);
  const [runningNight, setRunningNight] = useState(false);
  const [nightError, setNightError] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const refreshCounts = useAppStore((s) => s.refreshCounts);

  useEffect(() => {
    if (subTab === 'active') {
      loadMemories();
    } else if (subTab === 'trash') {
      loadTrash();
    } else if (subTab === 'questions') {
      loadQuestions();
    } else if (subTab === 'graph') {
      loadGraph();
    }
  }, [drawer, subTab]);

  useEffect(() => {
    loadSidePanels();
    api
      .getNightStatus()
      .then((res) => {
        if (res?.last_report) setNightReport(res.last_report);
      })
      .catch(() => {});
  }, []);

  const loadMemories = async () => {
    try {
      const list = await api.listMemories(
        drawer === 'all' ? undefined : { drawer_kind: drawer },
      );
      setMemories(Array.isArray(list) ? list : []);
    } catch {
      setMemories([]);
    }
  };

  const loadTrash = async () => {
    try {
      const res = await api.listMemoryTrash();
      setTrashMemories(Array.isArray(res?.memories) ? res.memories : []);
    } catch {
      setTrashMemories([]);
    }
  };

  const loadQuestions = async () => {
    try {
      const res = await api.listOpenQuestions();
      const list = Array.isArray(res) ? res : res?.questions;
      setQuestions(Array.isArray(list) ? list : []);
    } catch {
      setQuestions([]);
    }
  };

  const loadGraph = async () => {
    try {
      const res = await api.getMemoryGraph();
      setGraphData(res ?? { nodes: [], edges: [] });
    } catch {
      setGraphData({ nodes: [], edges: [] });
    }
  };

  const handleRestoreMemory = async (id: string) => {
    try {
      await api.restoreMemory(id);
      setTrashMemories((prev) => prev.filter((m) => m.id !== id));
    } catch {
      // ignore
    }
  };

  const handlePurgeMemory = async (id: string) => {
    try {
      await api.purgeMemory(id);
      setTrashMemories((prev) => prev.filter((m) => m.id !== id));
    } catch {
      // ignore
    }
  };

  const handleCreateQuestion = async (e: React.FormEvent) => {
    e.preventDefault();
    const q = newQuestion.trim();
    if (!q) return;
    try {
      await api.createOpenQuestion({ question: q });
      setNewQuestion('');
      await loadQuestions();
    } catch {
      // ignore
    }
  };

  const handleAnswerQuestion = async (id: string) => {
    const ans = (questionAnswers[id] || '').trim();
    if (!ans) return;
    try {
      await api.answerOpenQuestion(id, ans);
      setQuestionAnswers((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      setQuestions((prev) => prev.filter((q) => q.id !== id));
    } catch {
      // ignore
    }
  };

  const loadSidePanels = async () => {
    try {
      const [facts, hfs] = await Promise.all([
        api.listPinnedFacts().catch(() => []),
        api.listHandoffs().catch(() => []),
      ]);
      setPinnedFacts(Array.isArray(facts) ? facts : []);
      setHandoffs(Array.isArray(hfs) ? hfs : []);
    } catch {
      // ignore
    }
  };

  const handleSearch = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!searchQuery.trim()) {
      loadMemories();
      return;
    }
    try {
      const res = await api.searchMemories({
        query: searchQuery.trim(),
        drawer_kind: drawer === 'all' ? undefined : drawer,
        limit: 30,
      });
      setMemories(Array.isArray(res) ? res : []);
    } catch {
      // ignore
    }
  };

  const handleDeleteMemory = async (id: string) => {
    try {
      await api.deleteMemory(id);
      setMemories((prev) => prev.filter((m) => m.id !== id));
    } catch {
      // ignore
    }
  };

  const openVersions = async (memory: Memory) => {
    try {
      const versions = await api.getMemoryVersions(memory.id);
      setVersionsModal({
        memory,
        versions: Array.isArray(versions) ? versions : [],
      });
    } catch {
      // ignore
    }
  };

  const openWhere = async (memory: Memory) => {
    try {
      const info = await api.getMemoryWhere(memory.id);
      setWhereModal(info);
    } catch {
      // ignore
    }
  };

  const handleAddPinnedFact = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newFact.trim()) return;
    try {
      const created = await api.createPinnedFact({
        scope_kind: 'global',
        content: newFact.trim(),
      });
      setPinnedFacts((prev) => [created, ...prev]);
      setNewFact('');
    } catch {
      // ignore
    }
  };

  const handleDeletePinnedFact = async (id: string) => {
    try {
      await api.deletePinnedFact(id);
      setPinnedFacts((prev) => prev.filter((f) => f.id !== id));
    } catch {
      // ignore
    }
  };

  const handleRunNightSummary = async () => {
    if (runningNight) return;
    setRunningNight(true);
    setNightError(null);
    try {
      const report = await api.runNightSummary();
      setNightReport(report);
    } catch (err) {
      setNightError(
        err instanceof Error ? err.message : 'Night summary failed',
      );
    } finally {
      setRunningNight(false);
    }
  };

  return (
    <div className="h-full min-h-0 flex overflow-hidden">
      {/* Main Memory Explorer */}
      <div className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
        <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] backdrop-blur-xl bg-white/55 dark:bg-white/[0.02] flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 min-w-0 overflow-x-auto">
            <div className="flex items-center gap-1 rounded-xl bg-black/[0.04] dark:bg-white/[0.04] border border-black/[0.05] dark:border-white/[0.06] p-1 shrink-0">
              {(
                [
                  { id: 'active', label: 'Active' },
                  { id: 'trash', label: 'Trash' },
                  { id: 'questions', label: 'Open Questions' },
                  { id: 'graph', label: 'Graph' },
                ] as const
              ).map((t) => (
                <button
                  key={t.id}
                  onClick={() => setSubTab(t.id)}
                  className={`h-7 px-2.5 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                    subTab === t.id
                      ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                      : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                  }`}
                >
                  {t.label}
                </button>
              ))}
            </div>

            {subTab === 'active' && (
              <div className="flex items-center gap-1 rounded-xl bg-black/[0.04] dark:bg-white/[0.04] border border-black/[0.05] dark:border-white/[0.06] p-1 shrink-0">
                {DRAWERS.map((d) => (
                  <button
                    key={d.id}
                    onClick={() => setDrawer(d.id)}
                    className={`h-7 px-2.5 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                      drawer === d.id
                        ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                        : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
                    }`}
                  >
                    {d.label}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="flex items-center gap-2 shrink-0">
            <button
              onClick={handleRunNightSummary}
              disabled={runningNight}
              className="h-9 flex items-center gap-1.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium px-3 transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
            >
              <Moon className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
              {runningNight ? 'Running…' : 'Run Night Summary'}
            </button>
            <button
              onClick={() => setImportOpen(true)}
              className="h-9 flex items-center gap-1.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium px-3 transition-all duration-150 active:scale-[0.98] cursor-pointer"
            >
              <FileUp className="w-3.5 h-3.5 text-emerald-500" />
              Import Notes
            </button>
            <button
              onClick={() => {
                setEditingMemory(null);
                setCreateOpen(true);
              }}
              className="h-9 flex items-center gap-1.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium px-3.5 transition-all duration-150 active:scale-[0.98] cursor-pointer"
            >
              <Plus className="w-3.5 h-3.5" />
              Add Memory
            </button>
          </div>
        </header>

        {(nightReport || nightError) && (
          <div className="px-6 py-2 border-b border-black/[0.06] dark:border-white/[0.06] bg-black/[0.02] dark:bg-white/[0.02] flex items-center justify-between text-xs shrink-0">
            {nightError ? (
              <span className="text-rose-500">{nightError}</span>
            ) : nightReport ? (
              <div className="flex items-center gap-4 text-zinc-600 dark:text-zinc-300">
                <span className="font-medium text-zinc-900 dark:text-white">
                  Last Night Summary
                </span>
                <span>Projects indexed: {nightReport.projects_indexed}</span>
                <span>Summaries written: {nightReport.summaries_written}</span>
                <span>Duplicates: {nightReport.duplicate_memories}</span>
                {(nightReport.self_tests_total ?? 0) > 0 && (
                  <span>
                    Recall self-tests: {nightReport.self_tests_passed ?? 0} /{' '}
                    {nightReport.self_tests_total}
                  </span>
                )}
                {nightReport.finished_at && (
                  <span className="text-zinc-400">
                    {new Date(nightReport.finished_at).toLocaleString()}
                  </span>
                )}
              </div>
            ) : null}
          </div>
        )}

        {/* Hybrid Search Bar (Active tab only) */}
        {subTab === 'active' && (
          <form
            onSubmit={handleSearch}
            className="px-6 py-3 shrink-0 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center gap-2"
          >
            <div className="relative flex-1">
              <Search className="w-3.5 h-3.5 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="Hybrid semantic + keyword memory search…"
                className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] pl-9 pr-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              />
            </div>
            <button
              type="submit"
              className="h-9 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium transition-all duration-150 cursor-pointer"
            >
              Search
            </button>
          </form>
        )}

        {/* Sub-tab Body */}
        {subTab === 'active' && (
          <div className="flex-1 min-h-0 overflow-y-auto p-6">
            {memories.length === 0 ? (
              <div className="text-center py-16 text-xs text-zinc-500">
                No memories found in this drawer.
              </div>
            ) : (
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
                {memories.map((m) => (
                  <div
                    key={m.id}
                    className="p-4 space-y-2 transition-all duration-150 hover:bg-black/[0.015] dark:hover:bg-white/[0.02]"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="text-[10px] uppercase font-semibold px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-800 dark:text-zinc-200">
                          {m.drawer_kind}
                        </span>
                        <span className="text-[10px] px-2 py-0.5 rounded-md bg-black/[0.04] dark:bg-white/[0.06] text-zinc-500">
                          {m.layer}
                        </span>
                        {m.topic_key && (
                          <span className="text-xs font-mono text-zinc-400">
                            #{m.topic_key}
                          </span>
                        )}
                        <span className="text-[10px] text-zinc-400">
                          v{m.version} · imp {m.importance} · {m.trust}
                        </span>
                      </div>

                      <div className="flex items-center gap-1">
                        <button
                          onClick={() => openWhere(m)}
                          className="p-1 text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
                          title="Provenance"
                        >
                          <MapPin className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={() => openVersions(m)}
                          className="p-1 text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
                          title="Version history"
                        >
                          <History className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={() => {
                            setEditingMemory(m);
                            setCreateOpen(true);
                          }}
                          className="p-1 text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
                          title="Edit"
                        >
                          <Edit3 className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={() => handleDeleteMemory(m.id)}
                          className="p-1 text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                          title="Delete"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>

                    <p className="text-sm text-zinc-800 dark:text-zinc-200 whitespace-pre-wrap leading-relaxed">
                      {m.content}
                    </p>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {subTab === 'trash' && (
          <div className="flex-1 min-h-0 overflow-y-auto p-6">
            {trashMemories.length === 0 ? (
              <div className="text-center py-16 text-xs text-zinc-500">
                Trash is empty.
              </div>
            ) : (
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
                {trashMemories.map((m) => (
                  <div
                    key={m.id}
                    className="p-4 space-y-2 transition-all duration-150"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="text-[10px] uppercase font-semibold px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-600 dark:text-zinc-300">
                          {m.drawer_kind}
                        </span>
                        {m.topic_key && (
                          <span className="text-xs font-mono text-zinc-400">
                            #{m.topic_key}
                          </span>
                        )}
                      </div>
                      <div className="flex items-center gap-2">
                        <button
                          onClick={() => handleRestoreMemory(m.id)}
                          className="h-8 inline-flex items-center gap-1 px-2.5 rounded-lg bg-emerald-600/15 hover:bg-emerald-600/25 text-emerald-600 dark:text-emerald-400 text-xs font-medium transition-all duration-150 cursor-pointer"
                        >
                          <RotateCcw className="w-3 h-3" />
                          Restore
                        </button>
                        <button
                          onClick={() => handlePurgeMemory(m.id)}
                          className="h-8 inline-flex items-center gap-1 px-2.5 rounded-lg bg-rose-600/15 hover:bg-rose-600/25 text-rose-600 dark:text-rose-400 text-xs font-medium transition-all duration-150 cursor-pointer"
                        >
                          <Trash2 className="w-3 h-3" />
                          Purge
                        </button>
                      </div>
                    </div>
                    <p className="text-sm text-zinc-700 dark:text-zinc-300 whitespace-pre-wrap leading-relaxed">
                      {m.content}
                    </p>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {subTab === 'questions' && (
          <div className="flex-1 min-h-0 overflow-y-auto p-6 space-y-4">
            <form onSubmit={handleCreateQuestion} className="flex gap-2">
              <input
                value={newQuestion}
                onChange={(e) => setNewQuestion(e.target.value)}
                placeholder="Record an open question to resolve later…"
                className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              />
              <button
                type="submit"
                className="h-9 px-3.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
              >
                Add Question
              </button>
            </form>

            {questions.length === 0 ? (
              <div className="text-center py-12 text-xs text-zinc-500">
                No open questions.
              </div>
            ) : (
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
                {questions.map((q) => (
                  <div key={q.id} className="p-4 space-y-2.5">
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex items-start gap-2">
                        <HelpCircle className="w-4 h-4 text-amber-500 shrink-0 mt-0.5" />
                        <p className="text-sm font-medium text-zinc-800 dark:text-zinc-200">
                          {q.question}
                        </p>
                      </div>
                      <span className="text-[10px] text-zinc-400 shrink-0">
                        {new Date(q.created_at).toLocaleDateString()}
                      </span>
                    </div>
                    <div className="flex gap-2">
                      <input
                        value={questionAnswers[q.id] || ''}
                        onChange={(e) =>
                          setQuestionAnswers((prev) => ({
                            ...prev,
                            [q.id]: e.target.value,
                          }))
                        }
                        placeholder="Type answer to save as verified memory…"
                        className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
                      />
                      <button
                        type="button"
                        onClick={() => handleAnswerQuestion(q.id)}
                        disabled={!(questionAnswers[q.id] || '').trim()}
                        className="h-9 inline-flex items-center gap-1 px-3 rounded-xl bg-emerald-600/90 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-medium transition-all duration-150 cursor-pointer"
                      >
                        <Check className="w-3.5 h-3.5" />
                        Save Fact
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {subTab === 'graph' && (
          <div className="flex-1 min-h-0 overflow-y-auto p-6 space-y-5">
            <div className="flex items-center gap-4 text-xs text-zinc-500">
              <span className="inline-flex items-center gap-1.5 font-medium text-zinc-700 dark:text-zinc-300">
                <Share2 className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
                Memory Knowledge Graph
              </span>
              <span>Nodes: {graphData?.nodes?.length ?? 0}</span>
              <span>Edges: {graphData?.edges?.length ?? 0}</span>
            </div>

            {!graphData || (graphData.nodes.length === 0 && graphData.edges.length === 0) ? (
              <div className="text-center py-12 text-xs text-zinc-500">
                No graph entities or edges recorded yet.
              </div>
            ) : (
              <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
                <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
                  <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                    Nodes ({graphData.nodes.length})
                  </h3>
                  <div className="flex flex-wrap gap-1.5">
                    {graphData.nodes.map((n) => (
                      <span
                        key={`${n.type}:${n.id}`}
                        className={`inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs ${
                          n.type === 'entity'
                            ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                            : 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-800 dark:text-zinc-200'
                        }`}
                      >
                        <span className="text-[10px] uppercase opacity-75">
                          {n.type}
                        </span>
                        <span className="font-mono">{n.label}</span>
                      </span>
                    ))}
                  </div>
                </div>

                <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] p-5 space-y-3">
                  <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                    Linked Edges ({graphData.edges.length})
                  </h3>
                  <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06] max-h-96 overflow-y-auto">
                    {graphData.edges.map((e) => (
                      <div
                        key={e.id}
                        className="flex items-center justify-between gap-2 py-2 text-xs"
                      >
                        <div className="flex items-center gap-1.5 min-w-0 font-mono">
                          <span className="truncate text-zinc-900 dark:text-zinc-100">{e.source}</span>
                          <span className="text-zinc-400">—[{e.relation}]→</span>
                          <span className="truncate text-emerald-500">{e.target}</span>
                        </div>
                        <span className="text-[10px] text-zinc-400 shrink-0">
                          w:{e.weight}
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Right Panel: Pinned Facts & Handoffs */}
      <aside className="w-80 shrink-0 border-l border-black/[0.06] dark:border-white/[0.06] bg-white/40 dark:bg-white/[0.02] backdrop-blur-xl overflow-y-auto min-h-0 p-4 space-y-6">
        <div>
          <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5 mb-2.5">
            <Pin className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
            Pinned Facts
          </h3>
          <form onSubmit={handleAddPinnedFact} className="flex gap-1.5 mb-2.5">
            <input
              value={newFact}
              onChange={(e) => setNewFact(e.target.value)}
              placeholder="Pin an invariant fact…"
              className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
            />
            <button
              type="submit"
              className="h-9 px-3 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
            >
              Pin
            </button>
          </form>

          <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06]">
            {pinnedFacts.map((f) => (
              <div
                key={f.id}
                className="group flex items-start justify-between gap-2 py-2.5 text-xs"
              >
                <span className="text-zinc-700 dark:text-zinc-200">{f.content}</span>
                <button
                  onClick={() => handleDeletePinnedFact(f.id)}
                  className="opacity-0 group-hover:opacity-100 text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                >
                  <Trash2 className="w-3 h-3" />
                </button>
              </div>
            ))}
          </div>
        </div>

        <div>
          <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5 mb-2.5">
            <ArrowRightLeft className="w-3.5 h-3.5 text-amber-500" />
            Handoffs Timeline
          </h3>
          {handoffs.length === 0 ? (
            <p className="text-xs text-zinc-500">No handoffs yet.</p>
          ) : (
            <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] border-t border-black/[0.06] dark:border-white/[0.06]">
              {handoffs.map((h) => (
                <div key={h.id} className="py-2.5 text-xs space-y-1">
                  <div className="flex items-center justify-between text-[10px] text-zinc-400">
                    <span className="uppercase font-medium">
                      {h.scope_kind}
                    </span>
                    <span>{new Date(h.created_at).toLocaleString()}</span>
                  </div>
                  <div className="text-zinc-600 dark:text-zinc-300 font-mono text-[11px]">
                    {h.scope_id}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </aside>

      {/* Create / Edit Memory Modal */}
      {createOpen && (
        <MemoryModal
          memory={editingMemory}
          onClose={() => setCreateOpen(false)}
          onSaved={() => {
            setCreateOpen(false);
            loadMemories();
          }}
        />
      )}

      {/* Version History Modal */}
      {versionsModal && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
          onClick={() => setVersionsModal(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-5 space-y-3 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">Version History</h3>
              <button
                onClick={() => setVersionsModal(null)}
                className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="max-h-80 overflow-y-auto divide-y divide-black/[0.06] dark:divide-white/[0.06]">
              {versionsModal.versions.map((v) => (
                <div key={v.id} className="py-3 text-xs space-y-1">
                  <div className="flex justify-between text-zinc-400">
                    <span>
                      v{v.version} by {v.changed_by}
                    </span>
                    <span>{new Date(v.created_at).toLocaleString()}</span>
                  </div>
                  <p className="text-zinc-800 dark:text-zinc-200">{v.content}</p>
                  {v.reason && (
                    <p className="text-[11px] text-zinc-500">
                      Reason: {v.reason}
                    </p>
                  )}
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {/* Where Modal */}
      {whereModal && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
          onClick={() => setWhereModal(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-md rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-5 space-y-3 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold">Memory Provenance</h3>
              <button
                onClick={() => setWhereModal(null)}
                className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <pre className="text-xs font-mono bg-zinc-950/90 text-zinc-200 p-3 rounded-xl overflow-x-auto">
              {JSON.stringify(whereModal, null, 2)}
            </pre>
          </div>
        </div>
      )}

      {/* Import Notes Modal */}
      {importOpen && (
        <ImportNotesModal
          onClose={() => setImportOpen(false)}
          onImported={() => {
            refreshCounts();
          }}
        />
      )}
    </div>
  );
};

const ImportNotesModal: React.FC<{
  onClose: () => void;
  onImported: () => void;
}> = ({ onClose, onImported }) => {
  const [format, setFormat] = useState<'markdown' | 'claude-code' | 'codex' | 'chatgpt'>('markdown');
  const [drawerKind, setDrawerKind] = useState<DrawerKind>('owner');
  const [drawerKey, setDrawerKey] = useState('');
  const [source, setSource] = useState('notes-import');
  const [text, setText] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [report, setReport] = useState<ImportReport | null>(null);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!text.trim() || submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      const res =
        format === 'markdown'
          ? await api.importNotes({
              drawer_kind: drawerKind,
              drawer_key: drawerKey.trim() || 'default',
              source: source.trim() || 'notes-import',
              text,
            })
          : await api.importHistory({
              drawer_kind: drawerKind,
              drawer_key: drawerKey.trim() || 'default',
              format,
              data: text,
            });
      setReport(res);
      onImported();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Import failed');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-lg rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-6 space-y-4 shadow-2xl transition-all duration-150"
      >
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">Import Notes or History</h2>
          <button
            type="button"
            onClick={onClose}
            className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <p className="text-xs text-zinc-500">
          Paste Markdown notes or exported coding assistant history. Secrets are redacted and pending proposals are created in Approvals for review.
        </p>

        <div className="grid grid-cols-2 gap-3">
          <select
            value={format}
            onChange={(e) =>
              setFormat(
                e.target.value as 'markdown' | 'claude-code' | 'codex' | 'chatgpt',
              )
            }
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          >
            <option value="markdown">Markdown Notes</option>
            <option value="claude-code">Claude Code History</option>
            <option value="codex">Codex History</option>
            <option value="chatgpt">ChatGPT Export</option>
          </select>
          <select
            value={drawerKind}
            onChange={(e) => setDrawerKind(e.target.value as DrawerKind)}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          >
            <option value="owner">owner</option>
            <option value="project">project</option>
            <option value="experience">experience</option>
            <option value="task">task</option>
            <option value="people">people</option>
          </select>
          <input
            placeholder="drawer_key (e.g. default)"
            value={drawerKey}
            onChange={(e) => setDrawerKey(e.target.value)}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          />
          <input
            placeholder="source label"
            value={source}
            disabled={format !== 'markdown'}
            onChange={(e) => setSource(e.target.value)}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs disabled:opacity-40 focus:outline-none focus:ring-2 focus:ring-white/20"
          />
        </div>

        <textarea
          required
          rows={7}
          placeholder="# Notes&#10;&#10;Paste Markdown or chat excerpts…"
          value={text}
          onChange={(e) => setText(e.target.value)}
          className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
        />

        {error && (
          <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
            {error}
          </div>
        )}

        {report && (
          <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-500">
            Created {report.proposals_created} review{' '}
            {report.proposals_created === 1 ? 'proposal' : 'proposals'} in
            Approvals ({report.secrets_redacted} secrets redacted).
          </div>
        )}

        <div className="flex justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            className="h-9 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] text-xs font-medium hover:bg-black/[0.04] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer"
          >
            Close
          </button>
          <button
            type="submit"
            disabled={submitting}
            className="h-9 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
          >
            {submitting ? 'Importing…' : 'Create Proposals'}
          </button>
        </div>
      </form>
    </div>
  );
};

const MemoryModal: React.FC<{
  memory: Memory | null;
  onClose: () => void;
  onSaved: () => void;
}> = ({ memory, onClose, onSaved }) => {
  const [drawerKind, setDrawerKind] = useState<DrawerKind>(
    memory?.drawer_kind || 'owner',
  );
  const [drawerKey, setDrawerKey] = useState(memory?.drawer_key || '');
  const [topicKey, setTopicKey] = useState(memory?.topic_key || '');
  const [layer, setLayer] = useState<MemoryLayer>(memory?.layer || 'factual');
  const [importance, setImportance] = useState(memory?.importance ?? 5);
  const [content, setContent] = useState(memory?.content || '');
  const [reason, setReason] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!content.trim()) return;
    if (memory) {
      await api.updateMemory(memory.id, {
        content: content.trim(),
        importance,
        topic_key: topicKey,
        reason: reason || 'Updated from Memory UI',
      });
    } else {
      await api.createMemory({
        drawer_kind: drawerKind,
        drawer_key: drawerKey,
        topic_key: topicKey,
        layer,
        importance,
        content: content.trim(),
      });
    }
    onSaved();
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-lg rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-6 space-y-4 shadow-2xl transition-all duration-150"
      >
        <h2 className="text-sm font-semibold">
          {memory ? 'Edit Memory' : 'Create Memory'}
        </h2>

        {!memory && (
          <div className="grid grid-cols-2 gap-3">
            <select
              value={drawerKind}
              onChange={(e) => setDrawerKind(e.target.value as DrawerKind)}
              className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
            >
              <option value="owner">owner</option>
              <option value="project">project</option>
              <option value="experience">experience</option>
              <option value="task">task</option>
              <option value="people">people</option>
            </select>

            <select
              value={layer}
              onChange={(e) => setLayer(e.target.value as MemoryLayer)}
              className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
            >
              <option value="factual">factual</option>
              <option value="experiential">experiential</option>
              <option value="working">working</option>
            </select>
          </div>
        )}

        <div className="grid grid-cols-3 gap-3">
          <input
            placeholder="drawer_key"
            value={drawerKey}
            disabled={Boolean(memory)}
            onChange={(e) => setDrawerKey(e.target.value)}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs disabled:opacity-40 focus:outline-none focus:ring-2 focus:ring-white/20"
          />
          <input
            placeholder="topic_key"
            value={topicKey}
            onChange={(e) => setTopicKey(e.target.value)}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          />
          <input
            type="number"
            min={1}
            max={10}
            value={importance}
            onChange={(e) => setImportance(Number(e.target.value))}
            className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          />
        </div>

        <textarea
          required
          rows={4}
          placeholder="Memory content…"
          value={content}
          onChange={(e) => setContent(e.target.value)}
          className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
        />

        {memory && (
          <input
            placeholder="Change reason (optional)"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
          />
        )}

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
            Save
          </button>
        </div>
      </form>
    </div>
  );
};
