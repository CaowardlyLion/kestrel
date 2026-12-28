import React, { useEffect, useRef, useState } from 'react';
import {
  Plus,
  Trash2,
  Send,
  Square,
  PanelRightOpen,
  PanelRightClose,
  Wrench,
  ChevronDown,
  ChevronRight,
  ShieldAlert,
  Check,
  X,
  Loader2,
  Pin,
  ArrowRightLeft,
  Brain,
} from 'lucide-react';
import { api, streamSSE } from '../api/client';
import type {
  AgentHandoff,
  ChatMessage,
  ChatSession,
  Memory,
  PinnedFact,
  ToolCallItem,
} from '../api/types';
import { useAppStore } from '../stores/appStore';
import { MarkdownView } from '../components/MarkdownView';

interface InlineApproval {
  id: string;
  tool_name: string;
  params: unknown;
  reason?: string;
  status: 'pending' | 'approved' | 'denied';
}

interface LiveAssistantState {
  content: string;
  toolCalls: ToolCallItem[];
  approvals: InlineApproval[];
}

export const ChatPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);
  const refreshCounts = useAppStore((s) => s.refreshCounts);

  const [sessions, setSessions] = useState<ChatSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [selectedAgentId, setSelectedAgentId] = useState<string>('');
  const [selectedProjectId, setSelectedProjectId] = useState<string>('');

  const [input, setInput] = useState('');
  const [streaming, setStreaming] = useState(false);
  const [liveState, setLiveState] = useState<LiveAssistantState | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const [drawerOpen, setDrawerOpen] = useState(true);
  const [drawerMemories, setDrawerMemories] = useState<Memory[]>([]);
  const [pinnedFacts, setPinnedFacts] = useState<PinnedFact[]>([]);
  const [handoffs, setHandoffs] = useState<AgentHandoff[]>([]);

  const abortRef = useRef<AbortController | null>(null);
  const bottomRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    loadSessions();
  }, []);

  useEffect(() => {
    if (!selectedAgentId && agents.length > 0) {
      const def = agents.find((a) => Boolean(a.is_default)) ?? agents[0];
      setSelectedAgentId(def.id);
    }
  }, [agents, selectedAgentId]);

  useEffect(() => {
    if (activeSessionId) {
      loadMessages(activeSessionId);
      const sess = sessions.find((s) => s.id === activeSessionId);
      if (sess) {
        setSelectedAgentId(sess.agent_id);
        setSelectedProjectId(sess.project_id || '');
      }
    } else {
      setMessages([]);
    }
  }, [activeSessionId]);

  useEffect(() => {
    if (drawerOpen) {
      loadDrawerContext();
    }
  }, [drawerOpen, activeSessionId, selectedProjectId]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [messages, liveState]);

  const loadSessions = async () => {
    try {
      const list = await api.listSessions();
      const arr = Array.isArray(list) ? list : [];
      setSessions(arr);
      if (arr.length > 0 && !activeSessionId) {
        setActiveSessionId(arr[0].id);
      }
    } catch {
      // ignore
    }
  };

  const loadMessages = async (sessionId: string) => {
    try {
      const msgs = await api.getSessionMessages(sessionId);
      setMessages(Array.isArray(msgs) ? msgs : []);
    } catch {
      setMessages([]);
    }
  };

  const loadDrawerContext = async () => {
    try {
      const [facts, mems, hfs] = await Promise.all([
        api.listPinnedFacts().catch(() => []),
        api
          .listMemories(
            selectedProjectId
              ? { drawer_kind: 'project', drawer_key: selectedProjectId }
              : { drawer_kind: 'owner' },
          )
          .catch(() => []),
        api
          .listHandoffs(
            activeSessionId
              ? { scope_kind: 'conversation', scope_id: activeSessionId }
              : undefined,
          )
          .catch(() => []),
      ]);
      setPinnedFacts(Array.isArray(facts) ? facts : []);
      setDrawerMemories(Array.isArray(mems) ? mems.slice(0, 8) : []);
      setHandoffs(Array.isArray(hfs) ? hfs.slice(0, 5) : []);
    } catch {
      // ignore
    }
  };

  const handleNewSession = async () => {
    const agentId = selectedAgentId || agents[0]?.id;
    if (!agentId) {
      setErrorMsg('Create an agent first before starting a chat.');
      return;
    }
    setErrorMsg(null);
    try {
      const created = await api.createSession({
        title: 'New Chat',
        agent_id: agentId,
        project_id: selectedProjectId || null,
      });
      setSessions((prev) => [created, ...prev]);
      setActiveSessionId(created.id);
      setMessages([]);
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to create session',
      );
    }
  };

  const handleDeleteSession = async (id: string, e: React.MouseEvent) => {
    e.stopPropagation();
    try {
      await api.deleteSession(id);
      setSessions((prev) => prev.filter((s) => s.id !== id));
      if (activeSessionId === id) {
        setActiveSessionId(null);
      }
    } catch {
      // ignore
    }
  };

  const handleStop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
  };

  const handleSend = async () => {
    const text = input.trim();
    if (!text || streaming) return;
    setErrorMsg(null);

    let sessionId = activeSessionId;
    if (!sessionId) {
      const agentId = selectedAgentId || agents[0]?.id;
      if (!agentId) {
        setErrorMsg('No agent available. Create one in Agents.');
        return;
      }
      try {
        const created = await api.createSession({
          title: text.slice(0, 42),
          agent_id: agentId,
          project_id: selectedProjectId || null,
        });
        setSessions((prev) => [created, ...prev]);
        setActiveSessionId(created.id);
        sessionId = created.id;
      } catch (err) {
        setErrorMsg(
          err instanceof Error ? err.message : 'Failed to create session',
        );
        return;
      }
    }

    const optimisticUser: ChatMessage = {
      id: `local-${Date.now()}`,
      session_id: sessionId,
      role: 'user',
      content: text,
      created_at: new Date().toISOString(),
    };
    setMessages((prev) => [...prev, optimisticUser]);
    setInput('');
    setStreaming(true);
    setLiveState({ content: '', toolCalls: [], approvals: [] });

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      await streamSSE<Record<string, unknown>>(
        `/api/sessions/${sessionId}/chat`,
        {
          method: 'POST',
          body: { content: text },
          signal: controller.signal,
        },
        (ev) => {
          const d = ev.data ?? {};
          if (ev.event === 'delta') {
            const chunk = String(d.text ?? d.delta ?? d.content ?? '');
            setLiveState((prev) =>
              prev ? { ...prev, content: prev.content + chunk } : prev,
            );
          } else if (ev.event === 'tool_start') {
            const tc: ToolCallItem = {
              id: d.id ? String(d.id) : undefined,
              name: String(d.tool_name ?? d.name ?? 'tool'),
              arguments: d.params ?? d.arguments ?? d.input,
              status: 'running',
            };
            setLiveState((prev) =>
              prev
                ? { ...prev, toolCalls: [...prev.toolCalls, tc] }
                : prev,
            );
          } else if (ev.event === 'tool_result') {
            const name = String(d.tool_name ?? d.name ?? '');
            const id = d.id ? String(d.id) : undefined;
            setLiveState((prev) => {
              if (!prev) return prev;
              const nextCalls = [...prev.toolCalls];
              const idx = nextCalls.findIndex(
                (t) => (id && t.id === id) || (t.name === name && t.status === 'running'),
              );
              const updated: ToolCallItem = {
                ...(idx >= 0 ? nextCalls[idx] : { name }),
                result: d.result ?? d.output,
                error: d.error ? String(d.error) : undefined,
                status: d.error ? 'error' : 'done',
              };
              if (idx >= 0) nextCalls[idx] = updated;
              else nextCalls.push(updated);
              return { ...prev, toolCalls: nextCalls };
            });
          } else if (ev.event === 'approval_required') {
            const approval: InlineApproval = {
              id: String(d.approval_id ?? d.id ?? ''),
              tool_name: String(d.tool_name ?? d.name ?? 'tool'),
              params: d.params ?? d.params_json ?? {},
              reason: d.reason ? String(d.reason) : undefined,
              status: 'pending',
            };
            setLiveState((prev) =>
              prev
                ? { ...prev, approvals: [...prev.approvals, approval] }
                : prev,
            );
            refreshCounts();
          } else if (ev.event === 'error') {
            setErrorMsg(String(d.error ?? d.message ?? 'Stream error'));
          } else if (ev.event === 'done') {
            // Reload persisted messages after stream finishes
            loadMessages(sessionId!);
            loadSessions();
          }
        },
      );
    } catch (err) {
      if ((err as Error).name !== 'AbortError') {
        setErrorMsg(err instanceof Error ? err.message : 'Chat failed');
      }
    } finally {
      setStreaming(false);
      setLiveState(null);
      abortRef.current = null;
      if (sessionId) {
        loadMessages(sessionId);
      }
    }
  };

  const handleInlineApproval = async (
    approvalId: string,
    approve: boolean,
  ) => {
    try {
      if (approve) {
        await api.approveTool(approvalId);
      } else {
        await api.denyTool(approvalId);
      }
      setLiveState((prev) =>
        prev
          ? {
              ...prev,
              approvals: prev.approvals.map((a) =>
                a.id === approvalId
                  ? { ...a, status: approve ? 'approved' : 'denied' }
                  : a,
              ),
            }
          : prev,
      );
      refreshCounts();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Approval failed');
    }
  };

  return (
    <div className="flex h-full overflow-hidden">
      {/* Left Session Sidebar */}
      <div className="w-60 shrink-0 border-r border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 flex flex-col">
        <div className="p-3 border-b border-zinc-200 dark:border-zinc-800/80">
          <button
            onClick={handleNewSession}
            className="w-full flex items-center justify-center gap-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium py-2 px-3 transition-colors cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Chat
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-2 space-y-0.5">
          {sessions.length === 0 ? (
            <p className="text-xs text-zinc-500 px-2 py-4 text-center">
              No sessions yet.
            </p>
          ) : (
            sessions.map((s) => {
              const active = s.id === activeSessionId;
              return (
                <div
                  key={s.id}
                  onClick={() => setActiveSessionId(s.id)}
                  className={`group flex items-center justify-between px-2.5 py-2 rounded-lg text-xs cursor-pointer transition-colors ${
                    active
                      ? 'bg-indigo-500/12 text-indigo-600 dark:text-indigo-400 font-medium'
                      : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/50'
                  }`}
                >
                  <span className="truncate">{s.title || 'Untitled Chat'}</span>
                  <button
                    onClick={(e) => handleDeleteSession(s.id, e)}
                    className="opacity-0 group-hover:opacity-100 p-1 rounded hover:text-red-500 transition-opacity cursor-pointer"
                    title="Delete session"
                  >
                    <Trash2 className="w-3 h-3" />
                  </button>
                </div>
              );
            })
          )}
        </div>
      </div>

      {/* Center Chat Area */}
      <div className="flex-1 min-w-0 flex flex-col">
        {/* Header Bar */}
        <header className="h-14 shrink-0 px-4 border-b border-zinc-200 dark:border-zinc-800/80 flex items-center justify-between gap-3 bg-white/70 dark:bg-zinc-950/70">
          <div className="flex items-center gap-2.5 min-w-0">
            <select
              value={selectedAgentId}
              onChange={(e) => setSelectedAgentId(e.target.value)}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-2.5 py-1.5 text-xs font-medium text-zinc-800 dark:text-zinc-200 focus:outline-none"
            >
              {agents.length === 0 && <option value="">No agents</option>}
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name} ({a.provider}/{a.model})
                </option>
              ))}
            </select>

            <select
              value={selectedProjectId}
              onChange={(e) => setSelectedProjectId(e.target.value)}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-700 dark:text-zinc-300 focus:outline-none"
            >
              <option value="">No Project Scope</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>

          <button
            onClick={() => setDrawerOpen((v) => !v)}
            className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs text-zinc-600 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
          >
            {drawerOpen ? (
              <PanelRightClose className="w-3.5 h-3.5" />
            ) : (
              <PanelRightOpen className="w-3.5 h-3.5" />
            )}
            Context
          </button>
        </header>

        {/* Messages */}
        <div className="flex-1 overflow-y-auto px-4 md:px-8 py-6 space-y-5">
          {messages.length === 0 && !liveState && (
            <div className="h-full flex flex-col items-center justify-center text-center max-w-md mx-auto">
              <p className="text-sm font-medium text-zinc-700 dark:text-zinc-300 mb-1">
                Ready to collaborate
              </p>
              <p className="text-xs text-zinc-500">
                Select an agent and project scope above, then send a message to
                stream responses, tool calls, and inline approvals.
              </p>
            </div>
          )}

          {messages.map((m) => (
            <MessageBubble key={m.id} message={m} />
          ))}

          {liveState && (
            <div className="space-y-3">
              {liveState.toolCalls.map((tc, i) => (
                <ToolCallCard key={i} tool={tc} />
              ))}

              {liveState.approvals.map((ap) => (
                <div
                  key={ap.id}
                  className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5 space-y-2"
                >
                  <div className="flex items-center justify-between">
                    <div className="flex items-center gap-2 text-xs font-semibold text-amber-500">
                      <ShieldAlert className="w-4 h-4" />
                      Approval Required: <code className="font-mono">{ap.tool_name}</code>
                    </div>
                    <span className="text-[11px] uppercase font-medium text-zinc-400">
                      {ap.status}
                    </span>
                  </div>
                  {ap.reason && (
                    <p className="text-xs text-zinc-300">{ap.reason}</p>
                  )}
                  <pre className="text-[11px] font-mono bg-zinc-950/70 text-zinc-200 p-2 rounded-lg overflow-x-auto">
                    {typeof ap.params === 'string'
                      ? ap.params
                      : JSON.stringify(ap.params, null, 2)}
                  </pre>
                  {ap.status === 'pending' && (
                    <div className="flex items-center gap-2 pt-1">
                      <button
                        onClick={() => handleInlineApproval(ap.id, true)}
                        className="flex items-center gap-1 px-3 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                      >
                        <Check className="w-3.5 h-3.5" />
                        Approve
                      </button>
                      <button
                        onClick={() => handleInlineApproval(ap.id, false)}
                        className="flex items-center gap-1 px-3 py-1 rounded-lg bg-red-600/80 hover:bg-red-600 text-white text-xs font-medium cursor-pointer"
                      >
                        <X className="w-3.5 h-3.5" />
                        Deny
                      </button>
                    </div>
                  )}
                </div>
              ))}

              <div className="rounded-2xl bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 px-4 py-3">
                {liveState.content ? (
                  <MarkdownView content={liveState.content} />
                ) : (
                  <div className="flex items-center gap-2 text-xs text-zinc-400">
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    Thinking…
                  </div>
                )}
              </div>
            </div>
          )}

          {errorMsg && (
            <div className="rounded-xl border border-red-500/30 bg-red-500/10 px-4 py-2.5 text-xs text-red-500">
              {errorMsg}
            </div>
          )}

          <div ref={bottomRef} />
        </div>

        {/* Composer */}
        <div className="p-4 border-t border-zinc-200 dark:border-zinc-800/80 bg-white/70 dark:bg-zinc-950/70">
          <div className="max-w-4xl mx-auto flex items-end gap-2">
            <textarea
              rows={2}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault();
                  handleSend();
                }
              }}
              placeholder="Message your agent… (Enter to send, Shift+Enter for newline)"
              className="flex-1 resize-none rounded-xl border border-zinc-300 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-3.5 py-2.5 text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
            />
            {streaming ? (
              <button
                onClick={handleStop}
                className="h-10 px-3.5 rounded-xl bg-red-600 hover:bg-red-500 text-white text-xs font-medium flex items-center gap-1.5 cursor-pointer"
              >
                <Square className="w-3.5 h-3.5" />
                Stop
              </button>
            ) : (
              <button
                onClick={handleSend}
                disabled={!input.trim()}
                className="h-10 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium flex items-center gap-1.5 cursor-pointer"
              >
                <Send className="w-3.5 h-3.5" />
                Send
              </button>
            )}
          </div>
        </div>
      </div>

      {/* Right Memory & Handoff Drawer */}
      {drawerOpen && (
        <aside className="w-76 shrink-0 border-l border-zinc-200 dark:border-zinc-800/80 bg-zinc-50/70 dark:bg-zinc-900/30 overflow-y-auto p-4 space-y-5">
          <div>
            <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5 mb-2.5">
              <Pin className="w-3.5 h-3.5 text-indigo-500" />
              Pinned Facts
            </h3>
            {pinnedFacts.length === 0 ? (
              <p className="text-xs text-zinc-500">No pinned facts.</p>
            ) : (
              <div className="space-y-1.5">
                {pinnedFacts.map((f) => (
                  <div
                    key={f.id}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-2.5 text-xs text-zinc-700 dark:text-zinc-300"
                  >
                    {f.content}
                  </div>
                ))}
              </div>
            )}
          </div>

          <div>
            <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5 mb-2.5">
              <Brain className="w-3.5 h-3.5 text-emerald-500" />
              Context Memories
            </h3>
            {drawerMemories.length === 0 ? (
              <p className="text-xs text-zinc-500">No memories in scope.</p>
            ) : (
              <div className="space-y-1.5">
                {drawerMemories.map((m) => (
                  <div
                    key={m.id}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-2.5 text-xs space-y-1"
                  >
                    <div className="flex items-center justify-between text-[10px] text-zinc-400">
                      <span className="uppercase font-medium text-indigo-500">
                        {m.drawer_kind}
                      </span>
                      <span>v{m.version}</span>
                    </div>
                    <p className="text-zinc-700 dark:text-zinc-300 line-clamp-3">
                      {m.content}
                    </p>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div>
            <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 flex items-center gap-1.5 mb-2.5">
              <ArrowRightLeft className="w-3.5 h-3.5 text-amber-500" />
              Handoffs
            </h3>
            {handoffs.length === 0 ? (
              <p className="text-xs text-zinc-500">No handoffs recorded.</p>
            ) : (
              <div className="space-y-2">
                {handoffs.map((h) => {
                  const nextItems = h.next ?? safeJsonArray(h.next_json);
                  const doneItems = h.done ?? safeJsonArray(h.done_json);
                  return (
                    <div
                      key={h.id}
                      className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-2.5 text-xs space-y-1"
                    >
                      <div className="text-[10px] text-zinc-400">
                        {new Date(h.created_at).toLocaleString()}
                      </div>
                      {doneItems.length > 0 && (
                        <div className="text-zinc-600 dark:text-zinc-300">
                          <span className="font-medium text-emerald-500">
                            Done:
                          </span>{' '}
                          {doneItems.join(', ')}
                        </div>
                      )}
                      {nextItems.length > 0 && (
                        <div className="text-zinc-600 dark:text-zinc-300">
                          <span className="font-medium text-amber-500">
                            Next:
                          </span>{' '}
                          {nextItems.join(', ')}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </aside>
      )}
    </div>
  );
};

function safeJsonArray(raw?: string): string[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.map(String) : [];
  } catch {
    return [];
  }
}

const ToolCallCard: React.FC<{ tool: ToolCallItem }> = ({ tool }) => {
  const [open, setOpen] = useState(false);

  return (
    <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900/70 overflow-hidden text-xs">
      <button
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center justify-between px-3 py-2 text-left hover:bg-zinc-100 dark:hover:bg-zinc-800/60 cursor-pointer"
      >
        <div className="flex items-center gap-2">
          <Wrench className="w-3.5 h-3.5 text-indigo-500" />
          <span className="font-mono font-medium text-zinc-800 dark:text-zinc-200">
            {tool.name}
          </span>
          {tool.status === 'running' && (
            <Loader2 className="w-3 h-3 animate-spin text-amber-500" />
          )}
          {tool.status === 'done' && (
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-500">
              done
            </span>
          )}
          {tool.status === 'error' && (
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-red-500/15 text-red-500">
              error
            </span>
          )}
        </div>
        {open ? (
          <ChevronDown className="w-3.5 h-3.5 text-zinc-400" />
        ) : (
          <ChevronRight className="w-3.5 h-3.5 text-zinc-400" />
        )}
      </button>

      {open && (
        <div className="px-3 pb-3 pt-1 border-t border-zinc-200 dark:border-zinc-800 space-y-2">
          {tool.arguments !== undefined && (
            <div>
              <div className="text-[10px] uppercase text-zinc-400 mb-1">
                Arguments
              </div>
              <pre className="font-mono text-[11px] bg-zinc-900 text-zinc-200 p-2 rounded-lg overflow-x-auto">
                {typeof tool.arguments === 'string'
                  ? tool.arguments
                  : JSON.stringify(tool.arguments, null, 2)}
              </pre>
            </div>
          )}
          {tool.result !== undefined && (
            <div>
              <div className="text-[10px] uppercase text-zinc-400 mb-1">
                Result
              </div>
              <pre className="font-mono text-[11px] bg-zinc-900 text-zinc-200 p-2 rounded-lg overflow-x-auto max-h-48">
                {typeof tool.result === 'string'
                  ? tool.result
                  : JSON.stringify(tool.result, null, 2)}
              </pre>
            </div>
          )}
          {tool.error && (
            <div className="text-red-500 font-mono text-[11px]">
              {tool.error}
            </div>
          )}
        </div>
      )}
    </div>
  );
};

const MessageBubble: React.FC<{ message: ChatMessage }> = ({ message }) => {
  const isUser = message.role === 'user';
  let parsedTools: ToolCallItem[] = message.tool_calls ?? [];
  if (parsedTools.length === 0 && message.tool_calls_json) {
    try {
      const p = JSON.parse(message.tool_calls_json);
      if (Array.isArray(p)) parsedTools = p;
    } catch {
      // ignore
    }
  }

  if (message.role === 'tool') {
    return (
      <ToolCallCard
        tool={{
          name: message.tool_call_id || 'tool_output',
          result: message.content,
          status: 'done',
        }}
      />
    );
  }

  return (
    <div className={`flex ${isUser ? 'justify-end' : 'justify-start'}`}>
      <div
        className={`max-w-3xl rounded-2xl px-4 py-3 ${
          isUser
            ? 'bg-indigo-600 text-white text-sm'
            : 'w-full bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800'
        }`}
      >
        {!isUser && parsedTools.length > 0 && (
          <div className="space-y-2 mb-3">
            {parsedTools.map((tc, idx) => (
              <ToolCallCard key={idx} tool={tc} />
            ))}
          </div>
        )}
        {isUser ? (
          <div className="whitespace-pre-wrap">{message.content}</div>
        ) : (
          <MarkdownView content={message.content || ''} />
        )}
      </div>
    </div>
  );
};
