package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

// StepSpec defines one step in a deterministic + AI pipeline.
type StepSpec struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Kind    string         `json:"kind"` // shell, gate, record, agent
	Command string         `json:"command,omitempty"`
	Expect  string         `json:"expect,omitempty"`
	Harness string         `json:"harness,omitempty"`
	Prompt  string         `json:"prompt,omitempty"`
	Action  string         `json:"action,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
}

// StepResult captures the outcome of a single executed step.
type StepResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"` // pending, running, passed, failed
	Output     string `json:"output"`
	DurationMs int64  `json:"durationMs"`
}

// ActionInvoker abstracts catalog action execution so pipeline has zero cyclic imports.
type ActionInvoker func(ctx context.Context, actionID string, args map[string]any) (any, error)

// Engine runs pipelines deterministically in the background, invoking shell/gate/record
// steps natively and delegating AI steps to managed agent panes in the Multiplexer.
// Strictly encapsulated: zero exported fields.
type Engine struct {
	mu      sync.Mutex
	store   *store.Store
	mux     *mux.Multiplexer
	invoker ActionInvoker
	cancels map[string]context.CancelFunc
}

// NewEngine creates a strictly encapsulated Pipeline Engine.
func NewEngine(st *store.Store, m *mux.Multiplexer, invoker ActionInvoker) *Engine {
	return &Engine{
		store:   st,
		mux:     m,
		invoker: invoker,
		cancels: make(map[string]context.CancelFunc),
	}
}

// SetInvoker sets or updates the catalog action invoker used by `record` steps.
func (e *Engine) SetInvoker(inv ActionInvoker) {
	e.mu.Lock()
	e.invoker = inv
	e.mu.Unlock()
}

// Run executes a pipeline synchronously (for CLI/MCP/tests) and persists live `run` state.
func (e *Engine) Run(ctx context.Context, pipelineID string) (domain.Record, error) {
	return e.RunForTask(ctx, pipelineID, "")
}

// RunForTask executes a reusable pipeline template against a specific task (optional).
// When taskID is supplied, the task's title, cwd, notes, and subtask tree are bound to the run.
func (e *Engine) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	pipeRec, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipelineID})
	if err != nil {
		return domain.Record{}, fmt.Errorf("load pipeline %s: %w", pipelineID, err)
	}
	steps := LoadSteps(ctx, e.store, pipeRec)
	if taskID == "" {
		taskID = pipeRec.StringProp("taskId")
	}
	cwd := pipeRec.StringProp("cwd")
	taskTitle := ""
	if taskID != "" {
		if tRec, err := e.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskTitle = tRec.Title()
			if tc := tRec.StringProp("cwd"); tc != "" {
				cwd = tc
			}
		}
	}

	logs := make([]StepResult, len(steps))
	for i, st := range steps {
		logs[i] = StepResult{ID: st.ID, Name: st.Name, Kind: st.Kind, Status: "pending"}
	}

	runProps := map[string]any{
		"pipelineId":  pipelineID,
		"taskId":      taskID,
		"status":      "running",
		"currentStep": firstStepName(steps),
		"summary":     "Running deterministic & AI steps...",
		"stepLogs":    logs,
	}
	if taskTitle != "" {
		runProps["taskTitle"] = taskTitle
	}
	runRec, err := e.store.Create(ctx, "run", "", runProps)
	if err != nil {
		return domain.Record{}, err
	}
	_, _ = e.store.Patch(ctx, pipeRec.Ref(), map[string]any{
		"status":    "running",
		"lastRunId": runRec.ID,
	})
	_, _ = e.store.Relate(ctx, runRec.Ref(), "executes", pipeRec.Ref(), nil)
	if taskID != "" {
		_, _ = e.store.Relate(ctx, runRec.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
	}

	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.cancels[runRec.ID] = cancel
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.cancels, runRec.ID)
		e.mu.Unlock()
	}()

	lastOutput := ""
	finalStatus := "passed"
	finalSummary := fmt.Sprintf("Completed all %d steps.", len(steps))

	for i, step := range steps {
		if runCtx.Err() != nil {
			finalStatus = "cancelled"
			finalSummary = "Cancelled before " + step.Name
			break
		}
		started := time.Now()
		logs[i].Status = "running"
		e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Executing "+step.Name, logs)

		out, stepErr := e.executeStep(runCtx, step, cwd, taskID, taskTitle, pipeRec.Title(), lastOutput)
		logs[i].DurationMs = time.Since(started).Milliseconds()
		logs[i].Output = truncate(out, 2000)

		if stepErr != nil {
			logs[i].Status = "failed"
			if logs[i].Output == "" {
				logs[i].Output = stepErr.Error()
			}
			finalStatus = "failed"
			finalSummary = fmt.Sprintf("Failed at %s: %v", step.Name, stepErr)
			e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
			break
		}
		logs[i].Status = "passed"
		lastOutput = out
		e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Passed "+step.Name, logs)
	}

	updatedRun, err := e.store.Patch(ctx, runRec.Ref(), map[string]any{
		"status":      finalStatus,
		"currentStep": "",
		"summary":     finalSummary,
		"stepLogs":    logs,
	})
	_, _ = e.store.Patch(ctx, pipeRec.Ref(), map[string]any{
		"status":    finalStatus,
		"lastRunId": runRec.ID,
	})
	if err != nil {
		return runRec, err
	}
	return updatedRun, nil
}

