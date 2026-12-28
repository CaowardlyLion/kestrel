import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Search,
  MessageSquare,
  Users,
  Kanban,
  ShieldAlert,
  Bot,
  Brain,
  FolderGit2,
  ScrollText,
  Settings,
  CornerDownLeft,
  Sparkles,
  HelpCircle,
} from 'lucide-react';
import { useAppStore, type ViewId } from '../stores/appStore';
import { api } from '../api/client';
import type { Memory, MessageSearchHit } from '../api/types';

interface NavTarget {
  id: ViewId;
  label: string;
  hint: string;
  icon: React.ComponentType<{ className?: string }>;
}

const NAV_TARGETS: NavTarget[] = [
  { id: 'chat', label: 'Chat Workbench', hint: 'Streaming agent chat', icon: MessageSquare },
  { id: 'meetings', label: 'Meetings', hint: 'Multi-agent discussion rooms', icon: Users },
  { id: 'board', label: 'Task Board', hint: 'Kanban & autonomous runs', icon: Kanban },
  { id: 'approvals', label: 'Approvals Inbox', hint: 'Tool & memory approvals', icon: ShieldAlert },
  { id: 'agents', label: 'Agents & Tools', hint: 'Models, skills, grants', icon: Bot },
  { id: 'memory', label: 'Memory & Handoffs', hint: 'Drawers, facts, handoffs', icon: Brain },
  { id: 'projects', label: 'Projects & MCP', hint: 'Sync & capability tokens', icon: FolderGit2 },
  { id: 'audit', label: 'Audit & Ops', hint: 'Audit log, usage, MCP, workflows', icon: ScrollText },
  { id: 'settings', label: 'Settings', hint: 'API keys, Ollama, theme', icon: Settings },
];

export const TARGET_MESSAGE_STORAGE_KEY = 'kestrel_target_message_id';

