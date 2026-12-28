package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/tools"
	"github.com/google/uuid"
)

const (
	workerPollInterval = 2 * time.Second
	workerLeaseTTL     = 60 * time.Second
	workerLeaseRenew   = 15 * time.Second
)

// WorkerPool runs background task-execution workers with durable step replay and lease renewal.
type WorkerPool struct {
	eng         *Engine
	concurrency int

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wakeCh chan struct{}
}

// NewWorkerPool creates a WorkerPool with the given concurrency (minimum 1).
func NewWorkerPool(eng *Engine, concurrency int) *WorkerPool {
	if concurrency <= 0 {
		concurrency = 1
	}
	return &WorkerPool{
		eng:         eng,
		concurrency: concurrency,
		wakeCh:      make(chan struct{}, 1),
	}
}

// Start recovers stale runs and launches the worker goroutines.
func (w *WorkerPool) Start(ctx context.Context) {
	w.mu.Lock()
	if w.cancel != nil {
		w.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.mu.Unlock()

	_, _ = w.eng.store.RecoverStaleRuns(runCtx, time.Now().UTC())

	for i := 0; i < w.concurrency; i++ {
		workerID := fmt.Sprintf("worker-%d-%s", i, uuid.NewString()[:8])
		w.wg.Add(1)
		go func(owner string) {
			defer w.wg.Done()
			w.workerLoop(runCtx, owner)
		}(workerID)
	}
}

// Stop signals all worker goroutines to stop and waits for them to exit.
func (w *WorkerPool) Stop() {
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	w.wg.Wait()
}

// ResumeRun transitions a waiting_approval task run back to queued so workers pick it up.
func (w *WorkerPool) ResumeRun(ctx context.Context, runID string) error {
	run, err := w.eng.store.GetTaskRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("get task run %q: %w", runID, err)
	}
	if run.Status != "waiting_approval" {
		return fmt.Errorf("task run %q has status %q, expected waiting_approval", runID, run.Status)
	}

	if err := w.eng.store.UpdateTaskRunStatus(ctx, runID, "queued", run.ResultText, "", run.Iteration); err != nil {
		return fmt.Errorf("requeue task run %q: %w", runID, err)
	}

	if task, err := w.eng.store.GetTask(ctx, run.TaskID); err == nil && task != nil {
		if task.Status == "waiting_approval" {
			task.Status = "in_progress"
			_ = w.eng.store.UpdateTask(ctx, task)
		}
	}

	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
	return nil
}

func (w *WorkerPool) workerLoop(ctx context.Context, leaseOwner string) {
	ticker := time.NewTicker(workerPollInterval)
	defer ticker.Stop()

	for {
		claimed, err := w.eng.store.ClaimNextTaskRun(ctx, leaseOwner, workerLeaseTTL)
		if err == nil && claimed != nil {
			w.executeRun(ctx, claimed, leaseOwner)
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-w.wakeCh:
		case <-ticker.C:
		}
	}
}

