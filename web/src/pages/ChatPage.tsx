import React, { useEffect, useRef, useState } from 'react';
import {
  Plus,
  Trash2,
  Send,
  Square,
  ImagePlus,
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
  GitBranch,
  Download,
  MessageCircleQuestion,
} from 'lucide-react';
import { api } from '../api/client';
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

const MAX_IMAGES = 4;
const MAX_IMAGE_BYTES = 5 * 1024 * 1024;

export const ChatPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);
  const refreshCounts = useAppStore((s) => s.refreshCounts);
  const pendingSessionId = useAppStore((s) => s.pendingSessionId);
  const setPendingSessionId = useAppStore((s) => s.setPendingSessionId);

  const [sessions, setSessions] = useState<ChatSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [selectedAgentId, setSelectedAgentId] = useState<string>('');
  const [selectedProjectId, setSelectedProjectId] = useState<string>('');

  const [input, setInput] = useState('');
  const [attachedImages, setAttachedImages] = useState<string[]>([]);
  const [streaming, setStreaming] = useState(false);
  const [liveState, setLiveState] = useState<LiveAssistantState | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const [btwOpen, setBtwOpen] = useState(false);
  const [btwInput, setBtwInput] = useState('');
  const [btwLoading, setBtwLoading] = useState(false);
  const [btwResult, setBtwResult] = useState<{
    question: string;
    answer: string;
  } | null>(null);
  const [exporting, setExporting] = useState(false);
  const [forkingId, setForkingId] = useState<string | null>(null);

  const [drawerOpen, setDrawerOpen] = useState(true);
  const [drawerMemories, setDrawerMemories] = useState<Memory[]>([]);
  const [pinnedFacts, setPinnedFacts] = useState<PinnedFact[]>([]);
  const [handoffs, setHandoffs] = useState<AgentHandoff[]>([]);

  const abortRef = useRef<AbortController | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const bottomRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    loadSessions();
  }, []);

  useEffect(() => {
    if (pendingSessionId) {
      setActiveSessionId(pendingSessionId);
      setPendingSessionId(null);
      loadSessions();
    }
  }, [pendingSessionId, setPendingSessionId]);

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

  const readImageFiles = (files: FileList | File[]) => {
    const imageFiles = Array.from(files).filter((f) =>
      f.type.startsWith('image/'),
    );
    if (imageFiles.length === 0) return;

    const remaining = MAX_IMAGES - attachedImages.length;
    if (remaining <= 0) {
      setErrorMsg(`Maximum ${MAX_IMAGES} images allowed per message.`);
      return;
    }

    if (imageFiles.length > remaining) {
      setErrorMsg(`Maximum ${MAX_IMAGES} images allowed per message.`);
    }

    for (const file of imageFiles.slice(0, remaining)) {
      if (file.size > MAX_IMAGE_BYTES) {
        setErrorMsg('Each image must be 5 MB or smaller.');
        continue;
      }
      const reader = new FileReader();
      reader.onload = () => {
        const result = typeof reader.result === 'string' ? reader.result : '';
        if (!result) return;
        setAttachedImages((prev) =>
          prev.length < MAX_IMAGES ? [...prev, result] : prev,
        );
      };
      reader.readAsDataURL(file);
    }
  };

  const handleFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    if (e.target.files) {
      readImageFiles(e.target.files);
    }
    e.target.value = '';
  };

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const files: File[] = [];
    for (let i = 0; i < items.length; i++) {
      if (items[i].type.startsWith('image/')) {
        const file = items[i].getAsFile();
        if (file) files.push(file);
      }
    }
    if (files.length > 0) {
      e.preventDefault();
      readImageFiles(files);
    }
  };

  const handleRemoveImage = (index: number) => {
    setAttachedImages((prev) => prev.filter((_, i) => i !== index));
  };

  const handleStop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
  };

  const handleSend = async () => {
    const text = input.trim();
    const imagesToSend = [...attachedImages];
    if ((!text && imagesToSend.length === 0) || streaming) return;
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
          title: (text || 'Image message').slice(0, 42),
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
      images: imagesToSend.length > 0 ? imagesToSend : undefined,
      created_at: new Date().toISOString(),
    };
    setMessages((prev) => [...prev, optimisticUser]);
    setInput('');
    setAttachedImages([]);
    setStreaming(true);
    setLiveState({ content: '', toolCalls: [], approvals: [] });

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      await api.chatStream(
        sessionId,
        {
          content: text,
          images: imagesToSend.length > 0 ? imagesToSend : undefined,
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
        controller.signal,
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

  const handleForkFromMessage = async (messageId: string) => {
    if (!activeSessionId || forkingId) return;
    setForkingId(messageId);
    setErrorMsg(null);
    try {
      const currentSession = sessions.find((s) => s.id === activeSessionId);
      const baseTitle = currentSession?.title || 'Chat';
      const res = await api.forkSession(activeSessionId, {
        up_to_message_id: messageId,
        title: `${baseTitle} (Fork)`,
      });
      const forked = res.session ?? res;
      if (forked?.id) {
        setSessions((prev) => [forked, ...prev.filter((s) => s.id !== forked.id)]);
        setActiveSessionId(forked.id);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Fork failed');
    } finally {
      setForkingId(null);
    }
  };

  const handleExportMarkdown = async () => {
    if (!activeSessionId || exporting) return;
    setExporting(true);
    setErrorMsg(null);
    try {
      const res = await api.exportSession(activeSessionId);
      const md = res?.markdown ?? '';
      const currentSession = sessions.find((s) => s.id === activeSessionId);
      const slug = (currentSession?.title || 'chat-export')
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '');
      const blob = new Blob([md], { type: 'text/markdown;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `${slug || 'chat-export'}.md`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Export failed');
    } finally {
      setExporting(false);
    }
  };

  const handleBtwSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const q = btwInput.trim();
    if (!activeSessionId || !q || btwLoading) return;
    setBtwLoading(true);
    setErrorMsg(null);
    try {
      const res = await api.btwSession(activeSessionId, q);
      setBtwResult({ question: q, answer: res?.answer ?? '' });
      setBtwInput('');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '/btw request failed');
    } finally {
      setBtwLoading(false);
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

          <div className="flex items-center gap-2">
            {activeSessionId && (
              <>
                <button
                  onClick={() => setBtwOpen((v) => !v)}
                  className={`flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-xs cursor-pointer ${
                    btwOpen
                      ? 'border-indigo-500/50 bg-indigo-500/10 text-indigo-500'
                      : 'border-zinc-200 dark:border-zinc-800 text-zinc-600 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100'
                  }`}
                  title="Ask an ephemeral /btw side question"
                >
                  <MessageCircleQuestion className="w-3.5 h-3.5" />
                  /btw
                </button>
                <button
                  onClick={handleExportMarkdown}
                  disabled={exporting}
                  className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs text-zinc-600 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer disabled:opacity-50"
                  title="Export session as Markdown"
                >
                  <Download className="w-3.5 h-3.5" />
                  {exporting ? 'Exporting…' : 'Export MD'}
                </button>
              </>
            )}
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
          </div>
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
            <MessageBubble
              key={m.id}
              message={m}
              onFork={
                activeSessionId && !m.id.startsWith('local-')
                  ? () => handleForkFromMessage(m.id)
                  : undefined
              }
              forking={forkingId === m.id}
            />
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
                  <AssistantContent content={liveState.content} />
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

        {/* /btw Side Question Panel & Callout */}
        {(btwOpen || btwResult) && activeSessionId && (
          <div className="px-4 py-2.5 border-t border-zinc-200 dark:border-zinc-800/80 bg-indigo-500/5 space-y-2">
            <div className="max-w-4xl mx-auto space-y-2">
              {btwOpen && (
                <form onSubmit={handleBtwSubmit} className="flex items-center gap-2">
                  <span className="text-[11px] font-mono font-semibold text-indigo-500 shrink-0">
                    /btw
                  </span>
                  <input
                    value={btwInput}
                    onChange={(e) => setBtwInput(e.target.value)}
                    placeholder="Ask an ephemeral side question without adding to chat history…"
                    className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 px-3 py-1.5 text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                  />
                  <button
                    type="submit"
                    disabled={btwLoading || !btwInput.trim()}
                    className="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium cursor-pointer"
                  >
                    {btwLoading ? 'Asking…' : 'Ask'}
                  </button>
                  <button
                    type="button"
                    onClick={() => setBtwOpen(false)}
                    className="p-1 text-zinc-400 hover:text-zinc-600 dark:hover:text-zinc-200 cursor-pointer"
                    title="Close /btw input"
                  >
                    <X className="w-3.5 h-3.5" />
                  </button>
                </form>
              )}

              {btwResult && (
                <div className="rounded-xl border border-indigo-500/30 bg-white dark:bg-zinc-900 p-3 text-xs space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-indigo-500">
                      /btw: {btwResult.question}
                    </span>
                    <button
                      type="button"
                      onClick={() => setBtwResult(null)}
                      className="p-0.5 text-zinc-400 hover:text-zinc-600 dark:hover:text-zinc-200 cursor-pointer"
                      title="Dismiss"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  </div>
                  <MarkdownView content={btwResult.answer} />
                </div>
              )}
            </div>
          </div>
        )}

        {/* Composer */}
        <div className="p-4 border-t border-zinc-200 dark:border-zinc-800/80 bg-white/70 dark:bg-zinc-950/70">
          <div className="max-w-4xl mx-auto space-y-2">
            {attachedImages.length > 0 && (
              <div className="flex flex-wrap gap-2">
                {attachedImages.map((src, idx) => (
                  <div
                    key={idx}
                    className="relative group rounded-lg overflow-hidden border border-zinc-200 dark:border-zinc-700 bg-zinc-100 dark:bg-zinc-900"
                  >
                    <img
                      src={src}
                      alt={`Attachment ${idx + 1}`}
                      className="w-16 h-16 object-cover block"
                    />
                    <button
                      type="button"
                      onClick={() => handleRemoveImage(idx)}
                      className="absolute top-1 right-1 p-0.5 rounded-full bg-zinc-950/75 text-white hover:bg-red-600 transition-colors cursor-pointer"
                      title="Remove image"
                    >
                      <X className="w-3 h-3" />
                    </button>
                  </div>
                ))}
              </div>
            )}
            <div className="flex items-end gap-2">
              <input
                ref={fileInputRef}
                type="file"
                accept="image/*"
                multiple
                onChange={handleFileChange}
                className="hidden"
              />
              <button
                type="button"
                onClick={() => fileInputRef.current?.click()}
                disabled={streaming || attachedImages.length >= MAX_IMAGES}
                title="Attach image (max 4, 5 MB each)"
                className="h-10 px-3 rounded-xl border border-zinc-300 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 text-zinc-600 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 disabled:opacity-40 flex items-center justify-center cursor-pointer"
              >
                <ImagePlus className="w-4 h-4" />
              </button>
              <textarea
                rows={2}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onPaste={handlePaste}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey) {
                    e.preventDefault();
                    handleSend();
                  }
                }}
                placeholder="Message your agent… (Enter to send, Shift+Enter for newline, paste or attach images)"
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
                  disabled={!input.trim() && attachedImages.length === 0}
                  className="h-10 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium flex items-center gap-1.5 cursor-pointer"
                >
                  <Send className="w-3.5 h-3.5" />
                  Send
                </button>
              )}
            </div>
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