export const CommandPalette: React.FC = () => {
  const open = useAppStore((s) => s.commandPaletteOpen);
  const setOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const setActiveView = useAppStore((s) => s.setActiveView);
  const setWalkthroughOpen = useAppStore((s) => s.setWalkthroughOpen);
  const setPendingSessionId = useAppStore((s) => s.setPendingSessionId);
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);

  const [query, setQuery] = useState('');
  const [memories, setMemories] = useState<Memory[]>([]);
  const [messageHits, setMessageHits] = useState<MessageSearchHit[]>([]);
  const [searching, setSearching] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);

  const itemRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setOpen(!open);
      } else if (e.key === 'Escape' && open) {
        setOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, setOpen]);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setMemories([]);
      setMessageHits([]);
      setActiveIndex(0);
      return;
    }
  }, [open]);

  useEffect(() => {
    const q = query.trim();
    if (!open || q.length < 2) {
      setMemories([]);
      setMessageHits([]);
      setSearching(false);
      return;
    }

    const timer = setTimeout(async () => {
      setSearching(true);
      try {
        const [memRes, msgRes] = await Promise.all([
          api.searchMemories({ query: q, limit: 6 }).catch(() => []),
          api.searchMessages(q).catch(() => ({ hits: [] })),
        ]);
        setMemories(Array.isArray(memRes) ? memRes : []);
        setMessageHits(Array.isArray(msgRes?.hits) ? msgRes.hits.slice(0, 6) : []);
      } catch {
        setMemories([]);
        setMessageHits([]);
      } finally {
        setSearching(false);
      }
    }, 220);

    return () => clearTimeout(timer);
  }, [query, open]);

  const qLower = query.trim().toLowerCase();

  const filteredNav = useMemo(
    () =>
      NAV_TARGETS.filter(
        (t) =>
          !qLower ||
          t.label.toLowerCase().includes(qLower) ||
          t.hint.toLowerCase().includes(qLower),
      ),
    [qLower],
  );

  const filteredAgents = useMemo(() => {
    if (!qLower) return [];
    return agents
      .filter(
        (a) =>
          a.name.toLowerCase().includes(qLower) ||
          a.role?.toLowerCase().includes(qLower) ||
          a.model?.toLowerCase().includes(qLower) ||
          a.provider?.toLowerCase().includes(qLower),
      )
      .slice(0, 5);
  }, [agents, qLower]);

  const filteredProjects = useMemo(() => {
    if (!qLower) return [];
    return projects
      .filter(
        (p) =>
          p.name.toLowerCase().includes(qLower) ||
          p.slug?.toLowerCase().includes(qLower) ||
          p.description?.toLowerCase().includes(qLower),
      )
      .slice(0, 5);
  }, [projects, qLower]);

  const jumpTo = (view: ViewId) => {
    setActiveView(view);
    setOpen(false);
  };

  const showWalkthroughAction =
    !qLower ||
    'feature walkthrough'.includes(qLower) ||
    'tour'.includes(qLower) ||
    'help'.includes(qLower) ||
    'guide'.includes(qLower);

  const openWalkthrough = () => {
    setOpen(false);
    setWalkthroughOpen(true);
  };

  const flatItems = useMemo(() => {
    const items: Array<{ key: string; onSelect: () => void }> = [];
    for (const nav of filteredNav) {
      items.push({ key: `nav:${nav.id}`, onSelect: () => jumpTo(nav.id) });
    }
    if (showWalkthroughAction) {
      items.push({ key: 'action:walkthrough', onSelect: openWalkthrough });
    }
    for (const ag of filteredAgents) {
      items.push({ key: `agent:${ag.id}`, onSelect: () => jumpTo('agents') });
    }
    for (const pr of filteredProjects) {
      items.push({ key: `project:${pr.id}`, onSelect: () => jumpTo('projects') });
    }
    if (query.trim().length >= 2) {
      for (const hit of messageHits) {
        items.push({
          key: `msg:${hit.message_id}`,
          onSelect: () => {
            try {
              sessionStorage.setItem(TARGET_MESSAGE_STORAGE_KEY, hit.message_id);
            } catch {
              // ignore
            }
            setPendingSessionId(hit.session_id);
            jumpTo('chat');
          },
        });
      }
      for (const m of memories) {
        items.push({ key: `mem:${m.id}`, onSelect: () => jumpTo('memory') });
      }
    }
    return items;
  }, [filteredNav, showWalkthroughAction, filteredAgents, filteredProjects, messageHits, memories, query]);

  const keyToIndex = useMemo(() => {
    const map = new Map<string, number>();
    flatItems.forEach((item, idx) => map.set(item.key, idx));
    return map;
  }, [flatItems]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    if (activeIndex >= flatItems.length && flatItems.length > 0) {
      setActiveIndex(flatItems.length - 1);
    }
  }, [flatItems.length, activeIndex]);

  useEffect(() => {
    const activeItem = flatItems[activeIndex];
    if (activeItem) {
      itemRefs.current[activeItem.key]?.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIndex, flatItems]);

  if (!open) return null;

  const handleInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (flatItems.length > 0) {
        setActiveIndex((prev) => (prev + 1) % flatItems.length);
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (flatItems.length > 0) {
        setActiveIndex((prev) => (prev - 1 + flatItems.length) % flatItems.length);
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      flatItems[activeIndex]?.onSelect();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setOpen(false);
    }
  };

  const rowClass = (isActive: boolean) =>
    `w-full text-left px-3 py-2 rounded-xl transition-colors cursor-pointer ${
      isActive
        ? 'bg-black/[0.08] dark:bg-white/[0.11] text-zinc-950 dark:text-white'
        : 'hover:bg-black/[0.05] dark:hover:bg-white/[0.07]'
    }`;

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center pt-[14vh] px-4 bg-black/45 dark:bg-black/65 backdrop-blur-sm animate-fade-in"
      onClick={() => setOpen(false)}
    >
      <div
        className="w-full max-w-xl rounded-2xl glass-elevated overflow-hidden animate-scale-in"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-3 px-4 py-3.5 border-b border-black/[0.06] dark:border-white/[0.08]">
          <Search className="w-4 h-4 text-zinc-400 shrink-0" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={handleInputKeyDown}
            placeholder="Search views, agents, projects, messages, memory…"
            className="w-full bg-transparent text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 dark:placeholder:text-zinc-500 focus:outline-none"
          />
          <kbd className="text-[11px] font-mono px-1.5 py-0.5 rounded-md bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500 dark:text-zinc-400 border border-black/[0.06] dark:border-white/[0.08]">
            ESC
          </kbd>
        </div>

        <div className="max-h-[60vh] overflow-y-auto scrollbar-stable p-2 space-y-3">
          {filteredNav.length > 0 && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500">
                Views
              </div>
              <div className="space-y-0.5">
                {filteredNav.map((item) => {
                  const Icon = item.icon;
                  const key = `nav:${item.id}`;
                  const idx = keyToIndex.get(key) ?? -1;
                  const isActive = idx === activeIndex;
                  return (
                    <button
                      key={item.id}
                      ref={(el) => {
                        itemRefs.current[key] = el;
                      }}
                      onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                      onClick={() => jumpTo(item.id)}
                      className={`${rowClass(isActive)} flex items-center justify-between group`}
                    >
                      <div className="flex items-center gap-3">
                        <Icon
                          className={`w-4 h-4 transition-colors ${
                            isActive
                              ? 'text-zinc-900 dark:text-white'
                              : 'text-zinc-500 dark:text-zinc-400 group-hover:text-zinc-900 dark:group-hover:text-white'
                          }`}
                        />
                        <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200 group-hover:text-zinc-950 dark:group-hover:text-white">
                          {item.label}
                        </span>
                        <span className="text-xs text-zinc-400 dark:text-zinc-500">
                          {item.hint}
                        </span>
                      </div>
                      <CornerDownLeft
                        className={`w-3.5 h-3.5 text-zinc-400 transition-opacity ${
                          isActive ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                        }`}
                      />
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {showWalkthroughAction && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500">
                Actions
              </div>
              <div className="space-y-0.5">
                {(() => {
                  const key = 'action:walkthrough';
                  const idx = keyToIndex.get(key) ?? -1;
                  const isActive = idx === activeIndex;
                  return (
                    <button
                      ref={(el) => {
                        itemRefs.current[key] = el;
                      }}
                      onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                      onClick={openWalkthrough}
                      className={`${rowClass(isActive)} flex items-center justify-between group`}
                    >
                      <div className="flex items-center gap-3">
                        <HelpCircle
                          className={`w-4 h-4 transition-colors ${
                            isActive
                              ? 'text-zinc-900 dark:text-white'
                              : 'text-zinc-500 dark:text-zinc-400 group-hover:text-zinc-900 dark:group-hover:text-white'
                          }`}
                        />
                        <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200 group-hover:text-zinc-950 dark:group-hover:text-white">
                          Feature Walkthrough
                        </span>
                        <span className="text-xs text-zinc-400 dark:text-zinc-500">
                          Interactive 9-step workspace tour
                        </span>
                      </div>
                      <CornerDownLeft
                        className={`w-3.5 h-3.5 text-zinc-400 transition-opacity ${
                          isActive ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                        }`}
                      />
                    </button>
                  );
                })()}
              </div>
            </div>
          )}

          {filteredAgents.length > 0 && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500 flex items-center gap-1.5">
                <Bot className="w-3 h-3 text-zinc-500 dark:text-zinc-400" />
                Agents
              </div>
              <div className="space-y-0.5">
                {filteredAgents.map((a) => {
                  const key = `agent:${a.id}`;
                  const idx = keyToIndex.get(key) ?? -1;
                  const isActive = idx === activeIndex;
                  return (
                    <button
                      key={a.id}
                      ref={(el) => {
                        itemRefs.current[key] = el;
                      }}
                      onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                      onClick={() => jumpTo('agents')}
                      className={`${rowClass(isActive)} flex items-center justify-between`}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <Bot className="w-3.5 h-3.5 text-zinc-500 dark:text-zinc-400 shrink-0" />
                        <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200 truncate">
                          {a.name}
                        </span>
                        {a.role && (
                          <span className="text-xs text-zinc-400 dark:text-zinc-500 truncate">
                            {a.role}
                          </span>
                        )}
                      </div>
                      <span className="text-[11px] font-mono text-zinc-400 dark:text-zinc-500 shrink-0 ml-2">
                        {a.provider}/{a.model}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {filteredProjects.length > 0 && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500 flex items-center gap-1.5">
                <FolderGit2 className="w-3 h-3 text-zinc-500 dark:text-zinc-400" />
                Projects
              </div>
              <div className="space-y-0.5">
                {filteredProjects.map((p) => {
                  const key = `project:${p.id}`;
                  const idx = keyToIndex.get(key) ?? -1;
                  const isActive = idx === activeIndex;
                  return (
                    <button
                      key={p.id}
                      ref={(el) => {
                        itemRefs.current[key] = el;
                      }}
                      onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                      onClick={() => jumpTo('projects')}
                      className={`${rowClass(isActive)} flex items-center justify-between`}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <FolderGit2 className="w-3.5 h-3.5 text-zinc-500 dark:text-zinc-400 shrink-0" />
                        <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200 truncate">
                          {p.name}
                        </span>
                        {p.description && (
                          <span className="text-xs text-zinc-400 dark:text-zinc-500 truncate">
                            {p.description}
                          </span>
                        )}
                      </div>
                      <span className="text-[11px] font-mono text-zinc-400 dark:text-zinc-500 shrink-0 ml-2">
                        {p.slug}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {query.trim().length >= 2 && (
            <>
              <div>
                <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500 flex items-center gap-1.5">
                  <MessageSquare className="w-3 h-3 text-emerald-500 dark:text-emerald-400" />
                  Chat Messages
                  {searching && (
                    <span className="text-[10px] lowercase font-normal text-zinc-500">
                      searching…
                    </span>
                  )}
                </div>
                {messageHits.length === 0 && !searching ? (
                  <div className="px-3 py-2 text-xs text-zinc-500">
                    No matching chat messages found.
                  </div>
                ) : (
                  <div className="space-y-1">
                    {messageHits.map((hit) => {
                      const key = `msg:${hit.message_id}`;
                      const idx = keyToIndex.get(key) ?? -1;
                      const isActive = idx === activeIndex;
                      return (
                        <button
                          key={hit.message_id}
                          ref={(el) => {
                            itemRefs.current[key] = el;
                          }}
                          onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                          onClick={() => {
                            try {
                              sessionStorage.setItem(
                                TARGET_MESSAGE_STORAGE_KEY,
                                hit.message_id,
                              );
                            } catch {
                              // ignore
                            }
                            setPendingSessionId(hit.session_id);
                            jumpTo('chat');
                          }}
                          className={rowClass(isActive)}
                        >
                          <div className="flex items-center gap-2 mb-0.5">
                            <span className="text-[10px] font-medium uppercase px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
                              {hit.role}
                            </span>
                            <span className="text-[11px] font-medium text-zinc-600 dark:text-zinc-300 truncate">
                              {hit.session_title || 'Chat Session'}
                            </span>
                          </div>
                          <p className="text-xs text-zinc-700 dark:text-zinc-300 line-clamp-2">
                            {hit.snippet || hit.content}
                          </p>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>

              <div>
                <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 dark:text-zinc-500 flex items-center gap-1.5">
                  <Sparkles className="w-3 h-3 text-zinc-600 dark:text-zinc-300" />
                  Semantic Memory Results
                  {searching && (
                    <span className="text-[10px] lowercase font-normal text-zinc-500">
                      searching…
                    </span>
                  )}
                </div>
                {memories.length === 0 && !searching ? (
                  <div className="px-3 py-2 text-xs text-zinc-500">
                    No matching memories found.
                  </div>
                ) : (
                  <div className="space-y-1">
                    {memories.map((m) => {
                      const key = `mem:${m.id}`;
                      const idx = keyToIndex.get(key) ?? -1;
                      const isActive = idx === activeIndex;
                      return (
                        <button
                          key={m.id}
                          ref={(el) => {
                            itemRefs.current[key] = el;
                          }}
                          onMouseEnter={() => idx >= 0 && setActiveIndex(idx)}
                          onClick={() => jumpTo('memory')}
                          className={rowClass(isActive)}
                        >
                          <div className="flex items-center gap-2 mb-0.5">
                            <span className="text-[10px] font-medium uppercase px-1.5 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/10 text-zinc-700 dark:text-zinc-200">
                              {m.drawer_kind}
                            </span>
                            {m.topic_key && (
                              <span className="text-[11px] font-mono text-zinc-400 dark:text-zinc-500">
                                {m.topic_key}
                              </span>
                            )}
                          </div>
                          <p className="text-xs text-zinc-700 dark:text-zinc-300 line-clamp-2">
                            {m.content}
                          </p>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
};
