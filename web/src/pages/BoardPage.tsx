import React, { useEffect, useRef, useState } from 'react';
import {
  Plus,
  Play,
  Clock,
  X,
  Trash2,
  Edit3,
  Loader2,
  Ban,
  Terminal,
} from 'lucide-react';
import { api, streamSSE } from '../api/client';
import type { Task, TaskRun, TaskRunStep, TaskStatus } from '../api/types';
import { useAppStore } from '../stores/appStore';

const COLUMNS: { id: TaskStatus; label: string; dot: string }[] = [
  { id: 'backlog', label: 'Backlog', dot: 'bg-zinc-400' },
  { id: 'todo', label: 'To Do', dot: 'bg-sky-500' },
  { id: 'in_progress', label: 'In Progress', dot: 'bg-zinc-900 dark:bg-white' },
  { id: 'waiting_approval', label: 'Waiting Approval', dot: 'bg-amber-500' },
  { id: 'blocked', label: 'Blocked', dot: 'bg-amber-600' },
  { id: 'done', label: 'Done', dot: 'bg-emerald-500' },
  { id: 'failed', label: 'Failed', dot: 'bg-rose-500' },
];

export const BoardPage: React.FC = () => {
  const agents = useAppStore((s) => s.agents);
  const projects = useAppStore((s) => s.projects);

  const [tasks, setTasks] = useState<Task[]>([]);
  const [loading, setLoading] = useState(true);
  const [modalOpen, setModalOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<Task | null>(null);

  // Slide-over Run Viewer
  const [activeRunTask, setActiveRunTask] = useState<Task | null>(null);
  const [runs, setRuns] = useState<TaskRun[]>([]);
  const [selectedRun, setSelectedRun] = useState<TaskRun | null>(null);
  const [steps, setSteps] = useState<TaskRunStep[]>([]);
  const sseAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    loadTasks();
    return () => {
      sseAbortRef.current?.abort();
    };
  }, []);

  const loadTasks = async () => {
    setLoading(true);
    try {
      const list = await api.listTasks();
      setTasks(Array.isArray(list) ? list : []);
    } catch {
      setTasks([]);
    } finally {
      setLoading(false);
    }
  };

  const handleRunNow = async (task: Task) => {
    try {
      const run = await api.runTask(task.id);
      await loadTasks();
      openRunViewer(task, run.id);
    } catch {
      openRunViewer(task);
    }
  };

  const openRunViewer = async (task: Task, focusRunId?: string) => {
    setActiveRunTask(task);
    try {
      const list = await api.listRuns(task.id);
      const arr = Array.isArray(list) ? list : [];
      setRuns(arr);
      const targetId = focusRunId || task.last_run_id || arr[0]?.id;
      if (targetId) {
        selectRun(targetId);
      } else {
        setSelectedRun(null);
        setSteps([]);
      }
    } catch {
      setRuns([]);
    }
  };

  const selectRun = async (runId: string) => {
    sseAbortRef.current?.abort();
    try {
      const run = await api.getRun(runId);
      setSelectedRun(run);
      setSteps(Array.isArray(run.steps) ? run.steps : []);

      if (
        run.status === 'queued' ||
        run.status === 'running' ||
        run.status === 'waiting_approval'
      ) {
        const controller = new AbortController();
        sseAbortRef.current = controller;
        streamSSE<Record<string, unknown>>(
          `/api/runs/${runId}/events`,
          { method: 'GET', signal: controller.signal },
          (ev) => {
            const d = ev.data ?? {};
            if (ev.event === 'step') {
              const step = d as unknown as TaskRunStep;
              setSteps((prev) => {
                const exists = prev.some((s) => s.id === step.id);
                return exists ? prev : [...prev, step];
              });
            } else if (ev.event === 'delta') {
              const chunk = String(d.delta ?? d.text ?? d.content ?? '');
              if (!chunk) return;
              setSteps((prev) => {
                const liveIdx = prev.findIndex(
                  (s) => s.id === 'live-model-stream',
                );
                if (liveIdx >= 0) {
                  const next = [...prev];
                  const cur = next[liveIdx];
                  next[liveIdx] = {
                    ...cur,
                    output_json:
                      (cur.output_json === '{}' ? '' : cur.output_json) + chunk,
                  };
                  return next;
                }
                const liveStep: TaskRunStep = {
                  id: 'live-model-stream',
                  run_id: runId,
                  step_index: prev.length + 1,
                  kind: 'model',
                  name: 'assistant',
                  input_json: '{}',
                  output_json: chunk,
                  duration_ms: 0,
                  created_at: new Date().toISOString(),
                };
                return [...prev, liveStep];
              });
            } else if (ev.event === 'tool_start') {
              const rawId = d.tool_call_id || d.id;
              const toolCallId = rawId ? String(rawId) : `${Date.now()}`;
              const name = String(d.name ?? d.tool_name ?? 'tool');
              const args = d.arguments ?? d.params ?? d.input;
              const inputStr =
                typeof args === 'string'
                  ? args
                  : JSON.stringify(args ?? {}, null, 2);
              const stepId = `live-tool-${toolCallId}`;
              setSteps((prev) => {
                if (prev.some((s) => s.id === stepId)) return prev;
                const liveStep: TaskRunStep = {
                  id: stepId,
                  run_id: runId,
                  step_index: prev.length + 1,
                  kind: 'tool',
                  name,
                  input_json: inputStr,
                  output_json: '{}',
                  duration_ms: 0,
                  created_at: new Date().toISOString(),
                };
                return [...prev, liveStep];
              });
            } else if (ev.event === 'tool_result') {
              const rawId = d.tool_call_id || d.id;
              const toolCallId = rawId ? String(rawId) : '';
              const name = String(d.name ?? d.tool_name ?? 'tool');
              const isErr = Boolean(d.is_error);
              const output = d.output ?? d.result ?? '';
              const outStr =
                typeof output === 'string'
                  ? output
                  : JSON.stringify(output, null, 2);
              setSteps((prev) => {
                const targetId = toolCallId ? `live-tool-${toolCallId}` : '';
                const idx = prev.findIndex(
                  (s) =>
                    (targetId && s.id === targetId) ||
                    (s.kind === 'tool' &&
                      s.name === name &&
                      s.output_json === '{}'),
                );
                if (idx >= 0) {
                  const next = [...prev];
                  next[idx] = {
                    ...next[idx],
                    output_json: isErr ? next[idx].output_json : outStr,
                    error_text: isErr ? outStr : undefined,
                  };
                  return next;
                }
                return [
                  ...prev,
                  {
                    id: targetId || `live-tool-res-${Date.now()}`,
                    run_id: runId,
                    step_index: prev.length + 1,
                    kind: 'tool',
                    name,
                    input_json: '{}',
                    output_json: isErr ? '{}' : outStr,
                    error_text: isErr ? outStr : undefined,
                    duration_ms: 0,
                    created_at: new Date().toISOString(),
                  },
                ];
              });
            } else if (ev.event === 'approval_required') {
              const appr = (
                d.approval && typeof d.approval === 'object' ? d.approval : d
              ) as Record<string, unknown>;
              const apprId = String(appr.id ?? d.approval_id ?? Date.now());
              const toolName = String(
                appr.tool_name ?? d.tool_name ?? 'approval',
              );
              const paramsRaw = appr.params_json ?? d.params_json ?? d.params;
              const inputStr =
                typeof paramsRaw === 'string'
                  ? paramsRaw
                  : JSON.stringify(paramsRaw ?? {}, null, 2);
              const reason = appr.reason ?? d.reason;
              setSteps((prev) => {
                const stepId = `live-appr-${apprId}`;
                if (prev.some((s) => s.id === stepId)) return prev;
                return [
                  ...prev,
                  {
                    id: stepId,
                    run_id: runId,
                    step_index: prev.length + 1,
                    kind: 'approval',
                    name: toolName,
                    input_json: inputStr,
                    output_json: reason ? String(reason) : 'Waiting for approval',
                    duration_ms: 0,
                    created_at: new Date().toISOString(),
                  },
                ];
              });
              setSelectedRun((prev) =>
                prev ? { ...prev, status: 'waiting_approval' } : prev,
              );
              loadTasks();
            } else if (ev.event === 'error') {
              const errMsg = String(d.error ?? d.message ?? 'Run error');
              setSelectedRun((prev) =>
                prev ? { ...prev, status: 'failed', error_text: errMsg } : prev,
              );
              loadTasks();
            } else if (ev.event === 'status' || ev.event === 'done') {
              api.getRun(runId).then((fresh) => {
                setSelectedRun(fresh);
                if (Array.isArray(fresh.steps)) setSteps(fresh.steps);
              });
              loadTasks();
            }
          },
        ).catch(() => {
          // ignore abort
        });
      }
    } catch {
      // ignore
    }
  };

  const handleCancelRun = async (runId: string) => {
    try {
      await api.cancelRun(runId);
      selectRun(runId);
      loadTasks();
    } catch {
      // ignore
    }
  };

  const handleDeleteTask = async (taskId: string) => {
    try {
      await api.deleteTask(taskId);
      setTasks((prev) => prev.filter((t) => t.id !== taskId));
    } catch {
      // ignore
    }
  };

  const handleMoveStatus = async (task: Task, status: TaskStatus) => {
    try {
      const updated = await api.updateTask(task.id, { status });
      setTasks((prev) => prev.map((t) => (t.id === task.id ? updated : t)));
    } catch {
      // ignore
    }
  };

  return (
    <div className="h-full min-h-0 flex flex-col overflow-hidden">
      {/* Header */}
      <header className="h-14 shrink-0 px-6 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center justify-between backdrop-blur-xl bg-white/55 dark:bg-white/[0.02]">
        <div>
          <h1 className="text-sm font-semibold tracking-tight">Task Board</h1>
          <p className="text-xs text-zinc-500">
            Autonomous tasks, cron schedules &amp; live run logs
          </p>
        </div>
        <button
          onClick={() => {
            setEditingTask(null);
            setModalOpen(true);
          }}
          className="h-9 flex items-center gap-1.5 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium px-3.5 transition-all duration-150 active:scale-[0.98] cursor-pointer"
        >
          <Plus className="w-3.5 h-3.5" />
          New Task
        </button>
      </header>

      {/* Kanban Columns */}
      <div className="flex-1 min-h-0 overflow-x-auto overflow-y-hidden p-4">
        {loading ? (
          <div className="h-full flex items-center justify-center text-zinc-500 text-xs gap-2">
            <Loader2 className="w-4 h-4 animate-spin" />
            Loading board…
          </div>
        ) : (
          <div className="h-full min-h-0 flex gap-3.5 min-w-max">
            {COLUMNS.map((col) => {
              const colTasks = tasks.filter((t) => t.status === col.id);
              return (
                <div
                  key={col.id}
                  className="w-72 h-full min-h-0 flex flex-col rounded-2xl backdrop-blur-xl bg-white/50 dark:bg-white/[0.03] border border-black/[0.07] dark:border-white/[0.08]"
                >
                  <div className="px-3.5 py-2.5 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center justify-between shrink-0">
                    <div className="flex items-center gap-2 text-xs font-semibold">
                      <span className={`w-2 h-2 rounded-full ${col.dot}`} />
                      {col.label}
                    </div>
                    <span className="text-[11px] font-mono text-zinc-500">
                      {colTasks.length}
                    </span>
                  </div>

                  <div className="flex-1 min-h-0 overflow-y-auto divide-y divide-black/[0.06] dark:divide-white/[0.06]">
                    {colTasks.map((task) => {
                      const agent = agents.find((a) => a.id === task.agent_id);
                      const parentTask = task.parent_task_id
                        ? tasks.find((t) => t.id === task.parent_task_id)
                        : undefined;
                      return (
                        <div
                          key={task.id}
                          className="p-3.5 space-y-2 transition-all duration-150 hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex items-center gap-1.5 min-w-0">
                              <span className="text-[10px] font-mono text-zinc-400 shrink-0">
                                {task.code}
                              </span>
                              {task.parent_task_id && (
                                <span
                                  title={
                                    parentTask
                                      ? `Parent: ${parentTask.code} — ${parentTask.title}`
                                      : `Parent: ${task.parent_task_id}`
                                  }
                                  className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-black/[0.05] dark:bg-white/[0.08] text-zinc-500 dark:text-zinc-400 truncate"
                                >
                                  ↳ {parentTask?.code || task.parent_task_id.slice(0, 8)}
                                </span>
                              )}
                            </div>
                            <div className="flex items-center gap-1">
                              {Boolean(task.cron_enabled) && task.cron_expr && (
                                <span
                                  title={`Cron: ${task.cron_expr}`}
                                  className="text-[10px] px-1.5 py-0.5 rounded bg-black/[0.06] dark:bg-white/[0.1] text-zinc-700 dark:text-zinc-300 flex items-center gap-1 font-mono"
                                >
                                  <Clock className="w-2.5 h-2.5" />
                                  {task.cron_expr}
                                </span>
                              )}
                              <button
                                onClick={() => {
                                  setEditingTask(task);
                                  setModalOpen(true);
                                }}
                                className="p-1 rounded-md text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
                                title="Edit task"
                              >
                                <Edit3 className="w-3 h-3" />
                              </button>
                              <button
                                onClick={() => handleDeleteTask(task.id)}
                                className="p-1 rounded-md text-zinc-400 hover:text-rose-500 transition-all duration-150 cursor-pointer"
                                title="Delete task"
                              >
                                <Trash2 className="w-3 h-3" />
                              </button>
                            </div>
                          </div>

                          <div className="text-xs font-medium text-zinc-900 dark:text-zinc-100">
                            {task.title}
                          </div>

                          {task.description && (
                            <p className="text-[11px] text-zinc-500 line-clamp-2">
                              {task.description}
                            </p>
                          )}

                          <div className="flex items-center justify-between gap-2 pt-1">
                            <select
                              value={task.status}
                              onChange={(e) =>
                                handleMoveStatus(
                                  task,
                                  e.target.value as TaskStatus,
                                )
                              }
                              className="h-7 text-[10px] rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.05] px-1.5 text-zinc-600 dark:text-zinc-300 focus:outline-none focus:ring-1 focus:ring-white/20 transition-all duration-150"
                            >
                              {COLUMNS.map((c) => (
                                <option key={c.id} value={c.id}>
                                  {c.label}
                                </option>
                              ))}
                            </select>

                            <div className="flex items-center gap-1.5">
                              {agent && (
                                <span className="text-[10px] text-zinc-400 truncate max-w-20">
                                  {agent.name}
                                </span>
                              )}
                              <button
                                onClick={() => openRunViewer(task)}
                                className="h-7 w-7 inline-flex items-center justify-center rounded-lg border border-black/[0.08] dark:border-white/[0.1] bg-white/40 dark:bg-white/[0.04] text-zinc-500 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
                                title="View runs"
                              >
                                <Terminal className="w-3 h-3" />
                              </button>
                              <button
                                onClick={() => handleRunNow(task)}
                                className="h-7 flex items-center gap-1 px-2.5 rounded-lg bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-[10px] font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                              >
                                <Play className="w-2.5 h-2.5" />
                                Run
                              </button>
                            </div>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Create / Edit Modal */}
      {modalOpen && (
        <TaskModal
          task={editingTask}
          agents={agents}
          projects={projects}
          onClose={() => setModalOpen(false)}
          onSaved={() => {
            setModalOpen(false);
            loadTasks();
          }}
        />
      )}

      {/* Slide-over Run Viewer */}
      {activeRunTask && (
        <div className="fixed inset-0 z-40 flex justify-end bg-black/50 backdrop-blur-sm">
          <div className="w-full max-w-xl h-full min-h-0 backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border-l border-black/[0.08] dark:border-white/[0.1] flex flex-col">
            <div className="h-14 shrink-0 px-5 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center justify-between">
              <div>
                <div className="text-xs font-mono text-zinc-400">
                  {activeRunTask.code}
                </div>
                <h2 className="text-sm font-semibold">{activeRunTask.title}</h2>
              </div>
              <button
                onClick={() => {
                  sseAbortRef.current?.abort();
                  setActiveRunTask(null);
                }}
                className="h-8 w-8 inline-flex items-center justify-center rounded-lg hover:bg-black/[0.05] dark:hover:bg-white/[0.08] transition-all duration-150 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="px-5 py-3 shrink-0 border-b border-black/[0.06] dark:border-white/[0.06] flex items-center justify-between gap-3">
              <select
                value={selectedRun?.id || ''}
                onChange={(e) => selectRun(e.target.value)}
                className="h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs flex-1 focus:outline-none focus:ring-2 focus:ring-white/20"
              >
                {runs.length === 0 && <option value="">No runs yet</option>}
                {runs.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.id.slice(0, 8)} — {r.status} ({new Date(r.created_at).toLocaleTimeString()})
                  </option>
                ))}
              </select>

              {selectedRun &&
                (selectedRun.status === 'running' ||
                  selectedRun.status === 'queued') && (
                  <button
                    onClick={() => handleCancelRun(selectedRun.id)}
                    className="h-9 flex items-center gap-1 px-3 rounded-xl bg-rose-600/90 hover:bg-rose-500 text-white text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
                  >
                    <Ban className="w-3.5 h-3.5" />
                    Cancel
                  </button>
                )}
            </div>

            <div className="flex-1 min-h-0 overflow-y-auto p-5 space-y-4">
              {selectedRun && (
                <div className="rounded-xl border border-black/[0.07] dark:border-white/[0.08] bg-black/[0.03] dark:bg-white/[0.03] p-3.5 text-xs space-y-1">
                  <div className="flex items-center justify-between">
                    <span className="font-medium">
                      Status:{' '}
                      <span className="uppercase font-mono text-zinc-900 dark:text-white">
                        {selectedRun.status}
                      </span>
                    </span>
                    <span className="text-zinc-400">
                      Iteration {selectedRun.iteration}
                    </span>
                  </div>
                  {selectedRun.result_text && (
                    <p className="text-zinc-700 dark:text-zinc-300 pt-1">
                      {selectedRun.result_text}
                    </p>
                  )}
                  {selectedRun.error_text && (
                    <p className="text-rose-500 pt-1">{selectedRun.error_text}</p>
                  )}
                </div>
              )}

              {steps.length === 0 ? (
                <p className="text-xs text-zinc-500 text-center py-8">
                  No execution steps recorded yet.
                </p>
              ) : (
                <div className="divide-y divide-black/[0.06] dark:divide-white/[0.06] rounded-xl border border-black/[0.07] dark:border-white/[0.08] overflow-hidden">
                  {steps.map((st) => (
                    <div
                      key={st.id}
                      className="p-3.5 text-xs space-y-1.5"
                    >
                      <div className="flex items-center justify-between">
                        <span className="font-mono font-medium">
                          #{st.step_index} [{st.kind}] {st.name}
                        </span>
                        <span className="text-[11px] text-zinc-400">
                          {st.duration_ms}ms
                        </span>
                      </div>
                      {st.input_json && st.input_json !== '{}' && (
                        <pre className="font-mono text-[11px] bg-zinc-950/90 text-zinc-300 p-2.5 rounded-lg overflow-x-auto max-h-36">
                          {st.input_json}
                        </pre>
                      )}
                      {st.output_json && st.output_json !== '{}' && (
                        <pre className="font-mono text-[11px] bg-zinc-950/90 text-emerald-300 p-2.5 rounded-lg overflow-x-auto max-h-36">
                          {st.output_json}
                        </pre>
                      )}
                      {st.error_text && (
                        <div className="text-rose-500 font-mono text-[11px]">
                          {st.error_text}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

interface TaskModalProps {
  task: Task | null;
  agents: { id: string; name: string }[];
  projects: { id: string; name: string }[];
  onClose: () => void;
  onSaved: () => void;
}

const TaskModal: React.FC<TaskModalProps> = ({
  task,
  agents,
  projects,
  onClose,
  onSaved,
}) => {
  const [title, setTitle] = useState(task?.title || '');
  const [description, setDescription] = useState(task?.description || '');
  const [status, setStatus] = useState<TaskStatus>(task?.status || 'todo');
  const [priority, setPriority] = useState(task?.priority ?? 2);
  const [agentId, setAgentId] = useState(task?.agent_id || agents[0]?.id || '');
  const [projectId, setProjectId] = useState(task?.project_id || '');
  const [cronExpr, setCronExpr] = useState(task?.cron_expr || '');
  const [cronEnabled, setCronEnabled] = useState(Boolean(task?.cron_enabled));
  const [saving, setSaving] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return;
    setSaving(true);
    try {
      const payload = {
        title: title.trim(),
        description,
        status,
        priority: Number(priority),
        agent_id: agentId || null,
        project_id: projectId || null,
        cron_expr: cronExpr.trim(),
        cron_enabled: cronEnabled,
      };
      if (task) {
        await api.updateTask(task.id, payload);
      } else {
        await api.createTask(payload);
      }
      onSaved();
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 backdrop-blur-sm p-4"
      onClick={onClose}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={handleSubmit}
        className="w-full max-w-lg rounded-2xl backdrop-blur-2xl bg-white/85 dark:bg-zinc-950/85 border border-black/[0.08] dark:border-white/[0.12] p-6 space-y-4 shadow-2xl transition-all duration-150"
      >
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">
            {task ? `Edit ${task.code}` : 'Create Task'}
          </h2>
          <button
            type="button"
            onClick={onClose}
            className="h-8 w-8 inline-flex items-center justify-center rounded-lg text-zinc-400 hover:text-zinc-900 dark:hover:text-white transition-all duration-150 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="space-y-3">
          <div>
            <label className="block text-xs font-medium text-zinc-500 mb-1">
              Title
            </label>
            <input
              required
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-zinc-500 mb-1">
              Description
            </label>
            <textarea
              rows={3}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              className="w-full rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-white/20"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1">
                Agent
              </label>
              <select
                value={agentId}
                onChange={(e) => setAgentId(e.target.value)}
                className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              >
                <option value="">Unassigned</option>
                {agents.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name}
                  </option>
                ))}
              </select>
            </div>

            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1">
                Project
              </label>
              <select
                value={projectId}
                onChange={(e) => setProjectId(e.target.value)}
                className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              >
                <option value="">None</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1">
                Status
              </label>
              <select
                value={status}
                onChange={(e) => setStatus(e.target.value as TaskStatus)}
                className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-2.5 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              >
                {COLUMNS.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.label}
                  </option>
                ))}
              </select>
            </div>

            <div>
              <label className="block text-xs font-medium text-zinc-500 mb-1">
                Priority (1-5)
              </label>
              <input
                type="number"
                min={1}
                max={5}
                value={priority}
                onChange={(e) => setPriority(Number(e.target.value))}
                className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs focus:outline-none focus:ring-2 focus:ring-white/20"
              />
            </div>
          </div>

          <div className="pt-1 space-y-2">
            <label className="flex items-center gap-2 text-xs font-medium cursor-pointer">
              <input
                type="checkbox"
                checked={cronEnabled}
                onChange={(e) => setCronEnabled(e.target.checked)}
              />
              Enable Cron Schedule
            </label>
            <input
              value={cronExpr}
              onChange={(e) => setCronExpr(e.target.value)}
              placeholder="e.g. 0 9 * * 1-5"
              className="w-full h-9 rounded-xl border border-black/[0.08] dark:border-white/[0.1] bg-white/60 dark:bg-white/[0.04] px-3 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-white/20"
            />
          </div>
        </div>

        <div className="flex justify-end gap-2 pt-2">
          <button
            type="button"
            onClick={onClose}
            className="h-9 px-3.5 rounded-xl border border-black/[0.08] dark:border-white/[0.1] text-xs font-medium hover:bg-black/[0.04] dark:hover:bg-white/[0.06] transition-all duration-150 cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={saving}
            className="h-9 px-4 rounded-xl bg-zinc-900 text-white hover:bg-zinc-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200 text-xs font-medium transition-all duration-150 active:scale-[0.98] cursor-pointer"
          >
            {saving ? 'Saving…' : 'Save Task'}
          </button>
        </div>
      </form>
    </div>
  );
};
