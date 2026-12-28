import React from 'react';
import {
  Feather,
  MessageSquare,
  Users,
  Kanban,
  ShieldAlert,
  Bot,
  Brain,
  FolderGit2,
  ScrollText,
  Settings,
  Search,
  Sun,
  Moon,
  LogOut,
  HelpCircle,
} from 'lucide-react';
import { useAppStore, type ViewId } from '../stores/appStore';

interface NavItem {
  id: ViewId;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
}

const NAV_ITEMS: NavItem[] = [
  { id: 'chat', label: 'Chat', icon: MessageSquare },
  { id: 'meetings', label: 'Meetings', icon: Users },
  { id: 'board', label: 'Board', icon: Kanban },
  { id: 'approvals', label: 'Approvals', icon: ShieldAlert },
  { id: 'agents', label: 'Agents', icon: Bot },
  { id: 'memory', label: 'Memory', icon: Brain },
  { id: 'projects', label: 'Projects', icon: FolderGit2 },
  { id: 'audit', label: 'Audit & Ops', icon: ScrollText },
  { id: 'settings', label: 'Settings', icon: Settings },
];

export const Layout: React.FC<{ children: React.ReactNode }> = ({
  children,
}) => {
  const activeView = useAppStore((s) => s.activeView);
  const setActiveView = useAppStore((s) => s.setActiveView);
  const theme = useAppStore((s) => s.theme);
  const toggleTheme = useAppStore((s) => s.toggleTheme);
  const noAuth = useAppStore((s) => s.noAuth);
  const logout = useAppStore((s) => s.logout);
  const setCommandPaletteOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const walkthroughOpen = useAppStore((s) => s.walkthroughOpen);
  const setWalkthroughOpen = useAppStore((s) => s.setWalkthroughOpen);
  const pendingApprovalsCount = useAppStore((s) => s.pendingApprovalsCount);
  const pendingProposalsCount = useAppStore((s) => s.pendingProposalsCount);

  const totalPending = pendingApprovalsCount + pendingProposalsCount;

  return (
    <div className="h-screen w-screen flex overflow-hidden bg-canvas text-zinc-900 dark:text-zinc-100">
      {/* Left Navigation Rail */}
      <aside className="w-56 shrink-0 glass-subtle border-r border-black/[0.06] dark:border-white/[0.06] flex flex-col justify-between">
        <div className="min-h-0 flex flex-col">
          {/* Brand */}
          <div className="h-14 px-4 flex items-center gap-2.5">
            <div className="w-7 h-7 rounded-lg bg-zinc-900 text-white dark:bg-white/10 dark:text-white border border-black/10 dark:border-white/15 shadow-[inset_0_1px_0_rgba(255,255,255,0.2)] flex items-center justify-center">
              <Feather className="w-3.5 h-3.5" />
            </div>
            <span className="font-semibold text-sm tracking-tight text-zinc-950 dark:text-white">
              Kestrel
            </span>
            <span className="ml-auto text-[10px] font-mono px-1.5 py-0.5 rounded-md bg-black/[0.05] dark:bg-white/[0.07] text-zinc-500 dark:text-zinc-400">
              OS
            </span>
          </div>

          {/* Command Palette Trigger */}
          <div className="px-3 pb-2">
            <button
              onClick={() => setCommandPaletteOpen(true)}
              className="w-full flex items-center justify-between px-2.5 py-1.5 rounded-xl bg-white/60 dark:bg-white/[0.04] border border-black/[0.07] dark:border-white/[0.08] text-xs text-zinc-500 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-white/80 dark:hover:bg-white/[0.07] transition-all cursor-pointer shadow-[inset_0_1px_0_rgba(255,255,255,0.5)] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]"
            >
              <span className="flex items-center gap-2">
                <Search className="w-3.5 h-3.5" />
                Search…
              </span>
              <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded-md bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500 dark:text-zinc-400">
                ⌘K
              </kbd>
            </button>
          </div>

          {/* Nav Links */}
          <nav className="px-2.5 py-1 space-y-0.5 overflow-y-auto scrollbar-stable">
            {NAV_ITEMS.map((item) => {
              const Icon = item.icon;
              const isActive = activeView === item.id;
              const badge =
                item.id === 'approvals' && totalPending > 0 ? totalPending : 0;

              return (
                <button
                  key={item.id}
                  onClick={() => setActiveView(item.id)}
                  className={`w-full flex items-center justify-between px-3 py-2 rounded-xl text-[13px] font-medium transition-all cursor-pointer ${
                    isActive
                      ? 'bg-black/[0.06] text-zinc-950 dark:bg-white/10 dark:text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.65)] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.12)]'
                      : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05] hover:text-zinc-900 dark:hover:text-zinc-100'
                  }`}
                >
                  <span className="flex items-center gap-2.5">
                    <Icon className="w-4 h-4 shrink-0" />
                    {item.label}
                  </span>
                  {badge > 0 && (
                    <span className="min-w-5 h-5 px-1.5 rounded-full bg-amber-500/90 text-zinc-950 text-[11px] font-semibold flex items-center justify-center">
                      {badge}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </div>

        {/* Bottom Actions */}
        <div className="p-2.5 border-t border-black/[0.05] dark:border-white/[0.06] space-y-0.5">
          <div className="flex items-center gap-1">
            <button
              onClick={toggleTheme}
              className="flex-1 flex items-center gap-2.5 px-3 py-2 rounded-xl text-xs font-medium text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05] hover:text-zinc-900 dark:hover:text-zinc-100 transition-colors cursor-pointer"
            >
              {theme === 'dark' ? (
                <>
                  <Sun className="w-4 h-4" />
                  Light Mode
                </>
              ) : (
                <>
                  <Moon className="w-4 h-4" />
                  Dark Mode
                </>
              )}
            </button>

            <button
              onClick={() => setWalkthroughOpen(!walkthroughOpen)}
              title="Feature Walkthrough"
              aria-label="Feature Walkthrough"
              className={`shrink-0 p-2 rounded-xl text-xs font-medium transition-colors cursor-pointer ${
                walkthroughOpen
                  ? 'bg-black/[0.06] text-zinc-950 dark:bg-white/10 dark:text-white'
                  : 'text-zinc-600 dark:text-zinc-400 hover:bg-black/[0.04] dark:hover:bg-white/[0.05] hover:text-zinc-900 dark:hover:text-zinc-100'
              }`}
            >
              <HelpCircle className="w-4 h-4" />
            </button>
          </div>

          {!noAuth && (
            <button
              onClick={logout}
              className="w-full flex items-center gap-2.5 px-3 py-2 rounded-xl text-xs font-medium text-zinc-600 dark:text-zinc-400 hover:bg-red-500/10 hover:text-red-500 dark:hover:text-red-400 transition-colors cursor-pointer"
            >
              <LogOut className="w-4 h-4" />
              Lock Workbench
            </button>
          )}
        </div>
      </aside>

      {/* Main Content Area */}
      <main className="flex-1 min-w-0 min-h-0 h-full overflow-hidden flex flex-col">
        {children}
      </main>
    </div>
  );
};