func (w *WorkerPool) executeRun(ctx context.Context, run *db.TaskRun, leaseOwner string) {
	leaseCtx, cancelLease := context.WithCancel(ctx)
	defer cancelLease()

	go func() {
		ticker := time.NewTicker(workerLeaseRenew)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				_ = w.eng.store.RenewTaskRunLease(leaseCtx, run.ID, leaseOwner, workerLeaseTTL)
			}
		}
	}()

	failRun := func(err error) {
		_ = w.eng.store.UpdateTaskRunStatus(ctx, run.ID, "failed", "", err.Error(), run.Iteration)
		if task, tErr := w.eng.store.GetTask(ctx, run.TaskID); tErr == nil && task != nil {
			task.Status = "failed"
			task.LastRunID = run.ID
			_ = w.eng.store.UpdateTask(ctx, task)
		}
		w.eng.broker.Publish(run.ID, ChatEvent{
			Type: "error",
			Data: map[string]any{"run_id": run.ID, "error": err.Error()},
		})
	}

	task, err := w.eng.store.GetTask(ctx, run.TaskID)
	if err != nil {
		failRun(fmt.Errorf("get task %q: %w", run.TaskID, err))
		return
	}
	if task.Status != "in_progress" {
		task.Status = "in_progress"
		task.LastRunID = run.ID
		_ = w.eng.store.UpdateTask(ctx, task)
	}

	agentID := run.AgentID
	if agentID == "" {
		agentID = task.AgentID
	}
	ag, err := w.eng.store.GetAgent(ctx, agentID)
	if err != nil {
		failRun(fmt.Errorf("get agent %q: %w", agentID, err))
		return
	}

	var projectRoot string
	if task.ProjectID != "" {
		if proj, pErr := w.eng.store.GetProject(ctx, task.ProjectID); pErr == nil && proj != nil {
			projectRoot = proj.RootPath
		}
	}

	prov, err := w.eng.router.Get(ag.Provider)
	if err != nil {
		failRun(fmt.Errorf("get provider %q: %w", ag.Provider, err))
		return
	}
	isLocal := prov.IsLocal()

	taskPrompt := fmt.Sprintf("Task [%s]: %s", task.Code, task.Title)
	if strings.TrimSpace(task.Description) != "" {
		taskPrompt += "\n\n" + task.Description
	}

	sysPrompt, recalled, err := BuildSystemPrompt(ctx, w.eng.store, w.eng.mem, ag, task.ProjectID, task.ID, isLocal, taskPrompt)
	if err != nil {
		failRun(fmt.Errorf("build system prompt: %w", err))
		return
	}

	w.eng.broker.Publish(run.ID, ChatEvent{
		Type: "meta",
		Data: map[string]any{
			"run_id":         run.ID,
			"task_id":        task.ID,
			"agent_id":       ag.ID,
			"provider":       ag.Provider,
			"model":          ag.Model,
			"recalled_count": len(recalled),
		},
	})

	parentAgentID := parseDelegatedParentAgentID(task.Description)

	var allTools []llm.ToolDef
	if w.eng.tools != nil {
		allTools, err = w.eng.tools.ListLLMTools(ctx, ag.ID, parentAgentID)
		if err != nil {
			failRun(fmt.Errorf("list tools: %w", err))
			return
		}
	}

	useOnDemand := isLocal && len(allTools) > 6
	var loadedTools map[string]bool
	if useOnDemand {
		allTools = append(allTools, toolLoadDef())
		loadedTools = make(map[string]bool)
		_, indexPrompt := tools.BuildOnDemandTools(allTools, loadedTools)
		if indexPrompt != "" {
			sysPrompt += "\n" + indexPrompt
		}
	}

	// Replay existing task_run_steps for durable crash recovery.
	steps, err := w.eng.store.ListTaskRunSteps(ctx, run.ID)
	if err != nil {
		failRun(fmt.Errorf("list run steps: %w", err))
		return
	}

	messages, executedCalls, stepIndex, iter := replaySteps(taskPrompt, steps, run.Iteration, allTools, loadedTools)

	execToolCalls := func(tcs []llm.ToolCall, currentIter int) (paused bool, err error) {
		for _, tc := range tcs {
			if executedCalls[tc.ID] {
				continue
			}

			w.eng.broker.Publish(run.ID, ChatEvent{
				Type: "tool_start",
				Data: map[string]any{
					"run_id":       run.ID,
					"tool_call_id": tc.ID,
					"tool_name":    tc.Name,
					"arguments":    json.RawMessage(tc.Arguments),
				},
			})

			approvedID := w.findApprovedForRun(ctx, run.ID, tc.Name, tc.Arguments)
			execCtx := tools.ExecContext{
				AgentID:       ag.ID,
				ParentAgentID: parentAgentID,
				ProjectID:     task.ProjectID,
				ProjectRoot:   projectRoot,
				TaskID:        task.ID,
				RunID:         run.ID,
				IsLocalModel:  isLocal,
				ApprovedID:    approvedID,
			}

			start := time.Now()
			var out string
			var toolErr error
			if tc.Name == tools.ToolLoadName {
				out, toolErr = tools.HandleToolLoad(allTools, loadedTools, tc.Arguments)
			} else if w.eng.tools == nil {
				toolErr = errors.New("tool registry is not configured")
			} else {
				out, toolErr = w.eng.tools.Invoke(ctx, execCtx, tc.Name, tc.Arguments)
			}
			durMs := time.Since(start).Milliseconds()

			if toolErr != nil {
				var apprReq *tools.ErrApprovalRequired
				if errors.As(toolErr, &apprReq) {
					_ = w.eng.store.UpdateTaskRunStatus(ctx, run.ID, "waiting_approval", "", "", currentIter)
					task.Status = "waiting_approval"
					task.LastRunID = run.ID
					_ = w.eng.store.UpdateTask(ctx, task)

					w.eng.broker.Publish(run.ID, ChatEvent{
						Type: "approval_required",
						Data: map[string]any{
							"run_id":       run.ID,
							"approval":     apprReq.Approval,
							"tool_call_id": tc.ID,
							"tool_name":    tc.Name,
						},
					})
					return true, nil
				}
				out = fmt.Sprintf("error: %v", toolErr)
			}

			inBytes, _ := json.Marshal(toolStepInput{
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Arguments:  tc.Arguments,
			})
			outBytes, _ := json.Marshal(toolStepOutput{Output: out})
			errText := ""
			if toolErr != nil {
				errText = toolErr.Error()
			}

			if sErr := w.eng.store.AddTaskRunStep(ctx, &db.TaskRunStep{
				RunID:      run.ID,
				StepIndex:  stepIndex,
				Kind:       "tool",
				Name:       tc.Name,
				InputJSON:  string(inBytes),
				OutputJSON: string(outBytes),
				ErrorText:  errText,
				DurationMs: durMs,
			}); sErr != nil {
				return false, fmt.Errorf("record tool step: %w", sErr)
			}
			stepIndex++
			executedCalls[tc.ID] = true

			w.eng.broker.Publish(run.ID, ChatEvent{
				Type: "tool_result",
				Data: map[string]any{
					"run_id":       run.ID,
					"tool_call_id": tc.ID,
					"tool_name":    tc.Name,
					"output":       out,
					"is_error":     toolErr != nil,
				},
			})

			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				Content:    out,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}
		return false, nil
	}

	// If we resumed or recovered mid-tool-execution after a recorded model step, finish its pending tool calls first.
	if len(messages) > 0 {
		last := messages[len(messages)-1]
		if last.Role == llm.RoleAssistant && len(last.ToolCalls) > 0 {
			paused, err := execToolCalls(last.ToolCalls, iter)
			if err != nil {
				failRun(err)
				return
			}
			if paused {
				return
			}
		}
	}

	var finalContent string
	for iter < maxToolIterations {
		iter++
		toolDefs := allTools
		if useOnDemand {
			toolDefs, _ = tools.BuildOnDemandTools(allTools, loadedTools)
		}
		start := time.Now()
		resp, err := prov.StreamChat(ctx, llm.ChatRequest{
			Model:        ag.Model,
			SystemPrompt: sysPrompt,
			Messages:     messages,
			Tools:        toolDefs,
			Temperature:  ag.Temperature,
			MaxTokens:    ag.MaxTokens,
			ProjectRoot:  projectRoot,
		}, func(se llm.StreamEvent) {
			if se.Type == llm.EventDelta && se.Delta != "" {
				w.eng.broker.Publish(run.ID, ChatEvent{
					Type: "delta",
					Data: map[string]any{"run_id": run.ID, "delta": se.Delta},
				})
			}
		})
		durMs := time.Since(start).Milliseconds()
		if err != nil {
			failRun(fmt.Errorf("stream chat: %w", err))
			return
		}
		_ = w.eng.RecordUsage(ctx, "", run.ID, ag.ID, ag.Provider, ag.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, durMs)

		reqBytes, _ := json.Marshal(map[string]any{"iteration": iter, "model": ag.Model})
		respBytes, _ := json.Marshal(resp)
		if err := w.eng.store.AddTaskRunStep(ctx, &db.TaskRunStep{
			RunID:      run.ID,
			StepIndex:  stepIndex,
			Kind:       "model",
			Name:       ag.Model,
			InputJSON:  string(reqBytes),
			OutputJSON: string(respBytes),
			DurationMs: durMs,
		}); err != nil {
			failRun(fmt.Errorf("record model step: %w", err))
			return
		}
		stepIndex++

		_ = w.eng.store.UpdateTaskRunStatus(ctx, run.ID, "running", "", "", iter)

		messages = append(messages, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		if len(resp.ToolCalls) == 0 {
			finalContent = resp.Content
			break
		}

		paused, err := execToolCalls(resp.ToolCalls, iter)
		if err != nil {
			failRun(err)
			return
		}
		if paused {
			return
		}
	}

	if err := w.eng.store.UpdateTaskRunStatus(ctx, run.ID, "completed", finalContent, "", iter); err != nil {
		failRun(fmt.Errorf("complete run: %w", err))
		return
	}

	task.Status = "done"
	task.LastRunID = run.ID
	if err := w.eng.store.UpdateTask(ctx, task); err != nil {
		failRun(fmt.Errorf("update task done: %w", err))
		return
	}

	if w.eng.mem != nil {
		doneItems := []string{fmt.Sprintf("Completed task %s (%s)", task.Code, task.Title)}
		if strings.TrimSpace(finalContent) != "" {
			summary := finalContent
			if len(summary) > 500 {
				summary = summary[:500] + "..."
			}
			doneItems = append(doneItems, summary)
		}
		doneJSON, _ := json.Marshal(doneItems)
		_, _ = w.eng.mem.WriteHandoff(ctx, db.Handoff{
			ScopeKind: "task",
			ScopeID:   task.ID,
			AgentID:   ag.ID,
			Source:    "agent",
			DoneJSON:  string(doneJSON),
		})
	}

	w.eng.broker.Publish(run.ID, ChatEvent{
		Type: "done",
		Data: map[string]any{
			"run_id":    run.ID,
			"task_id":   task.ID,
			"result":    finalContent,
			"iteration": iter,
		},
	})
}