function extractThinking(content: string): {
  thinking: string;
  answer: string;
} {
  const openTag = '<think>';
  const closeTag = '</think>';
  const thinkParts: string[] = [];
  const answerParts: string[] = [];

  let rest = content;
  while (rest.length > 0) {
    const lower = rest.toLowerCase();
    const openIdx = lower.indexOf(openTag);
    if (openIdx < 0) {
      answerParts.push(rest);
      break;
    }
    if (openIdx > 0) {
      answerParts.push(rest.slice(0, openIdx));
    }
    const afterOpen = rest.slice(openIdx + openTag.length);
    const closeIdx = afterOpen.toLowerCase().indexOf(closeTag);
    if (closeIdx < 0) {
      const t = afterOpen.trim();
      if (t) thinkParts.push(t);
      break;
    }
    const t = afterOpen.slice(0, closeIdx).trim();
    if (t) thinkParts.push(t);
    rest = afterOpen.slice(closeIdx + closeTag.length);
  }

  return {
    thinking: thinkParts.join('\n\n').trim(),
    answer: answerParts.join('').trim(),
  };
}

const AssistantContent: React.FC<{ content: string }> = ({ content }) => {
  const { thinking, answer } = extractThinking(content);
  return (
    <div className="space-y-2.5">
      {thinking && (
        <details className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/60 px-3 py-2 text-xs">
          <summary className="cursor-pointer select-none font-medium text-zinc-500 dark:text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200">
            Reasoning
          </summary>
          <div className="mt-2 pt-2 border-t border-zinc-200 dark:border-zinc-800 text-zinc-600 dark:text-zinc-400 whitespace-pre-wrap font-mono text-[11px]">
            {thinking}
          </div>
        </details>
      )}
      {answer && <MarkdownView content={answer} />}
    </div>
  );
};

