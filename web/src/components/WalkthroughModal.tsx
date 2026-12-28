import React, { useEffect, useState } from 'react';
import {
  X,
  ChevronLeft,
  ChevronRight,
  MessageSquare,
  Kanban,
  Users,
  Brain,
  FolderGit2,
  Bot,
  ShieldAlert,
  ScrollText,
  Settings,
} from 'lucide-react';
import { useAppStore, type ViewId } from '../stores/appStore';

interface TourStep {
  view: ViewId;
  title: string;
  subtitle: string;
  icon: React.ComponentType<{ className?: string }>;
  bullets: string[];
}

const TOUR_STEPS: TourStep[] = [
  {
    view: 'chat',
    title: 'Chat Workbench',
    subtitle: 'Streaming multi-agent conversations',
    icon: MessageSquare,
    bullets: [
      'Slash commands (/btw, /memory, /export, /fork, /new) & @Agent routing',
      'Inline model override, image/file drop, and collapsible <think> blocks',
      'Hover any message to edit, fork, or regenerate replies',
    ],
  },
  {
    view: 'board',
    title: 'Task Board',
    subtitle: 'Durable background Kanban workers',
    icon: Kanban,
    bullets: [
      'Autonomous workers with cron schedules & live streaming steps',
      'Delegated child tasks (↳ T-n) tracked in one hierarchy',
      'Crash-safe SQLite replay preserves progress across restarts',
    ],
  },
  {
    view: 'meetings',
    title: 'Meetings',
    subtitle: 'Multi-agent discussion rooms',
    icon: Users,
    bullets: [
      'Live streaming turns across multiple agents in shared rooms',
      'Autonomous discussion rounds with configurable turn limits',
      'One-click Promote Decision → Board task',
    ],
  },
  {
    view: 'memory',
    title: 'Shared Memory',
    subtitle: 'Drawer-isolated hybrid recall',
    icon: Brain,
    bullets: [
      'Hybrid BM25 + local embeddings search with temporal history',
      'Entity Graph, Open Questions, and safe Trash / Restore',
      'Night Summaries plus Note & Chat History import',
    ],
  },
  {
    view: 'projects',
    title: 'Projects & MCP',
    subtitle: 'Repos, docs & IDE integrations',
    icon: FolderGit2,
    bullets: [
      'Link local repos, index .md/.pdf/Office docs, browse Files & Git Diff',
      'Sync AGENTS.md and .kestrel/tasks.md with your workspace',
      'One-click MCP auto-install for Claude Code, Cursor, Codex, Antigravity, Copilot & Gemini',
    ],
  },
  {
    view: 'agents',
    title: 'Agents',
    subtitle: 'Roles, skills & tool permissions',
    icon: Bot,
    bullets: [
      'Custom roles, personalities, and local skill scanner (~/.claude/skills, ~/.codex/skills)',
      'Per-tool allow / ask / deny matrix (files, patch, git, web, Docker shell, memory)',
      'Portable agent JSON export and import',
    ],
  },
  {
    view: 'approvals',
    title: 'Approvals Inbox',
    subtitle: 'Human-in-the-loop safety gate',
    icon: ShieldAlert,
    bullets: [
      'Review high-risk tool executions (shell, file writes/patches) before they run',
      'Inspect and approve or reject untrusted memory proposals',
      'Live badge counter in the sidebar tracks pending reviews',
    ],
  },
  {
    view: 'audit',
    title: 'Activity & Workflows',
    subtitle: 'Observability, MCP & DAGs',
    icon: ScrollText,
    bullets: [
      'Filterable SQLite audit log and per-model token usage breakdown',
      'Manage external stdio MCP servers connected to Kestrel',
      'Build and run multi-step DAG workflows',
    ],
  },
  {
    view: 'settings',
    title: 'Settings & Shortcuts',
    subtitle: 'Providers, local models & search',
    icon: Settings,
    bullets: [
      'Encrypted provider keys, oMLX & custom OpenAI-compatible servers',
      'One-click Ollama model pull directly from the UI',
      'Press ⌘K anywhere for global search across views, memories & chat',
    ],
  },
];