func (w *WorkerPool) findApprovedForRun(ctx context.Context, runID, toolName string, rawArgs json.RawMessage) string {
	apprs, err := w.eng.store.ListApprovals(ctx, "approved")
	if err != nil {
		return ""
	}
	normArgs := strings.TrimSpace(string(rawArgs))
	for _, a := range apprs {
		if a.RunID == runID && a.ToolName == toolName && strings.TrimSpace(a.ParamsJSON) == normArgs {
			return a.ID
		}
	}
	for _, a := range apprs {
		if a.RunID == runID && a.ToolName == toolName {
			return a.ID
		}
	}
	return ""
}

type toolStepInput struct {
	ToolCallID string          `json:"tool_call_id"`
	Name       string          `json:"name"`
	Arguments  json.RawMessage `json:"arguments"`
}

type toolStepOutput struct {
	Output string `json:"output"`
}

func parseDelegatedParentAgentID(desc string) string {
	for _, prefix := range []string{"[delegated_by_agent:", "[delegated_by agent="} {
		idx := strings.Index(desc, prefix)
		if idx < 0 {
			continue
		}
		rest := desc[idx+len(prefix):]
		end := strings.IndexAny(rest, " \t\r\n]")
		if end < 0 {
			return strings.TrimSpace(rest)
		}
		return strings.TrimSpace(rest[:end])
	}
	return ""
}

