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
    <div className="h-full min-h-0 flex flex-col overflow-hidden">
      <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center justify-between backdrop-blur-xl bg-white/55 dark:bg-white/[0.02]">
        <div className="flex items-center gap-4">
          <h1 className="text-sm font-semibold tracking-tight">Approvals Inbox</h1>
          <div className="flex items-center gap-1 rounded-xl bg-black/[0.04] dark:bg-white/[0.04] border border-black/[0.05] dark:border-white/[0.06] p-1">
            <button
              onClick={() => setTab('tools')}
              className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                tab === 'tools'
                  ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
              }`}
            >
              <ShieldAlert className="w-3.5 h-3.5 text-amber-500" />
              Tool Approvals ({approvals.length})
            </button>
            <button
              onClick={() => setTab('proposals')}
              className={`h-7 flex items-center gap-1.5 px-3 rounded-lg text-xs font-medium cursor-pointer transition-all duration-150 ${
                tab === 'proposals'
                  ? 'bg-black/[0.06] dark:bg-white/[0.1] text-zinc-950 dark:text-white shadow-xs'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-200'
              }`}
            >
              <Brain className="w-3.5 h-3.5 text-zinc-600 dark:text-zinc-300" />
              Memory Proposals ({proposals.length})
            </button>
          </div>
        </div>

        <button
          onClick={loadAll}
          className="h-9 flex items-center gap-1.5 px-3 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/50 dark:bg-white/[0.04] hover:bg-black/[0.04] dark:hover:bg-white/[0.08] text-xs font-medium text-zinc-600 dark:text-zinc-300 transition-all duration-150 active:scale-[0.98] cursor-pointer"
        >
          <RefreshCw className="w-3.5 h-3.5" />
          Refresh
        </button>
      </header>

      <div className="flex-1 min-h-0 overflow-y-auto p-6">
        <div className="max-w-4xl mx-auto">
          {loading ? (
            <div className="flex items-center justify-center py-16 text-xs text-zinc-500 gap-2">
              <Loader2 className="w-4 h-4 animate-spin" />
              Loading pending approvals…
            </div>
          ) : tab === 'tools' ? (
            approvals.length === 0 ? (
              <div className="text-center py-20 text-xs text-zinc-500">
                No pending tool approvals.
              </div>
            ) : (
              <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
                {approvals.map((a) => {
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
                      className="p-5 space-y-3 transition-all duration-150 hover:bg-black/[0.015] dark:hover:bg-white/[0.02]"
                    >
                      <div className="flex items-start justify-between gap-4">
                        <div>
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-sm font-semibold text-amber-500">
                              {a.tool_name}
                            </span>
                            {agent && (
                              <span className="text-[11px] px-2 py-0.5 rounded-full bg-black/[0.05] dark:bg-white/[0.08] text-zinc-700 dark:text-zinc-300">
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
                            className="h-8 flex items-center gap-1 px-3 rounded-lg bg-emerald-600/90 hover:bg-emerald-500 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                          >
                            <Check className="w-3.5 h-3.5" />
                            Approve
                          </button>
                          <button
                            onClick={() => handleToolDecision(a.id, false)}
                            className="h-8 flex items-center gap-1 px-3 rounded-lg bg-rose-600/90 hover:bg-rose-500 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                          >
                            <X className="w-3.5 h-3.5" />
                            Deny
                          </button>
                        </div>
                      </div>

                      <pre className="font-mono text-xs bg-zinc-950/90 text-zinc-200 p-3.5 rounded-xl border border-white/[0.06] overflow-x-auto">
                        {formattedParams}
                      </pre>
                    </div>
                  );
                })}
              </div>
            )
          ) : proposals.length === 0 ? (
            <div className="text-center py-20 text-xs text-zinc-500">
              No pending memory proposals.
            </div>
          ) : (
            <div className="rounded-2xl backdrop-blur-xl bg-white/60 dark:bg-white/[0.035] border border-black/[0.07] dark:border-white/[0.08] divide-y divide-black/[0.06] dark:divide-white/[0.06] overflow-hidden">
              {proposals.map((p) => (
                <div
                  key={p.id}
                  className="p-5 space-y-2.5 transition-all duration-150 hover:bg-black/[0.015] dark:hover:bg-white/[0.02]"
                >
                  <div className="flex items-start justify-between gap-4">
                    <div className="flex items-center gap-2 flex-wrap">
                      <span className="text-[11px] uppercase font-semibold px-2 py-0.5 rounded-md bg-black/[0.06] dark:bg-white/[0.1] text-zinc-800 dark:text-zinc-200">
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
                        className="h-8 flex items-center gap-1 px-3 rounded-lg bg-emerald-600/90 hover:bg-emerald-500 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                      >
                        <Check className="w-3.5 h-3.5" />
                        Approve
                      </button>
                      <button
                        onClick={() => handleProposalDecision(p.id, false)}
                        className="h-8 flex items-center gap-1 px-3 rounded-lg bg-rose-600/90 hover:bg-rose-500 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                      >
                        <X className="w-3.5 h-3.5" />
                        Reject
                      </button>
                    </div>
                  </div>

                  <p className="text-sm text-zinc-800 dark:text-zinc-200 leading-relaxed">
                    {p.content}
                  </p>

                  {p.reason && (
                    <p className="text-xs text-zinc-500">Reason: {p.reason}</p>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
