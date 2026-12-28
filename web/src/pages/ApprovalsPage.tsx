import React, { useEffect, useState } from 'react';
import {
  ShieldAlert,
  Brain,
  Check,
  X,
  Loader2,
  RefreshCw,
} from 'lucide-react';
import { api } from '../api/client';
import type { MemoryProposal, ToolApproval } from '../api/types';
import { useAppStore } from '../stores/appStore';

export const ApprovalsPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const refreshCounts = useAppStore((s) => s.refreshCounts);

  const [tab, setTab] = useState<'tools' | 'proposals'>('tools');
  const [approvals, setApprovals] = useState<ToolApproval[]>([]);
  const [proposals, setProposals] = useState<MemoryProposal[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    loadAll();
  }, []);

  const loadAll = async () => {
    setLoading(true);
    try {
      const [a, p] = await Promise.all([
        api.listApprovals('pending').catch(() => []),
        api.listProposals('pending').catch(() => []),
      ]);
      setApprovals(Array.isArray(a) ? a : []);
      setProposals(Array.isArray(p) ? p : []);
      refreshCounts();
    } finally {
      setLoading(false);
    }
  };

  const handleToolDecision = async (id: string, approve: boolean) => {
    try {
      if (approve) {
        await api.approveTool(id);
      } else {
        await api.denyTool(id);
      }
      setApprovals((prev) => prev.filter((item) => item.id !== id));
      refreshCounts();
    } catch {
      // ignore
    }
  };

  const handleProposalDecision = async (id: string, approve: boolean) => {
    try {
      if (approve) {
        await api.approveProposal(id);
      } else {
        await api.rejectProposal(id);
      }
      setProposals((prev) => prev.filter((item) => item.id !== id));
      refreshCounts();
    } catch {
      // ignore
    }
  };

  return (
    <div className="h-full flex flex-col overflow-hidden">
      <header className="h-14 shrink-0 px-6 border-b border-zinc-200 dark:border-zinc-800/80 flex items-center justify-between bg-white/70 dark:bg-zinc-950/70">
        <div className="flex items-center gap-4">
          <h1 className="text-sm font-semibold">Approvals Inbox</h1>
          <div className="flex items-center gap-1 rounded-lg bg-zinc-100 dark:bg-zinc-900 p-1">
            <button
              onClick={() => setTab('tools')}
              className={`flex items-center gap-1.5 px-3 py-1 rounded-md text-xs font-medium cursor-pointer transition-colors ${
                tab === 'tools'
                  ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 shadow-xs'
                  : 'text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
              }`}
            >
              <ShieldAlert className="w-3.5 h-3.5 text-amber-500" />
              Tool Approvals ({approvals.length})
            </button>
            <button
              onClick={() => setTab('proposals')}
              className={`flex items-center gap-1.5 px-3 py-1 rounded-md text-xs font-medium cursor-pointer transition-colors ${
                tab === 'proposals'
                  ? 'bg-white dark:bg-zinc-800 text-zinc-900 dark:text-zinc-100 shadow-xs'
                  : 'text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200'
              }`}
            >
              <Brain className="w-3.5 h-3.5 text-indigo-500" />
              Memory Proposals ({proposals.length})
            </button>
          </div>
        </div>

        <button
          onClick={loadAll}
          className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs text-zinc-500 hover:text-zinc-200 cursor-pointer"
        >
          <RefreshCw className="w-3.5 h-3.5" />
          Refresh
        </button>
      </header>

      <div className="flex-1 overflow-y-auto p-6">
        <div className="max-w-4xl mx-auto space-y-3">
          {loading ? (
            <div className="flex items-center justify-center py-12 text-xs text-zinc-500 gap-2">
              <Loader2 className="w-4 h-4 animate-spin" />
              Loading pending approvals…
            </div>
          ) : tab === 'tools' ? (
            approvals.length === 0 ? (
              <div className="text-center py-16 text-xs text-zinc-500">
                No pending tool approvals.
              </div>
            ) : (
              approvals.map((a) => {
                const agent = agents.find((ag) => ag.id === a.agent_id);
                let formattedParams = a.params_json;
                try {
                  formattedParams = JSON.stringify(
                    JSON.parse(a.params_json || '{}'),
                    null,
                    2,
                  );
                } catch {
                  // keep raw
                }
                return (
                  <div
                    key={a.id}
                    className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-4 space-y-3"
                  >
                    <div className="flex items-start justify-between gap-4">
                      <div>
                        <div className="flex items-center gap-2">
                          <span className="font-mono text-sm font-semibold text-amber-500">
                            {a.tool_name}
                          </span>
                          {agent && (
                            <span className="text-xs px-2 py-0.5 rounded-full bg-zinc-100 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-300">
                              {agent.name}
                            </span>
                          )}
                        </div>
                        {a.reason && (
                          <p className="text-xs text-zinc-500 mt-1">
                            {a.reason}
                          </p>
                        )}
                      </div>
                      <div className="flex items-center gap-2 shrink-0">
                        <button
                          onClick={() => handleToolDecision(a.id, true)}
                          className="flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                        >
                          <Check className="w-3.5 h-3.5" />
                          Approve
                        </button>
                        <button
                          onClick={() => handleToolDecision(a.id, false)}
                          className="flex items-center gap-1 px-3 py-1.5 rounded-lg bg-red-600/85 hover:bg-red-600 text-white text-xs font-medium cursor-pointer"
                        >
                          <X className="w-3.5 h-3.5" />
                          Deny
                        </button>
                      </div>
                    </div>

                    <pre className="font-mono text-xs bg-zinc-950 text-zinc-200 p-3 rounded-lg overflow-x-auto">
                      {formattedParams}
                    </pre>
                  </div>
                );
              })
            )
          ) : proposals.length === 0 ? (
            <div className="text-center py-16 text-xs text-zinc-500">
              No pending memory proposals.
            </div>
          ) : (
            proposals.map((p) => (
              <div
                key={p.id}
                className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-4 space-y-2.5"
              >
                <div className="flex items-start justify-between gap-4">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="text-[11px] uppercase font-semibold px-2 py-0.5 rounded bg-indigo-500/15 text-indigo-500">
                      {p.drawer_kind}
                    </span>
                    {p.drawer_key && (
                      <span className="text-xs font-mono text-zinc-500">
                        {p.drawer_key}
                      </span>
                    )}
                    {p.topic_key && (
                      <span className="text-xs font-mono text-zinc-400">
                        #{p.topic_key}
                      </span>
                    )}
                    <span className="text-[11px] text-zinc-400">
                      via {p.source}
                    </span>
                  </div>
                  <div className="flex items-center gap-2 shrink-0">
                    <button
                      onClick={() => handleProposalDecision(p.id, true)}
                      className="flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                    >
                      <Check className="w-3.5 h-3.5" />
                      Approve
                    </button>
                    <button
                      onClick={() => handleProposalDecision(p.id, false)}
                      className="flex items-center gap-1 px-3 py-1.5 rounded-lg bg-red-600/85 hover:bg-red-600 text-white text-xs font-medium cursor-pointer"
                    >
                      <X className="w-3.5 h-3.5" />
                      Reject
                    </button>
                  </div>
                </div>

                <p className="text-sm text-zinc-800 dark:text-zinc-200">
                  {p.content}
                </p>

                {p.reason && (
                  <p className="text-xs text-zinc-500">Reason: {p.reason}</p>
                )}
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
};