func replaySteps(initialPrompt string, steps []db.TaskRunStep, runIter int, allTools []llm.ToolDef, loadedTools map[string]bool) ([]llm.Message, map[string]bool, int, int) {
	messages := []llm.Message{
		{Role: llm.RoleUser, Content: initialPrompt},
	}
	executedCalls := make(map[string]bool)
	modelSteps := 0

	for _, st := range steps {
		switch st.Kind {
		case "model":
			modelSteps++
			var resp llm.ChatResponse
			if err := json.Unmarshal([]byte(st.OutputJSON), &resp); err == nil {
				messages = append(messages, llm.Message{
					Role:      llm.RoleAssistant,
					Content:   resp.Content,
					ToolCalls: resp.ToolCalls,
				})
			}
		case "tool":
			var in toolStepInput
			_ = json.Unmarshal([]byte(st.InputJSON), &in)
			var out toolStepOutput
			_ = json.Unmarshal([]byte(st.OutputJSON), &out)
			content := out.Output
			if content == "" && st.ErrorText != "" {
				content = "error: " + st.ErrorText
			}
			if in.ToolCallID != "" {
				executedCalls[in.ToolCallID] = true
			}
			if st.Name == tools.ToolLoadName && st.ErrorText == "" && loadedTools != nil {
				_, _ = tools.HandleToolLoad(allTools, loadedTools, in.Arguments)
			}
			messages = append(messages, llm.Message{
				Role:       llm.RoleTool,
				Content:    content,
				ToolCallID: in.ToolCallID,
				ToolName:   st.Name,
			})
		}
	}

	iter := runIter
	if modelSteps > iter {
		iter = modelSteps
	}
	return messages, executedCalls, len(steps), iter
}
