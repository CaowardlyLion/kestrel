import React, { useEffect, useState } from 'react';
import {
  Search,
  MessageSquare,
  Users,
  Kanban,
  ShieldAlert,
  Bot,
  Brain,
  FolderGit2,
  Settings,
  CornerDownLeft,
  Sparkles,
} from 'lucide-react';
import { useAppStore, type ViewId } from '../stores/appStore';
import { api } from '../api/client';
import type { Memory } from '../api/types';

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
  { id: 'settings', label: 'Settings', hint: 'API keys, Ollama, theme', icon: Settings },
];

export const CommandPalette: React.FC = () => {
  const open = useAppStore((s) => s.commandPaletteOpen);
  const setOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const setActiveView = useAppStore((s) => s.setActiveView);

  const [query, setQuery] = useState('');
  const [memories, setMemories] = useState<Memory[]>([]);
  const [searching, setSearching] = useState(false);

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
      return;
    }
  }, [open]);

  useEffect(() => {
    const q = query.trim();
    if (!open || q.length < 2) {
      setMemories([]);
      setSearching(false);
      return;
    }

    const timer = setTimeout(async () => {
      setSearching(true);
      try {
        const res = await api.searchMemories({ query: q, limit: 6 });
        setMemories(Array.isArray(res) ? res : []);
      } catch {
        setMemories([]);
      } finally {
        setSearching(false);
      }
    }, 220);

    return () => clearTimeout(timer);
  }, [query, open]);

  if (!open) return null;

  const qLower = query.trim().toLowerCase();
  const filteredNav = NAV_TARGETS.filter(
    (t) =>
      !qLower ||
      t.label.toLowerCase().includes(qLower) ||
      t.hint.toLowerCase().includes(qLower),
  );

  const jumpTo = (view: ViewId) => {
    setActiveView(view);
    setOpen(false);
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center pt-[14vh] px-4 bg-black/60 backdrop-blur-xs"
      onClick={() => setOpen(false)}
    >
      <div
        className="w-full max-w-xl rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-2xl overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-3 px-4 py-3 border-b border-zinc-200 dark:border-zinc-800">
          <Search className="w-4 h-4 text-zinc-400 shrink-0" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Jump to view or search semantic memory…"
            className="w-full bg-transparent text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 focus:outline-none"
          />
          <kbd className="text-[11px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 border border-zinc-200 dark:border-zinc-700">
            ESC
          </kbd>
        </div>

        <div className="max-h-[60vh] overflow-y-auto p-2 space-y-3">
          {filteredNav.length > 0 && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400">
                Views
              </div>
              <div className="space-y-0.5">
                {filteredNav.map((item) => {
                  const Icon = item.icon;
                  return (
                    <button
                      key={item.id}
                      onClick={() => jumpTo(item.id)}
                      className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-left hover:bg-zinc-100 dark:hover:bg-zinc-800/80 transition-colors cursor-pointer group"
                    >
                      <div className="flex items-center gap-3">
                        <Icon className="w-4 h-4 text-zinc-500 group-hover:text-indigo-500" />
                        <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200">
                          {item.label}
                        </span>
                        <span className="text-xs text-zinc-400">
                          {item.hint}
                        </span>
                      </div>
                      <CornerDownLeft className="w-3.5 h-3.5 text-zinc-400 opacity-0 group-hover:opacity-100" />
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {query.trim().length >= 2 && (
            <div>
              <div className="px-2.5 py-1 text-[11px] font-medium uppercase tracking-wider text-zinc-400 flex items-center gap-1.5">
                <Sparkles className="w-3 h-3 text-indigo-400" />
                Semantic Memory Results
                {searching && (
                  <span className="text-[10px] lowercase font-normal text-zinc-500">
                    searching…
                  </span>
                )}
              </div>
              {memories.length === 0 && !searching ? (
                <div className="px-3 py-3 text-xs text-zinc-500">
                  No matching memories found.
                </div>
              ) : (
                <div className="space-y-1">
                  {memories.map((m) => (
                    <button
                      key={m.id}
                      onClick={() => jumpTo('memory')}
                      className="w-full text-left px-3 py-2 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-800/80 transition-colors cursor-pointer"
                    >
                      <div className="flex items-center gap-2 mb-0.5">
                        <span className="text-[10px] font-medium uppercase px-1.5 py-0.5 rounded bg-indigo-500/15 text-indigo-500">
                          {m.drawer_kind}
                        </span>
                        {m.topic_key && (
                          <span className="text-[11px] font-mono text-zinc-400">
                            {m.topic_key}
                          </span>
                        )}
                      </div>
                      <p className="text-xs text-zinc-700 dark:text-zinc-300 line-clamp-2">
                        {m.content}
                      </p>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