export const WalkthroughModal: React.FC = () => {
  const open = useAppStore((s) => s.walkthroughOpen);
  const setOpen = useAppStore((s) => s.setWalkthroughOpen);
  const setActiveView = useAppStore((s) => s.setActiveView);
  const commandPaletteOpen = useAppStore((s) => s.commandPaletteOpen);

  const [stepIndex, setStepIndex] = useState(0);

  useEffect(() => {
    if (open) {
      setStepIndex(0);
      setActiveView(TOUR_STEPS[0].view);
    }
  }, [open, setActiveView]);

  const goToStep = (nextIndex: number) => {
    const clamped = Math.max(0, Math.min(TOUR_STEPS.length - 1, nextIndex));
    setStepIndex(clamped);
    setActiveView(TOUR_STEPS[clamped].view);
  };

  useEffect(() => {
    if (!open || commandPaletteOpen) return;

    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const isEditable =
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable);

      if (e.key === 'Escape') {
        e.preventDefault();
        setOpen(false);
        return;
      }

      if (isEditable) return;

      if (e.key === 'ArrowRight') {
        e.preventDefault();
        if (stepIndex < TOUR_STEPS.length - 1) {
          goToStep(stepIndex + 1);
        }
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        if (stepIndex > 0) {
          goToStep(stepIndex - 1);
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, commandPaletteOpen, stepIndex, setOpen]);

  if (!open) return null;

  const step = TOUR_STEPS[stepIndex];
  const Icon = step.icon;
  const isFirst = stepIndex === 0;
  const isLast = stepIndex === TOUR_STEPS.length - 1;

  return (
    <div
      role="dialog"
      aria-label="Feature Walkthrough"
      className="fixed bottom-5 right-5 z-50 w-[380px] max-w-[calc(100vw-2.5rem)] glass-elevated rounded-2xl p-5 shadow-2xl animate-slide-up"
    >
      {/* Header */}
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2.5 min-w-0">
          <div className="w-8 h-8 rounded-xl bg-black/[0.06] dark:bg-white/[0.08] border border-black/[0.06] dark:border-white/[0.1] flex items-center justify-center shrink-0">
            <Icon className="w-4 h-4 text-zinc-800 dark:text-zinc-100" />
          </div>
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <h3 className="text-sm font-semibold text-zinc-950 dark:text-white truncate">
                {step.title}
              </h3>
              <span className="text-[11px] font-mono px-1.5 py-0.5 rounded-md bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500 dark:text-zinc-400 shrink-0">
                {stepIndex + 1} / {TOUR_STEPS.length}
              </span>
            </div>
            <p className="text-xs text-zinc-500 dark:text-zinc-400 truncate">
              {step.subtitle}
            </p>
          </div>
        </div>

        <button
          onClick={() => setOpen(false)}
          title="Close walkthrough (Esc)"
          aria-label="Close walkthrough"
          className="p-1.5 rounded-lg text-zinc-400 hover:text-zinc-800 dark:hover:text-zinc-100 hover:bg-black/[0.05] dark:hover:bg-white/[0.08] transition-colors cursor-pointer shrink-0"
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      {/* Clickable Progress Bar */}
      <div className="flex items-center gap-1.5 mt-4 mb-3.5">
        {TOUR_STEPS.map((s, idx) => {
          const active = idx === stepIndex;
          const passed = idx < stepIndex;
          return (
            <button
              key={s.view}
              onClick={() => goToStep(idx)}
              title={`${idx + 1}. ${s.title}`}
              aria-label={`Go to step ${idx + 1}: ${s.title}`}
              className={`h-1.5 rounded-full transition-all cursor-pointer ${
                active
                  ? 'flex-[2] bg-zinc-900 dark:bg-white'
                  : passed
                    ? 'flex-1 bg-zinc-400 dark:bg-zinc-500 hover:bg-zinc-600 dark:hover:bg-zinc-300'
                    : 'flex-1 bg-black/[0.1] dark:bg-white/[0.12] hover:bg-black/[0.2] dark:hover:bg-white/[0.25]'
              }`}
            />
          );
        })}
      </div>

      {/* Bullets */}
      <ul className="space-y-2 text-xs text-zinc-700 dark:text-zinc-300 leading-relaxed">
        {step.bullets.map((bullet, idx) => (
          <li key={idx} className="flex items-start gap-2">
            <span className="mt-1.5 w-1 h-1 rounded-full bg-zinc-400 dark:bg-zinc-500 shrink-0" />
            <span>{bullet}</span>
          </li>
        ))}
      </ul>

      {/* Footer Controls */}
      <div className="flex items-center justify-between mt-5 pt-3.5 border-t border-black/[0.06] dark:border-white/[0.08]">
        <span className="text-[11px] font-mono text-zinc-400 dark:text-zinc-500">
          ← → navigate · Esc close
        </span>

        <div className="flex items-center gap-1.5">
          <button
            onClick={() => goToStep(stepIndex - 1)}
            disabled={isFirst}
            className="flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs font-medium text-zinc-600 dark:text-zinc-300 hover:bg-black/[0.05] dark:hover:bg-white/[0.08] disabled:opacity-35 disabled:pointer-events-none transition-colors cursor-pointer"
          >
            <ChevronLeft className="w-3.5 h-3.5" />
            Back
          </button>

          {isLast ? (
            <button
              onClick={() => setOpen(false)}
              className="px-3 py-1.5 rounded-xl text-xs font-medium bg-zinc-900 text-white dark:bg-white dark:text-zinc-950 hover:opacity-90 transition-opacity cursor-pointer"
            >
              Finish
            </button>
          ) : (
            <button
              onClick={() => goToStep(stepIndex + 1)}
              className="flex items-center gap-1 px-3 py-1.5 rounded-xl text-xs font-medium bg-zinc-900 text-white dark:bg-white dark:text-zinc-950 hover:opacity-90 transition-opacity cursor-pointer"
            >
              Next
              <ChevronRight className="w-3.5 h-3.5" />
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