const MessageBubble: React.FC<{
  message: ChatMessage;
  onFork?: () => void;
  forking?: boolean;
}> = ({ message, onFork, forking }) => {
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

  let attachedImgs: string[] = Array.isArray(message.images)
    ? message.images
    : [];
  if (attachedImgs.length === 0 && message.metadata_json) {
    try {
      const meta = JSON.parse(message.metadata_json);
      if (meta && Array.isArray(meta.images)) {
        attachedImgs = meta.images.filter(
          (v: unknown): v is string => typeof v === 'string',
        );
      }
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
    <div className={`group flex ${isUser ? 'justify-end' : 'justify-start'}`}>
      <div
        className={`relative max-w-3xl rounded-2xl px-4 py-3 ${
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
          <div className="space-y-2">
            {attachedImgs.length > 0 && (
              <div className="flex flex-wrap gap-2">
                {attachedImgs.map((src, idx) => (
                  <img
                    key={idx}
                    src={src}
                    alt={`Attachment ${idx + 1}`}
                    className="max-h-48 max-w-full rounded-lg object-contain border border-white/20"
                  />
                ))}
              </div>
            )}
            {message.content && (
              <div className="whitespace-pre-wrap">{message.content}</div>
            )}
          </div>
        ) : (
          <AssistantContent content={message.content || ''} />
        )}
        {onFork && (
          <div className="mt-2 flex justify-end opacity-0 group-hover:opacity-100 transition-opacity">
            <button
              type="button"
              onClick={onFork}
              disabled={forking}
              title="Fork session from this message"
              className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11px] cursor-pointer ${
                isUser
                  ? 'bg-white/15 hover:bg-white/25 text-white'
                  : 'bg-zinc-100 dark:bg-zinc-800 hover:bg-zinc-200 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300'
              }`}
            >
              <GitBranch className="w-3 h-3" />
              {forking ? 'Forking…' : 'Fork'}
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
