import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Plus,
  Trash2,
  ArrowUp,
  Square,
  ImagePlus,
  PanelRightOpen,
  PanelRightClose,
  Wrench,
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
  Sparkles,
  Search,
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

interface ReplyMeta {
  sessionId: string;
  recalledCount?: number;
  provider?: string;
  model?: string;
  memoryMs?: number;
  ttftMs?: number;
  totalMs?: number;
  totalTokens?: number;
}

interface SlashCommandDef {
  name: '/btw' | '/export' | '/fork' | '/new' | '/memory';
  argHint?: string;
  description: string;
  takesArgs: boolean;
  icon: React.FC<{ className?: string }>;
}

const SLASH_COMMANDS: SlashCommandDef[] = [
  {
    name: '/btw',
    argHint: '<question>',
    description: 'Ask a quick side question without saving to chat history',
    takesArgs: true,
    icon: MessageCircleQuestion,
  },
  {
    name: '/memory',
    argHint: '<query>',
    description: 'Search Kestrel memory inline and preview top matches',
    takesArgs: true,
    icon: Search,
  },
  {
    name: '/export',
    description: 'Export this conversation to Markdown',
    takesArgs: false,
    icon: Download,
  },
  {
    name: '/fork',
    description: 'Fork this conversation from the latest message',
    takesArgs: false,
    icon: GitBranch,
  },
  {
    name: '/new',
    description: 'Start a fresh chat session',
    takesArgs: false,
    icon: Plus,
  },
];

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
  const [replyMeta, setReplyMeta] = useState<ReplyMeta | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const [btwLoading, setBtwLoading] = useState(false);
  const [btwResult, setBtwResult] = useState<{
    question: string;
    answer: string;
  } | null>(null);

  const [memoryLoading, setMemoryLoading] = useState(false);
  const [memoryResult, setMemoryResult] = useState<{
    query: string;
    hits: Memory[];
  } | null>(null);

  const [slashDismissed, setSlashDismissed] = useState(false);
  const [slashIndex, setSlashIndex] = useState(0);

  const [exporting, setExporting] = useState(false);
  const [forkingId, setForkingId] = useState<string | null>(null);

  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerMemories, setDrawerMemories] = useState<Memory[]>([]);
  const [pinnedFacts, setPinnedFacts] = useState<PinnedFact[]>([]);
  const [handoffs, setHandoffs] = useState<AgentHandoff[]>([]);

  const abortRef = useRef<AbortController | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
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

  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [input]);

  const slashMatches = useMemo(() => {
    if (!input.startsWith('/') || input.includes('\n')) return [];
    if (input.includes(' ')) return [];
    const query = input.toLowerCase();
    return SLASH_COMMANDS.filter((c) => c.name.startsWith(query));
  }, [input]);

  const showSlashPopover = !slashDismissed && slashMatches.length > 0;

  useEffect(() => {
    setSlashIndex(0);
    setSlashDismissed(false);
  }, [input]);

  const loadSessions = async () => {
    try {
      const list = await api.listSessions();
      const arr = Array.isArray(list) ? list : [];
      setSessions(arr);
      if (arr.length > 0 && !activeSessionId) {
        setActiveSessionId(arr[0].id);
      }
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to load chat sessions',
      );
    }
  };

  const loadMessages = async (sessionId: string) => {
    try {
      const msgs = await api.getSessionMessages(sessionId);
      setMessages(Array.isArray(msgs) ? msgs : []);
    } catch (err) {
      setMessages([]);
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to load messages',
      );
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
    setErrorMsg(null);
    try {
      await api.deleteSession(id);
      setSessions((prev) => prev.filter((s) => s.id !== id));
      if (activeSessionId === id) {
        setActiveSessionId(null);
      }
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to delete session',
      );
    }
  };

  const handleAgentChange = async (agentId: string) => {
    setSelectedAgentId(agentId);
    if (!activeSessionId) return;
    setErrorMsg(null);
    try {
      const updated = await api.updateSession(activeSessionId, {
        agent_id: agentId,
        project_id: selectedProjectId || '',
      });
      setSessions((prev) =>
        prev.map((s) => (s.id === activeSessionId ? { ...s, ...updated } : s)),
      );
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to update session agent',
      );
    }
  };

  const handleProjectChange = async (projectId: string) => {
    setSelectedProjectId(projectId);
    if (!activeSessionId) return;
    setErrorMsg(null);
    try {
      const updated = await api.updateSession(activeSessionId, {
        agent_id: selectedAgentId || undefined,
        project_id: projectId || '',
      });
      setSessions((prev) =>
        prev.map((s) => (s.id === activeSessionId ? { ...s, ...updated } : s)),
      );
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Failed to update session project',
      );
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

  const runBtwCommand = async (question: string) => {
    const q = question.trim();
    if (!q) {
      setErrorMsg('Usage: /btw <question>');
      return;
    }
    if (!activeSessionId) {
      setErrorMsg('Start or select a chat session before using /btw.');
      return;
    }
    if (btwLoading) return;
    setBtwLoading(true);
    setErrorMsg(null);
    setInput('');
    try {
      const res = await api.btwSession(activeSessionId, q);
      setBtwResult({ question: q, answer: res?.answer ?? '' });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '/btw request failed');
    } finally {
      setBtwLoading(false);
    }
  };

  const runMemoryCommand = async (query: string) => {
    const q = query.trim();
    if (!q) {
      setErrorMsg('Usage: /memory <query>');
      return;
    }
    if (memoryLoading) return;
    setMemoryLoading(true);
    setErrorMsg(null);
    setInput('');
    try {
      const hits = await api.searchMemories({
        query: q,
        ...(selectedProjectId
          ? { drawer_kind: 'project', drawer_key: selectedProjectId }
          : {}),
        limit: 5,
      });
      setMemoryResult({ query: q, hits: Array.isArray(hits) ? hits : [] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '/memory search failed');
    } finally {
      setMemoryLoading(false);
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
        setSessions((prev) => [
          forked,
          ...prev.filter((s) => s.id !== forked.id),
        ]);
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

  const executeSlashCommand = async (raw: string): Promise<boolean> => {
    const trimmed = raw.trim();
    if (!trimmed.startsWith('/')) return false;

    const spaceIdx = trimmed.indexOf(' ');
    const cmd = (
      spaceIdx >= 0 ? trimmed.slice(0, spaceIdx) : trimmed
    ).toLowerCase();
    const arg = spaceIdx >= 0 ? trimmed.slice(spaceIdx + 1).trim() : '';

    if (cmd === '/btw') {
      await runBtwCommand(arg);
      return true;
    }
    if (cmd === '/memory') {
      await runMemoryCommand(arg);
      return true;
    }
    if (cmd === '/export') {
      setInput('');
      if (!activeSessionId) {
        setErrorMsg('Select a chat session to export.');
      } else {
        await handleExportMarkdown();
      }
      return true;
    }
    if (cmd === '/fork') {
      setInput('');
      const latestPersisted = [...messages]
        .reverse()
        .find((m) => !m.id.startsWith('local-'));
      if (!activeSessionId || !latestPersisted) {
        setErrorMsg('No saved messages available to fork.');
      } else {
        await handleForkFromMessage(latestPersisted.id);
      }
      return true;
    }
    if (cmd === '/new') {
      setInput('');
      await handleNewSession();
      return true;
    }

    return false;
  };

  const applySlashSelection = (
    cmd: SlashCommandDef,
    executeImmediate: boolean,
  ) => {
    if (cmd.takesArgs) {
      setInput(`${cmd.name} `);
      setSlashDismissed(true);
      textareaRef.current?.focus();
    } else if (executeImmediate) {
      setSlashDismissed(true);
      void executeSlashCommand(cmd.name);
    } else {
      setInput(cmd.name);
      setSlashDismissed(true);
      textareaRef.current?.focus();
    }
  };

  const handleSend = async () => {
    const text = input.trim();
    const imagesToSend = [...attachedImages];
    if ((!text && imagesToSend.length === 0) || streaming) return;

    if (text.startsWith('/') && imagesToSend.length === 0) {
      const handled = await executeSlashCommand(text);
      if (handled) return;
    }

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
    setReplyMeta({ sessionId });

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
          if (ev.event === 'meta') {
            setReplyMeta((prev) => ({
              ...(prev ?? { sessionId: sessionId! }),
              sessionId: sessionId!,
              recalledCount:
                typeof d.recalled_count === 'number'
                  ? d.recalled_count
                  : prev?.recalledCount,
              provider: d.provider ? String(d.provider) : prev?.provider,
              model: d.model ? String(d.model) : prev?.model,
            }));
          } else if (ev.event === 'delta') {
            const chunk = String(d.text ?? d.delta ?? d.content ?? '');
            setLiveState((prev) =>
              prev ? { ...prev, content: prev.content + chunk } : prev,
            );
          } else if (ev.event === 'tool_start') {
            const rawId = d.tool_call_id || d.id;
            const tc: ToolCallItem = {
              id: rawId ? String(rawId) : undefined,
              name: String(d.name ?? d.tool_name ?? 'tool'),
              arguments: d.arguments ?? d.params ?? d.input,
              status: 'running',
            };
            setLiveState((prev) =>
              prev
                ? { ...prev, toolCalls: [...prev.toolCalls, tc] }
                : prev,
            );
          } else if (ev.event === 'tool_result') {
            const name = String(d.name ?? d.tool_name ?? '');
            const rawId = d.tool_call_id || d.id;
            const id = rawId ? String(rawId) : undefined;
            const isErr = Boolean(d.is_error);
            const output = d.output ?? d.result;
            setLiveState((prev) => {
              if (!prev) return prev;
              const nextCalls = [...prev.toolCalls];
              const idx = nextCalls.findIndex(
                (t) =>
                  (id && t.id === id) ||
                  (t.name === name && t.status === 'running'),
              );
              const updated: ToolCallItem = {
                ...(idx >= 0 ? nextCalls[idx] : { id, name }),
                result: isErr ? undefined : output,
                error: isErr
                  ? typeof output === 'string'
                    ? output
                    : JSON.stringify(output ?? 'Tool error')
                  : undefined,
                status: isErr ? 'error' : 'done',
              };
              if (idx >= 0) nextCalls[idx] = updated;
              else nextCalls.push(updated);
              return { ...prev, toolCalls: nextCalls };
            });
          } else if (ev.event === 'approval_required') {
            const appr = (
              d.approval && typeof d.approval === 'object' ? d.approval : d
            ) as Record<string, unknown>;
            const approval: InlineApproval = {
              id: String(appr.id ?? d.approval_id ?? ''),
              tool_name: String(appr.tool_name ?? d.tool_name ?? 'tool'),
              params: appr.params_json ?? d.params_json ?? d.params ?? {},
              reason:
                (appr.reason ?? d.reason)
                  ? String(appr.reason ?? d.reason)
                  : undefined,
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
            const timings =
              d.timings && typeof d.timings === 'object'
                ? (d.timings as Record<string, unknown>)
                : undefined;
            const usage =
              d.usage && typeof d.usage === 'object'
                ? (d.usage as Record<string, unknown>)
                : undefined;
            setReplyMeta((prev) => ({
              ...(prev ?? { sessionId: sessionId! }),
              sessionId: sessionId!,
              memoryMs:
                typeof timings?.memory_ms === 'number'
                  ? timings.memory_ms
                  : prev?.memoryMs,
              ttftMs:
                typeof timings?.ttft_ms === 'number'
                  ? timings.ttft_ms
                  : prev?.ttftMs,
              totalMs:
                typeof timings?.total_ms === 'number'
                  ? timings.total_ms
                  : prev?.totalMs,
              totalTokens:
                typeof usage?.total_tokens === 'number'
                  ? usage.total_tokens
                  : prev?.totalTokens,
            }));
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
        await loadMessages(sessionId);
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
      if (activeSessionId) {
        await loadMessages(activeSessionId);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Approval failed');
    }
  };

  const handleComposerKeyDown = (
    e: React.KeyboardEvent<HTMLTextAreaElement>,
  ) => {
    if (showSlashPopover) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSlashIndex((i) => (i + 1) % slashMatches.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSlashIndex(
          (i) => (i - 1 + slashMatches.length) % slashMatches.length,
        );
        return;
      }
      if (e.key === 'Tab') {
        e.preventDefault();
        applySlashSelection(slashMatches[slashIndex], false);
        return;
      }
      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault();
        applySlashSelection(slashMatches[slashIndex], true);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        setSlashDismissed(true);
        return;
      }
    }

    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      handleSend();
    }
  };

  return (
    <div className="h-full min-h-0 flex overflow-hidden bg-zinc-50/40 dark:bg-zinc-950">
      {/* Left Session Sidebar */}
      <aside className="w-60 shrink-0 min-h-0 flex flex-col border-r border-black/[0.06] dark:border-white/[0.07] bg-white/60 dark:bg-white/[0.02] backdrop-blur-xl">
        <div className="p-3 shrink-0">
          <button
            onClick={handleNewSession}
            className="w-full h-9 flex items-center justify-center gap-2 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] shadow-[inset_0_1px_0_rgba(255,255,255,0.12)] cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            New Chat
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto px-2 pb-3 space-y-0.5">
          {sessions.length === 0 ? (
            <p className="text-xs text-zinc-500 px-2 py-6 text-center">
              No sessions yet
            </p>
          ) : (
            sessions.map((s) => {
              const active = s.id === activeSessionId;
              return (
                <div
                  key={s.id}
                  onClick={() => setActiveSessionId(s.id)}
                  className={`group flex items-center justify-between px-2.5 py-2 rounded-xl text-xs cursor-pointer transition-all duration-150 ${
                    active
                      ? 'bg-black/[0.06] dark:bg-white/[0.08] text-zinc-950 dark:text-white font-medium shadow-[inset_0_1px_0_rgba(255,255,255,0.08)]'
                      : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.04] hover:text-zinc-900 dark:hover:text-zinc-200'
                  }`}
                >
                  <span className="truncate">{s.title || 'Untitled Chat'}</span>
                  <button
                    onClick={(e) => handleDeleteSession(s.id, e)}
                    className="opacity-0 group-hover:opacity-100 p-1 rounded-lg hover:text-red-500 transition-all duration-150 cursor-pointer"
                    title="Delete session"
                  >
                    <Trash2 className="w-3 h-3" />
                  </button>
                </div>
              );
            })
          )}
        </div>
      </aside>

      {/* Center Chat Area */}
      <div className="flex-1 min-w-0 min-h-0 flex flex-col">
        {/* Minimal Header Bar */}
        <header className="h-13 shrink-0 px-5 border-b border-black/[0.06] dark:border-white/[0.07] flex items-center justify-between gap-3 bg-white/50 dark:bg-white/[0.02] backdrop-blur-xl">
          <div className="flex items-center gap-2 min-w-0">
            <select
              value={selectedAgentId}
              onChange={(e) => handleAgentChange(e.target.value)}
              className="rounded-lg border border-black/[0.07] dark:border-white/[0.08] bg-black/[0.03] dark:bg-white/[0.05] hover:bg-black/[0.06] dark:hover:bg-white/[0.08] px-2.5 py-1.5 text-xs font-medium text-zinc-800 dark:text-zinc-200 focus:outline-none transition-colors cursor-pointer"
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
              onChange={(e) => handleProjectChange(e.target.value)}
              className="rounded-lg border border-black/[0.07] dark:border-white/[0.08] bg-black/[0.03] dark:bg-white/[0.05] hover:bg-black/[0.06] dark:hover:bg-white/[0.08] px-2.5 py-1.5 text-xs text-zinc-700 dark:text-zinc-300 focus:outline-none transition-colors cursor-pointer"
            >
              <option value="">No Project Scope</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>

          <div className="flex items-center gap-1">
            {activeSessionId && (
              <button
                onClick={handleExportMarkdown}
                disabled={exporting}
                className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-black/[0.04] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer disabled:opacity-40"
                title="Export session as Markdown (/export)"
              >
                <Download className="w-3.5 h-3.5" />
                <span>{exporting ? 'Exporting…' : 'Export'}</span>
              </button>
            )}
            <button
              onClick={() => setDrawerOpen((v) => !v)}
              className={`flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs transition-all duration-150 cursor-pointer ${
                drawerOpen
                  ? 'bg-black/[0.06] dark:bg-white/[0.08] text-zinc-900 dark:text-zinc-100'
                  : 'text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-black/[0.04] dark:hover:bg-white/[0.06]'
              }`}
            >
              {drawerOpen ? (
                <PanelRightClose className="w-3.5 h-3.5" />
              ) : (
                <PanelRightOpen className="w-3.5 h-3.5" />
              )}
              <span>Context</span>
            </button>
          </div>
        </header>

        {/* Scrollable Message Stream */}
        <div className="flex-1 min-h-0 overflow-y-auto px-4 md:px-8 py-6">
          <div className="max-w-3xl mx-auto space-y-6">
            {messages.length === 0 && !liveState && (
              <div className="py-24 flex flex-col items-center justify-center text-center max-w-md mx-auto">
                <div className="w-10 h-10 rounded-2xl bg-black/[0.04] dark:bg-white/[0.05] border border-black/[0.07] dark:border-white/[0.08] shadow-[inset_0_1px_0_rgba(255,255,255,0.1)] flex items-center justify-center mb-4">
                  <Sparkles className="w-4 h-4 text-zinc-600 dark:text-zinc-300" />
                </div>
                <p className="text-sm font-medium text-zinc-800 dark:text-zinc-200 mb-1.5">
                  Ready to collaborate
                </p>
                <p className="text-xs text-zinc-500 dark:text-zinc-400 leading-relaxed">
                  Select an agent above and start typing. Use{' '}
                  <kbd className="px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] font-mono text-[11px] text-zinc-700 dark:text-zinc-300">
                    /
                  </kbd>{' '}
                  for quick commands like <code className="font-mono">/btw</code>{' '}
                  and <code className="font-mono">/memory</code>.
                </p>
              </div>
            )}

            {messages.map((m) => (
              <MessageRow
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

            {!streaming &&
              replyMeta &&
              replyMeta.sessionId === activeSessionId &&
              messages.length > 0 &&
              messages[messages.length - 1]?.role === 'assistant' && (() => {
                const parts: string[] = [];
                if (replyMeta.memoryMs !== undefined) {
                  parts.push(`${replyMeta.memoryMs}ms mem`);
                }
                if (replyMeta.ttftMs !== undefined) {
                  parts.push(`${replyMeta.ttftMs}ms ttft`);
                }
                if (replyMeta.totalMs !== undefined) {
                  parts.push(`${replyMeta.totalMs}ms total`);
                }
                if (replyMeta.recalledCount !== undefined) {
                  parts.push(
                    `${replyMeta.recalledCount} ${replyMeta.recalledCount === 1 ? 'memory' : 'memories'}`,
                  );
                }
                if (replyMeta.totalTokens !== undefined && replyMeta.totalTokens > 0) {
                  parts.push(`${replyMeta.totalTokens} tok`);
                }
                if (replyMeta.model) {
                  parts.push(
                    replyMeta.provider
                      ? `${replyMeta.provider}/${replyMeta.model}`
                      : replyMeta.model,
                  );
                }
                if (parts.length === 0) return null;
                return (
                  <div className="text-[11px] font-mono text-zinc-400 dark:text-zinc-500 -mt-3 select-none">
                    {parts.join(' · ')}
                  </div>
                );
              })()}

            {liveState && (
              <div className="space-y-3">
                {liveState.toolCalls.map((tc, i) => (
                  <ToolCallRow key={i} tool={tc} />
                ))}

                {liveState.approvals.map((ap) => (
                  <div
                    key={ap.id}
                    className="rounded-2xl border border-amber-500/25 bg-amber-500/[0.06] backdrop-blur-xl shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] p-4 space-y-2.5 transition-all duration-150"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2 text-xs font-medium text-amber-600 dark:text-amber-400">
                        <ShieldAlert className="w-4 h-4 shrink-0" />
                        <span>Approval Required:</span>
                        <code className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-amber-500/10">
                          {ap.tool_name}
                        </code>
                      </div>
                      <span className="text-[10px] uppercase tracking-wider font-medium text-zinc-500 dark:text-zinc-400">
                        {ap.status}
                      </span>
                    </div>
                    {ap.reason && (
                      <p className="text-xs text-zinc-600 dark:text-zinc-300">
                        {ap.reason}
                      </p>
                    )}
                    <pre className="text-[11px] font-mono bg-black/[0.04] dark:bg-black/40 text-zinc-800 dark:text-zinc-200 p-2.5 rounded-xl overflow-x-auto">
                      {typeof ap.params === 'string'
                        ? ap.params
                        : JSON.stringify(ap.params, null, 2)}
                    </pre>
                    {ap.status === 'pending' && (
                      <div className="flex items-center gap-2 pt-0.5">
                        <button
                          onClick={() => handleInlineApproval(ap.id, true)}
                          className="flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium transition-all duration-150 active:scale-95 cursor-pointer"
                        >
                          <Check className="w-3.5 h-3.5" />
                          Approve
                        </button>
                        <button
                          onClick={() => handleInlineApproval(ap.id, false)}
                          className="flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-black/[0.06] dark:bg-white/[0.08] hover:bg-red-500/15 hover:text-red-600 dark:hover:text-red-400 text-zinc-700 dark:text-zinc-300 text-xs font-medium transition-all duration-150 active:scale-95 cursor-pointer"
                        >
                          <X className="w-3.5 h-3.5" />
                          Deny
                        </button>
                      </div>
                    )}
                  </div>
                ))}

                <div className="w-full text-sm text-zinc-800 dark:text-zinc-200 leading-relaxed">
                  {liveState.content ? (
                    <AssistantContent content={liveState.content} />
                  ) : (
                    <div className="flex items-center gap-2 text-xs text-zinc-400 py-1">
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                      <span>Thinking…</span>
                    </div>
                  )}
                </div>
              </div>
            )}

            {errorMsg && (
              <div className="rounded-2xl border border-red-500/25 bg-red-500/[0.08] backdrop-blur-xl px-4 py-2.5 text-xs text-red-600 dark:text-red-400 flex items-center justify-between gap-2">
                <span>{errorMsg}</span>
                <button
                  type="button"
                  onClick={() => setErrorMsg(null)}
                  className="p-0.5 rounded hover:bg-red-500/15 cursor-pointer"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            )}

            <div ref={bottomRef} />
          </div>
        </div>

        {/* Floating Bottom Dock: Callouts + Slash Popover + Unified Glass Composer */}
        <div className="shrink-0 px-4 md:px-8 pb-5 pt-2">
          <div className="max-w-3xl mx-auto w-full relative space-y-2.5">
            {/* /btw Floating Glass Callout */}
            {(btwLoading || btwResult) && (
              <div className="rounded-2xl backdrop-blur-2xl bg-white/80 dark:bg-white/[0.06] border border-black/10 dark:border-white/[0.1] shadow-[0_12px_36px_-10px_rgba(0,0,0,0.16),inset_0_1px_0_rgba(255,255,255,0.12)] p-3.5 text-xs space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="px-1.5 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.08] font-mono text-[10px] font-medium text-zinc-700 dark:text-zinc-300 shrink-0">
                      /btw
                    </span>
                    <span className="font-medium text-zinc-800 dark:text-zinc-200 truncate">
                      {btwLoading ? 'Asking side question…' : btwResult?.question}
                    </span>
                  </div>
                  {!btwLoading && (
                    <button
                      type="button"
                      onClick={() => setBtwResult(null)}
                      className="p-1 rounded-lg text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 hover:bg-black/[0.05] dark:hover:bg-white/[0.08] transition-colors cursor-pointer"
                      title="Dismiss"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  )}
                </div>
                {btwLoading ? (
                  <div className="flex items-center gap-2 text-zinc-400">
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    <span>Thinking without saving to history…</span>
                  </div>
                ) : (
                  btwResult && (
                    <div className="text-zinc-700 dark:text-zinc-300">
                      <MarkdownView content={btwResult.answer} />
                    </div>
                  )
                )}
              </div>
            )}

            {/* /memory Floating Glass Callout */}
            {(memoryLoading || memoryResult) && (
              <div className="rounded-2xl backdrop-blur-2xl bg-white/80 dark:bg-white/[0.06] border border-black/10 dark:border-white/[0.1] shadow-[0_12px_36px_-10px_rgba(0,0,0,0.16),inset_0_1px_0_rgba(255,255,255,0.12)] p-3.5 text-xs space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="px-1.5 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.08] font-mono text-[10px] font-medium text-zinc-700 dark:text-zinc-300 shrink-0">
                      /memory
                    </span>
                    <span className="font-medium text-zinc-800 dark:text-zinc-200 truncate">
                      {memoryLoading
                        ? 'Searching memory…'
                        : `Matches for "${memoryResult?.query}"`}
                    </span>
                  </div>
                  {!memoryLoading && (
                    <button
                      type="button"
                      onClick={() => setMemoryResult(null)}
                      className="p-1 rounded-lg text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 hover:bg-black/[0.05] dark:hover:bg-white/[0.08] transition-colors cursor-pointer"
                      title="Dismiss"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  )}
                </div>
                {memoryLoading ? (
                  <div className="flex items-center gap-2 text-zinc-400">
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    <span>Searching Kestrel memory…</span>
                  </div>
                ) : memoryResult && memoryResult.hits.length === 0 ? (
                  <p className="text-zinc-500 dark:text-zinc-400">
                    No matching memories found.
                  </p>
                ) : (
                  <div className="space-y-1.5">
                    {memoryResult?.hits.map((m) => (
                      <div
                        key={m.id}
                        className="rounded-xl border border-black/[0.06] dark:border-white/[0.07] bg-black/[0.03] dark:bg-white/[0.04] px-3 py-2 space-y-1"
                      >
                        <div className="flex items-center justify-between text-[10px] text-zinc-500 dark:text-zinc-400">
                          <span className="uppercase tracking-wider font-medium text-zinc-700 dark:text-zinc-300">
                            {m.drawer_kind}
                            {m.topic_key ? ` · ${m.topic_key}` : ''}
                          </span>
                          <span>v{m.version}</span>
                        </div>
                        <p className="text-zinc-700 dark:text-zinc-300 line-clamp-2">
                          {m.content}
                        </p>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {/* Slash Command Popover */}
            {showSlashPopover && (
              <div className="absolute bottom-full left-0 right-0 mb-2 z-30 rounded-2xl backdrop-blur-2xl bg-white/90 dark:bg-zinc-900/90 border border-black/10 dark:border-white/[0.12] shadow-[0_16px_48px_-12px_rgba(0,0,0,0.28),inset_0_1px_0_rgba(255,255,255,0.12)] p-1.5">
                {slashMatches.map((cmd, idx) => {
                  const Icon = cmd.icon;
                  const selected = idx === slashIndex;
                  return (
                    <button
                      key={cmd.name}
                      type="button"
                      onMouseEnter={() => setSlashIndex(idx)}
                      onClick={() => applySlashSelection(cmd, !cmd.takesArgs)}
                      className={`w-full flex items-center justify-between gap-3 px-3 py-2 rounded-xl text-left text-xs transition-colors duration-100 cursor-pointer ${
                        selected
                          ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white'
                          : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05]'
                      }`}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <Icon className="w-3.5 h-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
                        <span className="font-mono font-medium text-zinc-900 dark:text-zinc-100">
                          {cmd.name}
                        </span>
                        {cmd.argHint && (
                          <span className="font-mono text-[11px] text-zinc-400 dark:text-zinc-500">
                            {cmd.argHint}
                          </span>
                        )}
                      </div>
                      <span className="text-[11px] text-zinc-500 dark:text-zinc-400 truncate">
                        {cmd.description}
                      </span>
                    </button>
                  );
                })}
              </div>
            )}

            {/* Unified Floating Glass Composer */}
            <div className="rounded-2xl backdrop-blur-2xl bg-white/75 dark:bg-white/[0.06] border border-black/10 dark:border-white/[0.1] shadow-[0_12px_40px_-12px_rgba(0,0,0,0.18),inset_0_1px_0_rgba(255,255,255,0.12)] px-4 pt-3.5 pb-2.5 transition-all duration-150 focus-within:border-black/20 dark:focus-within:border-white/20">
              {attachedImages.length > 0 && (
                <div className="flex flex-wrap gap-2 mb-2.5">
                  {attachedImages.map((src, idx) => (
                    <div
                      key={idx}
                      className="relative group rounded-xl overflow-hidden border border-black/10 dark:border-white/10 bg-black/5 dark:bg-white/5"
                    >
                      <img
                        src={src}
                        alt={`Attachment ${idx + 1}`}
                        className="w-14 h-14 object-cover block"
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

              <textarea
                ref={textareaRef}
                rows={1}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onPaste={handlePaste}
                onKeyDown={handleComposerKeyDown}
                placeholder="Message your agent… (type / for commands)"
                className="w-full resize-none border-0 bg-transparent p-0 text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 dark:placeholder:text-zinc-500 focus:outline-none focus:ring-0 overflow-y-auto max-h-40 leading-relaxed"
              />

              <div className="mt-2 flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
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
                    className="h-9 w-9 rounded-xl flex items-center justify-center shrink-0 transition-all duration-150 active:scale-95 text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-black/[0.05] dark:hover:bg-white/[0.08] disabled:opacity-40 cursor-pointer"
                  >
                    <ImagePlus className="w-4 h-4" />
                  </button>
                  <span className="text-[11px] text-zinc-400 dark:text-zinc-500 select-none hidden sm:inline">
                    <code className="font-mono">/</code> commands · Enter to send
                  </span>
                </div>

                {streaming ? (
                  <button
                    type="button"
                    onClick={handleStop}
                    title="Stop generating"
                    className="h-9 w-9 rounded-xl flex items-center justify-center shrink-0 transition-all duration-150 active:scale-95 bg-red-600 hover:bg-red-500 text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.15)] cursor-pointer"
                  >
                    <Square className="w-3.5 h-3.5 fill-current" />
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={handleSend}
                    disabled={!input.trim() && attachedImages.length === 0}
                    title="Send message"
                    className="h-9 w-9 rounded-xl flex items-center justify-center shrink-0 transition-all duration-150 active:scale-95 bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 disabled:opacity-35 shadow-[inset_0_1px_0_rgba(255,255,255,0.15)] cursor-pointer"
                  >
                    <ArrowUp className="w-4 h-4" />
                  </button>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* Right Memory & Handoff Drawer */}
      {drawerOpen && (
        <aside className="w-76 shrink-0 min-h-0 border-l border-black/[0.06] dark:border-white/[0.07] bg-white/50 dark:bg-white/[0.02] backdrop-blur-xl overflow-y-auto p-4 space-y-5">
          <div>
            <h3 className="text-[11px] font-semibold uppercase tracking-wider text-zinc-500 dark:text-zinc-400 flex items-center gap-1.5 mb-2.5">
              <Pin className="w-3.5 h-3.5 text-zinc-500 dark:text-zinc-400" />
              Pinned Facts
            </h3>
            {pinnedFacts.length === 0 ? (
              <p className="text-xs text-zinc-500">No pinned facts.</p>
            ) : (
              <div className="space-y-1.5">
                {pinnedFacts.map((f) => (
                  <div
                    key={f.id}
                    className="rounded-xl border border-black/[0.06] dark:border-white/[0.08] bg-white/70 dark:bg-white/[0.04] shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] p-2.5 text-xs text-zinc-700 dark:text-zinc-300"
                  >
                    {f.content}
                  </div>
                ))}
              </div>
            )}
          </div>

          <div>
            <h3 className="text-[11px] font-semibold uppercase tracking-wider text-zinc-500 dark:text-zinc-400 flex items-center gap-1.5 mb-2.5">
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
                    className="rounded-xl border border-black/[0.06] dark:border-white/[0.08] bg-white/70 dark:bg-white/[0.04] shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] p-2.5 text-xs space-y-1"
                  >
                    <div className="flex items-center justify-between text-[10px] text-zinc-400">
                      <span className="uppercase font-medium text-zinc-600 dark:text-zinc-300">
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
            <h3 className="text-[11px] font-semibold uppercase tracking-wider text-zinc-500 dark:text-zinc-400 flex items-center gap-1.5 mb-2.5">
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
                      className="rounded-xl border border-black/[0.06] dark:border-white/[0.08] bg-white/70 dark:bg-white/[0.04] shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] p-2.5 text-xs space-y-1"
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

const ToolCallRow: React.FC<{ tool: ToolCallItem }> = ({ tool }) => {
  const [open, setOpen] = useState(false);

  return (
    <div className="rounded-xl border border-black/[0.07] dark:border-white/[0.08] bg-black/[0.02] dark:bg-white/[0.04] backdrop-blur-xl shadow-[inset_0_1px_0_rgba(255,255,255,0.06)] overflow-hidden text-xs transition-all duration-150">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center justify-between px-3 py-2 text-left hover:bg-black/[0.03] dark:hover:bg-white/[0.04] transition-colors duration-150 cursor-pointer"
      >
        <div className="flex items-center gap-2 min-w-0">
          <Wrench className="w-3.5 h-3.5 text-zinc-500 dark:text-zinc-400 shrink-0" />
          <span className="font-mono font-medium text-zinc-800 dark:text-zinc-200 truncate">
            {tool.name}
          </span>
          {tool.status === 'running' && (
            <Loader2 className="w-3 h-3 animate-spin text-amber-500 shrink-0" />
          )}
          {tool.status === 'done' && (
            <span className="text-[10px] px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
              done
            </span>
          )}
          {tool.status === 'error' && (
            <span className="text-[10px] px-1.5 py-0.5 rounded-md bg-red-500/15 text-red-600 dark:text-red-400">
              error
            </span>
          )}
        </div>
        <ChevronRight
          className={`w-3.5 h-3.5 text-zinc-400 transition-transform duration-150 shrink-0 ${
            open ? 'rotate-90' : ''
          }`}
        />
      </button>

      {open && (
        <div className="px-3 pb-3 pt-2 border-t border-black/[0.06] dark:border-white/[0.07] space-y-2">
          {tool.arguments !== undefined && (
            <div>
              <div className="text-[10px] uppercase tracking-wider text-zinc-400 mb-1">
                Arguments
              </div>
              <pre className="font-mono text-[11px] bg-black/[0.05] dark:bg-black/40 text-zinc-800 dark:text-zinc-200 p-2.5 rounded-lg overflow-x-auto">
                {typeof tool.arguments === 'string'
                  ? tool.arguments
                  : JSON.stringify(tool.arguments, null, 2)}
              </pre>
            </div>
          )}
          {tool.result !== undefined && (
            <div>
              <div className="text-[10px] uppercase tracking-wider text-zinc-400 mb-1">
                Result
              </div>
              <pre className="font-mono text-[11px] bg-black/[0.05] dark:bg-black/40 text-zinc-800 dark:text-zinc-200 p-2.5 rounded-lg overflow-x-auto">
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
  const [thinkOpen, setThinkOpen] = useState(false);

  return (
    <div className="space-y-3">
      {thinking && (
        <div className="rounded-xl border border-black/[0.06] dark:border-white/[0.08] bg-black/[0.02] dark:bg-white/[0.03] backdrop-blur-xl text-xs overflow-hidden">
          <button
            type="button"
            onClick={() => setThinkOpen((v) => !v)}
            className="w-full flex items-center gap-2 px-3 py-2 text-left text-zinc-500 dark:text-zinc-400 hover:text-zinc-800 dark:hover:text-zinc-200 transition-colors duration-150 cursor-pointer"
          >
            <ChevronRight
              className={`w-3.5 h-3.5 transition-transform duration-150 ${
                thinkOpen ? 'rotate-90' : ''
              }`}
            />
            <span className="font-medium">Reasoning</span>
          </button>
          {thinkOpen && (
            <div className="px-3 pb-3 pt-2 border-t border-black/[0.05] dark:border-white/[0.06] text-zinc-600 dark:text-zinc-400 whitespace-pre-wrap font-mono text-[11px] leading-relaxed">
              {thinking}
            </div>
          )}
        </div>
      )}
      {answer && <MarkdownView content={answer} />}
    </div>
  );
};

const MessageRow: React.FC<{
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
      <ToolCallRow
        tool={{
          name: message.tool_call_id || 'tool_output',
          result: message.content,
          status: 'done',
        }}
      />
    );
  }

  if (isUser) {
    return (
      <div className="group flex flex-col items-end gap-1">
        <div className="max-w-[82%] rounded-2xl px-4 py-2.5 text-sm bg-black/[0.05] dark:bg-white/[0.08] text-zinc-900 dark:text-zinc-100 border border-black/[0.08] dark:border-white/[0.1] backdrop-blur-xl shadow-[inset_0_1px_0_rgba(255,255,255,0.12)] space-y-2">
          {attachedImgs.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {attachedImgs.map((src, idx) => (
                <img
                  key={idx}
                  src={src}
                  alt={`Attachment ${idx + 1}`}
                  className="max-h-48 max-w-full rounded-xl object-contain border border-black/10 dark:border-white/15"
                />
              ))}
            </div>
          )}
          {message.content && (
            <div className="whitespace-pre-wrap leading-relaxed">
              {message.content}
            </div>
          )}
        </div>
        {onFork && (
          <button
            type="button"
            onClick={onFork}
            disabled={forking}
            title="Fork session from this message"
            className="opacity-0 group-hover:opacity-100 inline-flex items-center gap-1 px-2 py-0.5 rounded-lg text-[11px] text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-black/[0.05] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer"
          >
            <GitBranch className="w-3 h-3" />
            {forking ? 'Forking…' : 'Fork'}
          </button>
        )}
      </div>
    );
  }

  return (
    <div className="group w-full space-y-3 text-sm text-zinc-800 dark:text-zinc-200 leading-relaxed">
      {parsedTools.length > 0 && (
        <div className="space-y-2">
          {parsedTools.map((tc, idx) => (
            <ToolCallRow key={idx} tool={tc} />
          ))}
        </div>
      )}
      <AssistantContent content={message.content || ''} />
      {onFork && (
        <div className="flex justify-start opacity-0 group-hover:opacity-100 transition-opacity duration-150">
          <button
            type="button"
            onClick={onFork}
            disabled={forking}
            title="Fork session from this message"
            className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg text-[11px] text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-black/[0.05] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer"
          >
            <GitBranch className="w-3 h-3" />
            {forking ? 'Forking…' : 'Fork'}
          </button>
        </div>
      )}
    </div>
  );
};
