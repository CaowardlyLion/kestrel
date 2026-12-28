import React, { useEffect, useState } from 'react';
import {
  Plus,
  Users,
  Trash2,
  Play,
  CheckCircle2,
  ArrowRight,
  X,
  Bot,
  User,
} from 'lucide-react';
import { api } from '../api/client';
import type { Meeting } from '../api/types';
import { useAppStore } from '../stores/appStore';

export const MeetingsPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);
  const setActiveView = useAppStore((s) => s.setActiveView);

  const [meetings, setMeetings] = useState<Meeting[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [activeMeeting, setActiveMeeting] = useState<Meeting | null>(null);
  const [createOpen, setCreateOpen] = useState(false);

  const [prompt, setPrompt] = useState('');
  const [runningRound, setRunningRound] = useState(false);
  const [roundError, setRoundError] = useState<string | null>(null);

  const [promotingId, setPromotingId] = useState<string | null>(null);
  const [assignByDecision, setAssignByDecision] = useState<Record<string, string>>({});

  useEffect(() => {
    loadMeetings();
  }, []);

  useEffect(() => {
    if (selectedId) {
      loadMeeting(selectedId);
    } else {
      setActiveMeeting(null);
    }
  }, [selectedId]);

  const loadMeetings = async () => {
    try {
      const list = await api.listMeetings();
      const arr = Array.isArray(list) ? list : [];
      setMeetings(arr);
      if (!selectedId && arr.length > 0) {
        setSelectedId(arr[0].id);
      }
    } catch {
      setMeetings([]);
    }
  };

  const loadMeeting = async (id: string) => {
    try {
      const m = await api.getMeeting(id);
      setActiveMeeting(m);
    } catch {
      setActiveMeeting(null);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteMeeting(id);
      const next = meetings.filter((m) => m.id !== id);
      setMeetings(next);
      if (selectedId === id) {
        setSelectedId(next[0]?.id ?? null);
      }
    } catch {
      // ignore
    }
  };

  const handleRunRound = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeMeeting || !prompt.trim() || runningRound) return;
    setRunningRound(true);
    setRoundError(null);
    try {
      const updated = await api.runMeetingRound(activeMeeting.id, prompt.trim());
      setActiveMeeting(updated);
      setPrompt('');
      setMeetings((prev) =>
        prev.map((m) => (m.id === updated.id ? updated : m)),
      );
    } catch (err) {
      setRoundError(
        err instanceof Error ? err.message : 'Failed to run meeting round',
      );
    } finally {
      setRunningRound(false);
    }
  };

  const handlePromoteDecision = async (decisionId: string) => {
    if (!activeMeeting || promotingId) return;
    setPromotingId(decisionId);
    try {
      const defaultAgent = activeMeeting.participant_ids[0] || '';
      const agentId = assignByDecision[decisionId] ?? defaultAgent;
      await api.promoteMeetingDecision(activeMeeting.id, decisionId, agentId);
      await loadMeeting(activeMeeting.id);
    } catch (err) {
      setRoundError(
        err instanceof Error ? err.message : 'Failed to promote decision',
      );
    } finally {
      setPromotingId(null);
    }
  };

  const agentNameById = (id: string) =>
    agents.find((a) => a.id === id)?.name || id;

  const projectNameById = (id?: string) =>
    id ? projects.find((p) => p.id === id)?.name || id : null;

  return (
    <div className="h-full flex overflow-hidden">
      {/* Left Meeting List */}
      <aside className="w-64 shrink-0 border-r border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 flex flex-col">
        <div className="p-3 border-b border-zinc-200 dark:border-zinc-800/80">
          <button
            onClick={() => setCreateOpen(true)}
            className="w-full flex items-center justify-center gap-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium py-2 px-3 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Meeting
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-2 space-y-1">
          {meetings.length === 0 ? (
            <p className="text-xs text-zinc-500 px-3 py-4">
              No meetings yet.
            </p>
          ) : (
            meetings.map((m) => (
              <div
                key={m.id}
                onClick={() => setSelectedId(m.id)}
                className={`group flex items-center justify-between px-3 py-2.5 rounded-lg text-xs cursor-pointer ${
                  m.id === selectedId
                    ? 'bg-indigo-500/12 text-indigo-600 dark:text-indigo-400 font-medium'
                    : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/50'
                }`}
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5 truncate">
                    <Users className="w-3.5 h-3.5 shrink-0" />
                    <span className="truncate">{m.title}</span>
                  </div>
                  <div className="text-[10px] text-zinc-400 truncate mt-0.5">
                    {m.participant_ids?.length || 0} agents ·{' '}
                    {m.decisions?.length || 0} decisions
                  </div>
                </div>
                <button
                  onClick={(e) => {
                    e.stopPropagation();
                    handleDelete(m.id);
                  }}
                  className="opacity-0 group-hover:opacity-100 p-1 hover:text-red-500 cursor-pointer"
                  title="Delete meeting"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            ))
          )}
        </div>
      </aside>

      {/* Main Discussion Room */}
      {!activeMeeting ? (
        <div className="flex-1 flex items-center justify-center text-xs text-zinc-500">
          Select or create a multi-agent meeting.
        </div>
      ) : (
        <div className="flex-1 min-w-0 flex overflow-hidden">
          {/* Transcript + Round Runner */}
          <div className="flex-1 min-w-0 flex flex-col overflow-hidden">
            <header className="shrink-0 px-6 py-3 border-b border-zinc-200 dark:border-zinc-800/80 flex items-center justify-between gap-4">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <h1 className="text-sm font-semibold truncate">
                    {activeMeeting.title}
                  </h1>
                  {activeMeeting.project_id && (
                    <span className="text-[10px] px-2 py-0.5 rounded bg-indigo-500/15 text-indigo-500">
                      {projectNameById(activeMeeting.project_id)}
                    </span>
                  )}
                </div>
                {activeMeeting.topic && (
                  <p className="text-xs text-zinc-500 truncate mt-0.5">
                    {activeMeeting.topic}
                  </p>
                )}
              </div>

              <div className="flex items-center gap-1.5 flex-wrap justify-end">
                {(activeMeeting.participant_ids || []).map((pid) => (
                  <span
                    key={pid}
                    className="text-[11px] px-2 py-0.5 rounded-full border border-zinc-200 dark:border-zinc-700 text-zinc-600 dark:text-zinc-300"
                  >
                    {agentNameById(pid)}
                  </span>
                ))}
              </div>
            </header>

            <div className="flex-1 overflow-y-auto p-6 space-y-3">
              {(!activeMeeting.messages || activeMeeting.messages.length === 0) ? (
                <div className="text-center py-16 text-xs text-zinc-500">
                  No messages yet. Enter a prompt below and click "Run Round" to have each participating agent respond in sequence.
                </div>
              ) : (
                activeMeeting.messages.map((msg) => {
                  const isUser = msg.speaker_type === 'user';
                  return (
                    <div
                      key={msg.id}
                      className={`rounded-xl border p-4 space-y-1.5 ${
                        isUser
                          ? 'border-indigo-500/30 bg-indigo-500/8'
                          : 'border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900'
                      }`}
                    >
                      <div className="flex items-center justify-between text-xs">
                        <span className="font-semibold flex items-center gap-1.5">
                          {isUser ? (
                            <User className="w-3.5 h-3.5 text-indigo-500" />
                          ) : (
                            <Bot className="w-3.5 h-3.5 text-emerald-500" />
                          )}
                          {msg.agent_name || (isUser ? 'You' : 'Agent')}
                        </span>
                        <span className="text-[10px] text-zinc-400">
                          {new Date(msg.created_at).toLocaleTimeString()}
                        </span>
                      </div>
                      <p className="text-sm text-zinc-800 dark:text-zinc-200 whitespace-pre-wrap">
                        {msg.content}
                      </p>
                    </div>
                  );
                })
              )}
            </div>

            {roundError && (
              <div className="mx-6 mb-2 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-500">
                {roundError}
              </div>
            )}

            <form
              onSubmit={handleRunRound}
              className="shrink-0 p-4 border-t border-zinc-200 dark:border-zinc-800/80 flex items-center gap-2"
            >
              <input
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder="Ask the room a question or propose a topic for this round…"
                disabled={runningRound}
                className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-xs"
              />
              <button
                type="submit"
                disabled={runningRound || !prompt.trim()}
                className="flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium cursor-pointer disabled:opacity-50"
              >
                <Play className="w-3.5 h-3.5" />
                {runningRound ? 'Running Round…' : 'Run Round'}
              </button>
            </form>
          </div>

          {/* Right Panel: Extracted Decisions */}
          <aside className="w-80 shrink-0 border-l border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 overflow-y-auto p-4 space-y-3">
            <div className="flex items-center justify-between">
              <h2 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5">
                <CheckCircle2 className="w-3.5 h-3.5 text-emerald-500" />
                Extracted Decisions
              </h2>
              <span className="text-[10px] font-mono text-zinc-400">
                {activeMeeting.decisions?.length || 0}
              </span>
            </div>

            {(!activeMeeting.decisions || activeMeeting.decisions.length === 0) ? (
              <p className="text-xs text-zinc-500">
                Decisions and action items from agent replies will appear here after running a round.
              </p>
            ) : (
              <div className="space-y-2.5">
                {activeMeeting.decisions.map((d) => {
                  const promoted = Boolean(d.task_id) || d.status === 'promoted';
                  const selectedAgent =
                    assignByDecision[d.id] ??
                    activeMeeting.participant_ids?.[0] ??
                    '';

                  return (
                    <div
                      key={d.id}
                      className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-3 space-y-2 text-xs"
                    >
                      <p className="text-zinc-800 dark:text-zinc-200">
                        {d.text}
                      </p>

                      {promoted ? (
                        <div className="flex items-center justify-between pt-1">
                          <span className="text-[10px] uppercase font-semibold px-2 py-0.5 rounded bg-emerald-500/15 text-emerald-500">
                            Promoted
                          </span>
                          <button
                            onClick={() => setActiveView('board')}
                            className="flex items-center gap-1 text-[11px] text-indigo-500 hover:underline cursor-pointer"
                          >
                            View on Board
                            <ArrowRight className="w-3 h-3" />
                          </button>
                        </div>
                      ) : (
                        <div className="flex items-center gap-1.5 pt-1">
                          <select
                            value={selectedAgent}
                            onChange={(e) =>
                              setAssignByDecision((prev) => ({
                                ...prev,
                                [d.id]: e.target.value,
                              }))
                            }
                            className="flex-1 min-w-0 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-2 py-1 text-[11px]"
                          >
                            <option value="">Unassigned</option>
                            {agents.map((a) => (
                              <option key={a.id} value={a.id}>
                                {a.name}
                              </option>
                            ))}
                          </select>
                          <button
                            onClick={() => handlePromoteDecision(d.id)}
                            disabled={promotingId === d.id}
                            className="px-2.5 py-1 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium cursor-pointer shrink-0 disabled:opacity-50"
                          >
                            {promotingId === d.id ? 'Promoting…' : 'Promote to Task'}
                          </button>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </aside>
        </div>
      )}

      {createOpen && (
        <CreateMeetingModal
          agents={agents}
          projects={projects}
          onClose={() => setCreateOpen(false)}
          onCreated={(m) => {
            setCreateOpen(false);
            setMeetings((prev) => [m, ...prev]);
            setSelectedId(m.id);
          }}
        />
      )}
    </div>
  );
};

const CreateMeetingModal: React.FC<{
  agents: { id: string; name: string; role: string }[];
  projects: { id: string; name: string }[];
  onClose: () => void;
  onCreated: (m: Meeting) => void;
}> = ({ agents, projects, onClose, onCreated }) => {
  const [title, setTitle] = useState('');
  const [topic, setTopic] = useState('');
  const [projectId, setProjectId] = useState('');
  const [selectedAgents, setSelectedAgents] = useState<string[]>(() =>
    agents.slice(0, 2).map((a) => a.id),
  );
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const toggleAgent = (id: string) => {
    setSelectedAgents((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() || selectedAgents.length === 0 || submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      const created = await api.createMeeting({
        title: title.trim(),
        topic: topic.trim(),
        project_id: projectId || undefined,
        participant_ids: selectedAgents,
      });
      onCreated(created);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create meeting');
    } finally {
      setSubmitting(false);
    }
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
          <h2 className="text-sm font-semibold">New Multi-Agent Meeting</h2>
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
          placeholder="Meeting title (e.g. Architecture Review)"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm"
        />

        <textarea
          rows={2}
          placeholder="Topic / agenda (optional)"
          value={topic}
          onChange={(e) => setTopic(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm"
        />

        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-xs"
        >
          <option value="">No project (global)</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>

        <div className="space-y-1.5">
          <div className="text-xs font-medium text-zinc-500">
            Participating Agents
          </div>
          {agents.length === 0 ? (
            <p className="text-xs text-zinc-400">No agents available.</p>
          ) : (
            <div className="flex flex-wrap gap-1.5">
              {agents.map((a) => {
                const active = selectedAgents.includes(a.id);
                return (
                  <button
                    key={a.id}
                    type="button"
                    onClick={() => toggleAgent(a.id)}
                    className={`px-2.5 py-1 rounded-full text-xs border cursor-pointer transition-colors ${
                      active
                        ? 'border-indigo-500 bg-indigo-500/15 text-indigo-500 font-medium'
                        : 'border-zinc-300 dark:border-zinc-700 text-zinc-500 hover:border-zinc-400'
                    }`}
                  >
                    {a.name}
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {error && (
          <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-500">
            {error}
          </div>
        )}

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
            disabled={submitting || selectedAgents.length === 0}
            className="px-4 py-1.5 rounded-lg bg-indigo-600 text-white text-xs font-medium cursor-pointer disabled:opacity-50"
          >
            {submitting ? 'Creating…' : 'Create Meeting'}
          </button>
        </div>
      </form>
    </div>
  );
};