// RunAsync launches a pipeline off the UI thread and returns immediately.
func (e *Engine) RunAsync(pipelineID string) {
	e.RunAsyncForTask(pipelineID, "")
}

// RunAsyncForTask launches a reusable pipeline against a specific task off the UI thread.
func (e *Engine) RunAsyncForTask(pipelineID, taskID string) {
	go func() {
		_, _ = e.RunForTask(context.Background(), pipelineID, taskID)
	}()
}

// Cancel aborts an in-flight pipeline run by run ID.
func (e *Engine) Cancel(runID string) bool {
	e.mu.Lock()
	cancel, ok := e.cancels[runID]
	e.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

func (e *Engine) executeStep(ctx context.Context, step StepSpec, cwd, taskID, taskTitle, pipeTitle, lastOutput string) (string, error) {
	expandText := func(s string) string {
		s = strings.ReplaceAll(s, "{{lastOutput}}", lastOutput)
		s = strings.ReplaceAll(s, "{{taskId}}", taskID)
		s = strings.ReplaceAll(s, "{{taskTitle}}", taskTitle)
		s = strings.ReplaceAll(s, "{{pipelineTitle}}", pipeTitle)
		return s
	}
	switch strings.ToLower(step.Kind) {
	case "shell":
		cmd := exec.CommandContext(ctx, "sh", "-c", expandText(step.Command))
		if cwd != "" {
			cmd.Dir = cwd
		}
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		return strings.TrimSpace(buf.String()), err

	case "gate":
		want := step.Expect
		if want == "" {
			return "gate passed (no expect predicate)", nil
		}
		if !strings.Contains(strings.ToLower(lastOutput), strings.ToLower(want)) {
			return lastOutput, fmt.Errorf("gate failed: expected %q in prior output", want)
		}
		return fmt.Sprintf("gate matched %q", want), nil

	case "record":
		e.mu.Lock()
		inv := e.invoker
		e.mu.Unlock()
		if inv == nil {
			return "", fmt.Errorf("no action invoker wired for record step")
		}
		expandedArgs := make(map[string]any, len(step.Args))
		for k, v := range step.Args {
			if sv, ok := v.(string); ok {
				expandedArgs[k] = expandText(sv)
			} else {
				expandedArgs[k] = v
			}
		}
		res, err := inv(ctx, step.Action, expandedArgs)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil

	case "agent":
		harness := step.Harness
		if harness == "" {
			harness = "claude"
		}
		prompt := expandText(step.Prompt)
		if taskID != "" && e.store != nil {
			if tree, err := e.store.TaskTree(ctx, taskID); err == nil && len(tree) > 0 {
				prompt += "\n\n" + store.FormatTaskTreePrompt(tree)
			}
		}

		if e.mux == nil {
			return "agent step queued (headless): " + prompt, nil
		}
		info, err := e.mux.Spawn(mux.SpawnOptions{
			Title:         fmt.Sprintf("%s · %s", pipeTitle, step.Name),
			Harness:       harness,
			Cwd:           cwd,
			TaskID:        taskID,
			InitialPrompt: prompt,
		})
		if err != nil {
			return "", err
		}
		_, _ = e.store.Upsert(ctx, "pane", info.ID, map[string]any{
			"title":     info.Title,
			"harness":   info.Harness,
			"model":     info.Model,
			"runStatus": info.Status,
			"command":   info.Command,
			"cwd":       info.Cwd,
			"taskId":    taskID,
		})
		if taskID != "" {
			_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: info.ID}, "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		return fmt.Sprintf("dispatched %s pane %s", harness, info.ID), nil

	default:
		return "", fmt.Errorf("unknown step kind %q", step.Kind)
	}
}

func (e *Engine) persistRun(ctx context.Context, ref domain.Ref, status, curStep, summary string, logs []StepResult) {
	_, _ = e.store.Patch(ctx, ref, map[string]any{
		"status":      status,
		"currentStep": curStep,
		"summary":     summary,
		"stepLogs":    logs,
	})
}

// LoadSteps prefers first-class `kind="step"` records belonging to pipeRec (sorted by `order`),
// falling back to the embedded `steps` JSON array when no standalone step records exist.
func LoadSteps(ctx context.Context, st *store.Store, pipeRec domain.Record) []StepSpec {
	if st != nil {
		recs, err := st.List(ctx, domain.Query{
			Kind:    "step",
			Filters: map[string]string{"pipelineId": pipeRec.ID},
		})
		if err == nil && len(recs) > 0 {
			sort.SliceStable(recs, func(i, j int) bool {
				oi, oj := recs[i].IntProp("order"), recs[j].IntProp("order")
				if oi != oj {
					return oi < oj
				}
				return recs[i].ID < recs[j].ID
			})
			out := make([]StepSpec, 0, len(recs))
			for _, rec := range recs {
				name := rec.StringProp("name")
				if name == "" {
					name = rec.Title()
				}
				kind := rec.StringProp("stepKind")
				if kind == "" {
					kind = "agent"
				}
				var stepArgs map[string]any
				if rawArgs, ok := rec.Props["args"]; ok && rawArgs != nil {
					if b, err := json.Marshal(rawArgs); err == nil {
						_ = json.Unmarshal(b, &stepArgs)
					}
				}
				out = append(out, StepSpec{
					ID:      rec.ID,
					Name:    name,
					Kind:    kind,
					Command: rec.StringProp("command"),
					Expect:  rec.StringProp("expect"),
					Harness: rec.StringProp("harness"),
					Prompt:  rec.StringProp("prompt"),
					Action:  rec.StringProp("action"),
					Args:    stepArgs,
				})
			}
			return out
		}
	}
	return ParseSteps(pipeRec)
}

// ParseSteps decodes a pipeline record's `steps` property into typed StepSpecs.
func ParseSteps(rec domain.Record) []StepSpec {
	raw, ok := rec.Props["steps"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepSpec
	_ = json.Unmarshal(b, &out)
	return out
}

// ParseStepLogs decodes a run record's `stepLogs` property into StepResults.
func ParseStepLogs(rec domain.Record) []StepResult {
	raw, ok := rec.Props["stepLogs"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepResult
	_ = json.Unmarshal(b, &out)
	return out
}

func firstStepName(steps []StepSpec) string {
	if len(steps) == 0 {
		return ""
	}
	return steps[0].Name
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
