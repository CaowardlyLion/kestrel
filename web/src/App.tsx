import React, { useEffect } from 'react';
import { useAppStore } from './stores/appStore';
import { AuthGate } from './components/AuthGate';
import { Layout } from './components/Layout';
import { CommandPalette } from './components/CommandPalette';
import { WalkthroughModal } from './components/WalkthroughModal';
import { ChatPage } from './pages/ChatPage';
import { MeetingsPage } from './pages/MeetingsPage';
import { BoardPage } from './pages/BoardPage';
import { ApprovalsPage } from './pages/ApprovalsPage';
import { AgentsPage } from './pages/AgentsPage';
import { MemoryPage } from './pages/MemoryPage';
import { ProjectsPage } from './pages/ProjectsPage';
import { AuditPage } from './pages/AuditPage';
import { SettingsPage } from './pages/SettingsPage';

export const App: React.FC = () => {
  const initAuth = useAppStore((s) => s.initAuth);
  const activeView = useAppStore((s) => s.activeView);

  useEffect(() => {
    initAuth();
  }, [initAuth]);

  const renderView = () => {
    switch (activeView) {
      case 'chat':
        return <ChatPage />;
      case 'meetings':
        return <MeetingsPage />;
      case 'board':
        return <BoardPage />;
      case 'approvals':
        return <ApprovalsPage />;
      case 'agents':
        return <AgentsPage />;
      case 'memory':
        return <MemoryPage />;
      case 'projects':
        return <ProjectsPage />;
      case 'audit':
        return <AuditPage />;
      case 'settings':
        return <SettingsPage />;
    }
  };

  return (
    <AuthGate>
      <Layout>{renderView()}</Layout>
      <CommandPalette />
      <WalkthroughModal />
    </AuthGate>
  );
};

export default App;
