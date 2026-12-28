import { create } from 'zustand';
import { api, setStoredToken, setUnauthorizedHandler } from '../api/client';
import type { Agent, Project } from '../api/types';

export type ViewId =
  | 'chat'
  | 'meetings'
  | 'board'
  | 'approvals'
  | 'agents'
  | 'memory'
  | 'projects'
  | 'audit'
  | 'settings';

export type AuthState = 'checking' | 'setup' | 'login' | 'authenticated';
export type ThemeMode = 'dark' | 'light';

function getInitialTheme(): ThemeMode {
  try {
    const saved = localStorage.getItem('kestrel_theme');
    if (saved === 'light' || saved === 'dark') {
      applyThemeClass(saved);
      return saved;
    }
  } catch {
    // ignore
  }
  applyThemeClass('dark');
  return 'dark';
}

function applyThemeClass(theme: ThemeMode) {
  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    if (theme === 'dark') {
      root.classList.add('dark');
    } else {
      root.classList.remove('dark');
    }
  }
}

interface AppState {
  authState: AuthState;
  noAuth: boolean;
  authError: string | null;
  activeView: ViewId;
  theme: ThemeMode;
  agents: Agent[];
  projects: Project[];
  pendingApprovalsCount: number;
  pendingProposalsCount: number;
  commandPaletteOpen: boolean;
  walkthroughOpen: boolean;
  pendingSessionId: string | null;

  setActiveView: (view: ViewId) => void;
  setTheme: (theme: ThemeMode) => void;
  toggleTheme: () => void;
  setCommandPaletteOpen: (open: boolean) => void;
  setWalkthroughOpen: (open: boolean) => void;
  setPendingSessionId: (id: string | null) => void;

  initAuth: () => Promise<void>;
  setupInit: (password: string) => Promise<void>;
  login: (password: string) => Promise<void>;
  logout: () => Promise<void>;
  refreshGlobalData: () => Promise<void>;
  refreshCounts: () => Promise<void>;
}

export const useAppStore = create<AppState>((set, get) => {
  setUnauthorizedHandler(() => {
    const { noAuth } = get();
    if (!noAuth) {
      set({ authState: 'login' });
    }
  });

  return {
    authState: 'checking',
    noAuth: false,
    authError: null,
    activeView: 'chat',
    theme: getInitialTheme(),
    agents: [],
    projects: [],
    pendingApprovalsCount: 0,
    pendingProposalsCount: 0,
    commandPaletteOpen: false,
    walkthroughOpen: false,
    pendingSessionId: null,

    setActiveView: (view) => set({ activeView: view }),

    setTheme: (theme) => {
      applyThemeClass(theme);
      try {
        localStorage.setItem('kestrel_theme', theme);
      } catch {
        // ignore
      }
      set({ theme });
    },

    toggleTheme: () => {
      const next: ThemeMode = get().theme === 'dark' ? 'light' : 'dark';
      get().setTheme(next);
    },

    setCommandPaletteOpen: (open) => set({ commandPaletteOpen: open }),
    setWalkthroughOpen: (open) => set({ walkthroughOpen: open }),
    setPendingSessionId: (id) => set({ pendingSessionId: id }),

    initAuth: async () => {
      set({ authState: 'checking', authError: null });
      try {
        const status = await api.setupStatus();
        const isNoAuth = Boolean(status.noAuth ?? status.no_auth);
        const needsSetup = Boolean(
          status.needsSetup ??
            status.needs_setup ??
            status.initialized === false,
        );

        if (isNoAuth) {
          set({ noAuth: true, authState: 'authenticated' });
          await get().refreshGlobalData();
          return;
        }

        if (needsSetup) {
          set({ noAuth: false, authState: 'setup' });
          return;
        }

        if (status.authenticated) {
          set({ noAuth: false, authState: 'authenticated' });
          await get().refreshGlobalData();
          return;
        }

        // Probe an authenticated endpoint in case session cookie is valid
        try {
          const agents = await api.listAgents();
          set({
            noAuth: false,
            authState: 'authenticated',
            agents: Array.isArray(agents) ? agents : [],
          });
          await get().refreshGlobalData();
        } catch {
          set({ noAuth: false, authState: 'login' });
        }
      } catch (err) {
        set({
          authState: 'login',
          authError:
            err instanceof Error ? err.message : 'Unable to reach Kestrel API',
        });
      }
    },

    setupInit: async (password: string) => {
      set({ authError: null });
      const res = await api.setupInit(password);
      if (res?.token) {
        setStoredToken(res.token);
      }
      set({ authState: 'authenticated' });
      await get().refreshGlobalData();
    },

    login: async (password: string) => {
      set({ authError: null });
      const res = await api.login(password);
      if (res?.token) {
        setStoredToken(res.token);
      }
      set({ authState: 'authenticated' });
      await get().refreshGlobalData();
    },

    logout: async () => {
      try {
        await api.logout();
      } catch {
        // ignore
      }
      setStoredToken(null);
      if (!get().noAuth) {
        set({ authState: 'login' });
      }
    },

    refreshGlobalData: async () => {
      try {
        const [agents, projects] = await Promise.all([
          api.listAgents().catch(() => [] as Agent[]),
          api.listProjects().catch(() => [] as Project[]),
        ]);
        set({
          agents: Array.isArray(agents) ? agents : [],
          projects: Array.isArray(projects) ? projects : [],
        });
        await get().refreshCounts();
      } catch {
        // handled by individual calls
      }
    },

    refreshCounts: async () => {
      try {
        const [approvals, proposals] = await Promise.all([
          api.listApprovals('pending').catch(() => []),
          api.listProposals('pending').catch(() => []),
        ]);
        set({
          pendingApprovalsCount: Array.isArray(approvals)
            ? approvals.length
            : 0,
          pendingProposalsCount: Array.isArray(proposals)
            ? proposals.length
            : 0,
        });
      } catch {
        // ignore
      }
    },
  };
});
