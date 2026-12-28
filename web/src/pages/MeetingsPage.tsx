import React, { useEffect, useRef, useState } from 'react';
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
  Loader2,
} from 'lucide-react';
import { api } from '../api/client';
import type { Meeting, MeetingMessage } from '../api/types';
import { useAppStore } from '../stores/appStore';
import { MarkdownView } from '../components/MarkdownView';

export const MeetingsPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);
  const setActiveView = useAppStore((s) => s.setActiveView);

  const [meetings, setMeetings] = useState<Meeting[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [activeMeeting, setActiveMeeting] = useState<Meeting | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const [prompt, setPrompt] = useState('');
  const [runningRound, setRunningRound] = useState(false);
  const [roundError, setRoundError] = useState<string | null>(null);
  const [liveTurn, setLiveTurn] = useState<{
    agent_id: string;
    agent_name: string;
    content: string;
  } | null>(null);
  const [updatingParticipants, setUpdatingParticipants] = useState(false);

  const [promotingId, setPromotingId] = useState<string | null>(null);
  const [assignByDecision, setAssignByDecision] = useState<Record<string, string>>({});

  const transcriptEndRef = useRef<HTMLDivElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (liveTurn || runningRound) {
      transcriptEndRef.current?.scrollIntoView({ behavior: 'smooth' });
    }
  }, [liveTurn, runningRound, activeMeeting?.messages?.length]);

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
    } catch (err) {
      setMeetings([]);
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to load meetings',
      );
    }
  };

  const loadMeeting = async (id: string) => {
    try {
      const m = await api.getMeeting(id);
      setActiveMeeting(m);
    } catch (err) {
      setActiveMeeting(null);
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to load meeting details',
      );
    }
  };

  const handleDelete = async (id: string) => {
    setErrorMsg(null);
    try {
      await api.deleteMeeting(id);
      const next = meetings.filter((m) => m.id !== id);
      setMeetings(next);
      if (selectedId === id) {
        setSelectedId(next[0]?.id ?? null);
      }
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to delete meeting',
      );
    }
  };

  const handleToggleParticipant = async (agentId: string) => {
    if (!activeMeeting || runningRound || updatingParticipants) return;
    const current = activeMeeting.participant_ids || [];
    const exists = current.includes(agentId);
    if (exists && current.length <= 1) {
      setRoundError('At least one participating agent is required.');
      return;
    }
    const nextIds = exists
      ? current.filter((id) => id !== agentId)
      : [...current, agentId];
    setUpdatingParticipants(true);
    setRoundError(null);
    try {
      const updated = await api.updateMeetingParticipants(
        activeMeeting.id,
        nextIds,
      );
      const merged: Meeting = updated?.id
        ? updated
        : { ...activeMeeting, participant_ids: nextIds };
      setActiveMeeting(merged);
      setMeetings((prev) =>
        prev.map((m) => (m.id === merged.id ? merged : m)),
      );
    } catch (err) {
      setRoundError(
        err instanceof Error ? err.message : 'Failed to update participants',
      );
    } finally {
      setUpdatingParticipants(false);
    }
  };

  const handleRunRound = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeMeeting || runningRound) return;
    const trimmedPrompt = prompt.trim();
    setRunningRound(true);
    setRoundError(null);
    setLiveTurn(null);
    setPrompt('');

    if (trimmedPrompt) {
      const optimisticUserMsg: MeetingMessage = {
        id: `local-user-${Date.now()}`,
        speaker_type: 'user',
        agent_name: 'You',
        content: trimmedPrompt,
        created_at: new Date().toISOString(),
      };
      setActiveMeeting((prev) =>
        prev
          ? { ...prev, messages: [...(prev.messages || []), optimisticUserMsg] }
          : prev,
      );
    }

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      let receivedFinalMeeting = false;
      await api.streamMeetingRound(
        activeMeeting.id,
        trimmedPrompt,
        (ev) => {
          const d = ev.data ?? {};
          if (ev.event === 'agent_start') {
            const agentId = String(d.agent_id ?? '');
            const agentName = String(
              d.agent_name ?? agentNameById(agentId) ?? 'Agent',
            );
            setLiveTurn({ agent_id: agentId, agent_name: agentName, content: '' });
          } else if (ev.event === 'delta') {
            const chunk = String(d.delta ?? d.text ?? d.content ?? '');
            setLiveTurn((prev) =>
              prev
                ? { ...prev, content: prev.content + chunk }
                : {
                    agent_id: String(d.agent_id ?? ''),
                    agent_name: agentNameById(String(d.agent_id ?? '')),
                    content: chunk,
                  },
            );
          } else if (ev.event === 'agent_done') {
            setLiveTurn(null);
            const msg = d.message as MeetingMessage | undefined;
            if (msg && msg.id) {
              setActiveMeeting((prev) => {
                if (!prev) return prev;
                const existing = prev.messages || [];
                if (existing.some((m) => m.id === msg.id)) return prev;
                return { ...prev, messages: [...existing, msg] };
              });
            }
          } else if (ev.event === 'done') {
            setLiveTurn(null);
            const updated = d.meeting as Meeting | undefined;
            if (updated && updated.id) {
              receivedFinalMeeting = true;
              setActiveMeeting(updated);
              setMeetings((prev) =>
                prev.map((m) => (m.id === updated.id ? updated : m)),
              );
            }
          } else if (ev.event === 'error') {
            setRoundError(String(d.error ?? d.message ?? 'Meeting round error'));
          }
        },
        controller.signal,
      );

      if (!receivedFinalMeeting) {
        await loadMeeting(activeMeeting.id);
      }
    } catch (err) {
      if ((err as Error).name !== 'AbortError') {
        setRoundError(
          err instanceof Error ? err.message : 'Failed to run meeting round',
        );
      }
    } finally {
      setLiveTurn(null);
      setRunningRound(false);
      abortRef.current = null;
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
    <div className="h-full min-h-0 flex overflow-hidden">
      {/* Left Meeting List */}
      <aside className="w-64 shrink-0 border-r border-black/[0.06] dark:border-white/[0.06] bg-white/40 dark:bg-white/[0.02] backdrop-blur-xl flex flex-col min-h-0">
        <div className="p-3 border-b border-black/[0.06] dark:border-white/[0.06]">
          <button
            onClick={() => setCreateOpen(true)}
            className="w-full h-9 flex items-center justify-center gap-1.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium px-3 transition-all duration-150 active:scale-[0.98] cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Meeting
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto p-2 space-y-1">
          {meetings.length === 0 ? (
            <p className="text-xs text-zinc-500 px-3 py-4">
              No meetings yet.
            </p>
          ) : (
            meetings.map((m) => (
              <div
                key={m.id}
                onClick={() => setSelectedId(m.id)}
                className={`group flex items-center justify-between px-3 py-2.5 rounded-xl text-xs cursor-pointer transition-all duration-150 ${
                  m.id === selectedId
                    ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white font-medium'
                    : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05]'
                }`}
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5 truncate">
                    <Users className="w-3.5 h-3.5 shrink-0" />
                    <span className="truncate">{m.title}</span>
                  </div>
                  <div className="text-[10px] text-zinc-400 truncate mt-0.5 flex items-center gap-1.5">
                    <span>
                      {m.participant_ids?.length || 0} agents ·{' '}
                      {m.decisions?.length || 0} decisions
                    </span>
                    {m.status && (
                      <span className="uppercase font-mono text-[9px] px-1 py-0.2 rounded bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500 dark:text-zinc-400">
                        {m.status}
                      </span>
                    )}
                  </div>
                </div>
                <button
                  onClick={(e) => {
                    e.stopPropagation();
                    handleDelete(m.id);
                  }}
                  className="opacity-0 group-hover:opacity-100 p-1 hover:text-rose-500 transition-all duration-150 cursor-pointer"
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
        <div className="flex-1 flex flex-col items-center justify-center p-6 gap-3 text-xs text-zinc-500">
          {errorMsg && (
            <div className="max-w-md w-full rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-500 flex items-center justify-between gap-2">
              <span>{errorMsg}</span>
              <button
                type="button"
                onClick={() => setErrorMsg(null)}
                className="p-0.5 rounded hover:bg-rose-500/15 cursor-pointer"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          )}
          <span>Select or create a multi-agent meeting.</span>
        </div>
      ) : (
        <div className="flex-1 min-w-0 min-h-0 flex overflow-hidden">
          {/* Transcript + Round Runner */}
          <div className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
            <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] backdrop-blur-xl bg-white/55 dark:bg-white/[0.02] flex items-center justify-between gap-4">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <h1 className="text-sm font-semibold truncate">
                    {activeMeeting.title}
                  </h1>
                  {activeMeeting.status && (
                    <span
                      className={`text-[10px] uppercase font-mono px-2 py-0.5 rounded-md ${
                        activeMeeting.status === 'active' ||
                        activeMeeting.status === 'open'
                          ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                          : 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-600 dark:text-zinc-300'
                      }`}
                    >
                      {activeMeeting.status}
                    </span>
                  )}
                  {activeMeeting.project_id && (
                    <span className="text-[10px] px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-700 dark:text-zinc-200">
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
                {agents.map((ag) => {
                  const active = (activeMeeting.participant_ids || []).includes(
                    ag.id,
                  );
                  return (
                    <button
                      key={ag.id}
                      type="button"
                      disabled={runningRound || updatingParticipants}
                      onClick={() => handleToggleParticipant(ag.id)}
                      title={
                        active
                          ? `Remove ${ag.name} from meeting`
                          : `Add ${ag.name} to meeting`
                      }
                      className={`text-[11px] px-2.5 py-0.5 rounded-full border transition-all duration-150 cursor-pointer disabled:opacity-50 ${
                        active
                          ? 'border-black/20 dark:border-white/25 bg-black/[0.06] dark:bg-white/[0.12] text-zinc-950 dark:text-white font-medium'
                          : 'border-black/[0.07] dark:border-white/[0.08] bg-transparent text-zinc-400 dark:text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200 hover:border-black/15 dark:hover:border-white/15'
                      }`}
                    >
                      {ag.name}
                    </button>
                  );
                })}
              </div>
            </header>

            <div className="flex-1 min-h-0 overflow-y-auto p-6">
              {errorMsg && (
                <div className="max-w-3xl mx-auto mb-4 rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-500 flex items-center justify-between gap-2">
                  <span>{errorMsg}</span>
                  <button
                    type="button"
                    onClick={() => setErrorMsg(null)}
                    className="p-0.5 rounded hover:bg-rose-500/15 cursor-pointer"
                  >
                    <X className="w-3.5 h-3.5" />
                  </button>
                </div>
              )}
              {(!activeMeeting.messages || activeMeeting.messages.length === 0) && !liveTurn ? (
                <div className="text-center py-16 text-xs text-zinc-500">
                  No messages yet. Enter a prompt below or click "Autonomous Round" to have participating agents discuss in sequence.
                </div>
              ) : (
                <div className="max-w-3xl mx-auto divide-y divide-black/[0.06] dark:divide-white/[0.06]">
                  {(activeMeeting.messages || []).map((msg) => {
                    const isUser = msg.speaker_type === 'user';
                    return (
                      <div
                        key={msg.id}
                        className={`py-4 space-y-1.5 ${
                          isUser ? 'px-4 rounded-xl bg-black/[0.03] dark:bg-white/[0.04]' : ''
                        }`}
                      >
                        <div className="flex items-center justify-between text-xs">
                          <span className="font-semibold flex items-center gap-1.5">
                            {isUser ? (
                              <User className="w-3.5 h-3.5 text-zinc-700 dark:text-zinc-300" />
                            ) : (
                              <Bot className="w-3.5 h-3.5 text-emerald-500" />
                            )}
                            {msg.agent_name || (isUser ? 'You' : 'Agent')}
                          </span>
                          <span className="text-[10px] text-zinc-400">
                            {new Date(msg.created_at).toLocaleTimeString()}
                          </span>
                        </div>
                        {isUser ? (
                          <p className="text-sm text-zinc-800 dark:text-zinc-200 whitespace-pre-wrap leading-relaxed">
                            {msg.content}
                          </p>
                        ) : (
                          <MarkdownView content={msg.content || ''} className="text-sm leading-relaxed" />
                        )}
                      </div>
                    );
                  })}
                  {liveTurn && (
                    <div className="py-4 space-y-1.5">
                      <div className="flex items-center justify-between text-xs">
                        <span className="font-semibold flex items-center gap-1.5">
                          <Bot className="w-3.5 h-3.5 text-emerald-500" />
                          {liveTurn.agent_name}
                          <Loader2 className="w-3 h-3 animate-spin text-zinc-400" />
                        </span>
                        <span className="text-[10px] text-zinc-400">streaming</span>
                      </div>
                      {liveTurn.content ? (
                        <MarkdownView content={liveTurn.content} className="text-sm leading-relaxed" />
                      ) : (
                        <div className="text-xs text-zinc-400">Thinking…</div>
                      )}
                    </div>
                  )}
                  <div ref={transcriptEndRef} />
                </div>
              )}
            </div>

            {roundError && (
              <div className="mx-6 mb-2 rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
                {roundError}
              </div>
            )}

            <form
              onSubmit={handleRunRound}
              className="shrink-0 p-4 border-t border-black/[0.06] dark:border-white/[0.06] backdrop-blur-xl bg-white/55 dark:bg-white/[0.02] flex items-center gap-2"
            >
              <input
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder="Ask the room a question, or leave empty for an autonomous round…"
                disabled={runningRound}
                className="flex-1 h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              />
              <button
                type="submit"
                disabled={runningRound || (activeMeeting.participant_ids?.length || 0) === 0}
                className="h-9 flex items-center gap-1.5 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40 shrink-0"
              >
                <Play className="w-3.5 h-3.5" />
                {runningRound
                  ? 'Running Round…'
                  : prompt.trim()
                    ? 'Run Round'
                    : 'Autonomous Round'}
              </button>
            </form>
          </div>

          {/* Right Panel: Extracted Decisions */}
          <aside className="w-80 shrink-0 border-l border-black/[0.06] dark:border-white/[0.06] bg-white/40 dark:bg-white/[0.02] backdrop-blur-xl overflow-y-auto p-4 space-y-3 min-h-0">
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
              <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] rounded-2xl border border-black/[0.07] dark:border-white/[0.08] bg-white/50 dark:bg-white/[0.03] overflow-hidden">
                {activeMeeting.decisions.map((d) => {
                  const promoted = Boolean(d.task_id) || d.status === 'promoted';
                  const selectedAgent =
                    assignByDecision[d.id] ??
                    activeMeeting.participant_ids?.[0] ??
                    '';

                  return (
                    <div
                      key={d.id}
                      className="p-3.5 space-y-2.5 text-xs transition-all duration-150"
                    >
                      <p className="text-zinc-800 dark:text-zinc-200 leading-relaxed">
                        {d.text}
                      </p>

                      {promoted ? (
                        <div className="flex items-center justify-between pt-1">
                          <span className="text-[10px] uppercase font-semibold px-2 py-0.5 rounded bg-emerald-500/15 text-emerald-500">
                            Promoted
                          </span>
                          <button
                            onClick={() => setActiveView('board')}
                            className="flex items-center gap-1 text-[11px] text-zinc-700 dark:text-zinc-200 hover:underline cursor-pointer"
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
                            className="flex-1 min-w-0 h-8 rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2 text-[11px] focus:outline-none focus:ring-1 focus:ring-white/20"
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
                            className="h-8 px-2.5 rounded-lg bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-[11px] font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer shrink-0 disabled:opacity-40"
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
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-6 space-y-4 shadow-2xl transition-all duration-150"
      >
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">New Multi-Agent Meeting</h2>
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
          placeholder="Meeting title (e.g. Architecture Review)"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
        />

        <textarea
          rows={2}
          placeholder="Topic / agenda (optional)"
          value={topic}
          onChange={(e) => setTopic(e.target.value)}
          className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
        />

        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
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
                    className={`h-8 px-3 rounded-full text-xs border cursor-pointer transition-all duration-150 ${
                      active
                        ? 'border-black/20 dark:border-white/25 bg-black/[0.06] dark:bg-white/[0.12] text-zinc-950 dark:text-white font-medium'
                        : 'border-black/[0.08] dark:border-white/[0.1] text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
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
          <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-500">
            {error}
          </div>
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
            disabled={submitting || selectedAgents.length === 0}
            className="h-9 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer disabled:opacity-40"
          >
            {submitting ? 'Creating…' : 'Create Meeting'}
          </button>
        </div>
      </form>
    </div>
  );
};
