// Package tailorruns implements tailored run.* and step.* catalog actions.
package tailorruns

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

// ActionIDs returns every catalog action ID handled by tailorruns.
func ActionIDs() []string {
	return []string{"run.open_folder", "run.retry_failed", "step.try_alone"}
}

// Run executes one tailored run.* or step.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "run.open_folder":
		return runOpenFolder(ctx, env, args)
	case "run.retry_failed":
		return runRetryFailed(ctx, env, args)
	case "step.try_alone":
		return runStepTryAlone(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown run/step tailor action %q", actionID)
	}
}

func runOpenFolder(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("run.open_folder", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	runRec, err := env.Store.Get(ctx, domain.Ref{Kind: "run", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	folder := cmp.Or(
		domain.ResolveCwd(runRec.StringProp("artifactsDir")),
		domain.ResolveCwd(runRec.StringProp("worktreePath")),
	)
	if folder == "" {
		if mp := domain.ResolveCwd(runRec.StringProp("manifestPath")); mp != "" {
			folder = filepath.Dir(mp)
		}
	}
	if folder == "" {
		return tailorkit.Outcome{}, fmt.Errorf("run %s has no artifactsDir, worktreePath, or manifestPath", id)
	}
	if env.OpenExternal != nil {
		env.OpenExternal(folder)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened run folder %s", domain.ShortCwd(folder)),
		Done:    map[string]any{"runId": id, "folder": folder},
	}, nil
}

func runStepSlice(ctx context.Context, env tailorkit.Env, callerID string, steps []pipeline.StepSpec, cwd, taskID string, extraArgs map[string]any) (pipeline.SequenceResult, error) {
	scope := pipeline.Scope{Args: extraArgs}
	if taskID != "" {
		if tk, err := env.Store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			scope.Task = tk
			scope.Record = tk
			if cwd == "" {
				cwd = tk.StringProp("cwd")
			}
		}
	}
	invoker := func(stepCtx context.Context, subAction string, stepArgs map[string]any) (any, error) {
		res, err := env.Execute(stepCtx, subAction, stepArgs)
		if err != nil {
			return nil, err
		}
		if res.Data != nil {
			return res.Data, nil
		}
		return res.Done, nil
	}
	return pipeline.RunSequence(ctx, steps, pipeline.SequenceOptions{
		CallerID: callerID,
		Scope:    scope,
		Cwd:      cwd,
		MayStart: env.Store.MayStart,
		Invoker:  invoker,
		ExecStep: func(stepCtx context.Context, _ int, step pipeline.StepSpec, sc pipeline.Scope) (any, string, error) {
			if strings.EqualFold(step.Kind, "agent") {
				spawnArgs := map[string]any{"title": cmp.Or(step.Name, step.ID), "prompt": step.Prompt}
				for _, kv := range [][2]string{{"harness", step.Harness}, {"cwd", cwd}, {"taskId", taskID}} {
					if kv[1] != "" {
						spawnArgs[kv[0]] = kv[1]
					}
				}
				res, err := env.Execute(stepCtx, "pane.spawn", spawnArgs)
				return res.Done, res.Message, err
			}
			subRes, err := pipeline.RunSequence(stepCtx, []pipeline.StepSpec{step}, pipeline.SequenceOptions{
				Scope: sc, Cwd: cwd, MayStart: env.Store.MayStart, Invoker: invoker,
			})
			return subRes.Last, subRes.Output, err
		},
	})
}

func runRetryFailed(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("run.retry_failed", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	runRec, err := env.Store.Get(ctx, domain.Ref{Kind: "run", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pipeID := strings.TrimSpace(runRec.StringProp("pipelineId"))
	if pipeID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("run %s has no pipelineId", id)
	}
	pipeRec, err := env.Store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	steps := pipeline.LoadSteps(ctx, env.Store, pipeRec)
	if len(steps) == 0 {
		return tailorkit.Outcome{}, fmt.Errorf("pipeline %s has no steps", pipeID)
	}
	startIdx := 0
	if fromStep := tailorkit.StrArg(args, "fromStep"); fromStep != "" {
		for i, st := range steps {
			if st.ID == fromStep || strings.EqualFold(st.Name, fromStep) {
				startIdx = i
				break
			}
		}
	} else {
		for i, lg := range pipeline.ParseStepLogs(runRec) {
			if lg.Status == "failed" || lg.Status == "error" || lg.Status == "cancelled" {
				if i < len(steps) {
					startIdx = i
				}
				break
			}
		}
	}
	cwd := domain.ResolveCwd(runRec.StringProp("worktreePath"))
	taskID := strings.TrimSpace(runRec.StringProp("taskId"))
	seqRes, seqErr := runStepSlice(ctx, env, "run.retry_failed", steps[startIdx:], cwd, taskID, map[string]any{"retryOfRunId": id})
	if seqErr != nil {
		return tailorkit.Outcome{Data: seqRes}, seqErr
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Retried %s from step %d (%s): %d step(s) %s", runRec.Title(), startIdx+1, cmp.Or(steps[startIdx].Name, steps[startIdx].ID), len(seqRes.Steps), seqRes.Status),
		Done:    map[string]any{"runId": id, "pipelineId": pipeID, "startStep": startIdx + 1, "result": seqRes},
	}, nil
}

func runStepTryAlone(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("step.try_alone", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	stepRec, err := env.Store.Get(ctx, domain.Ref{Kind: "step", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	specs := pipeline.StepSpecs([]domain.Record{stepRec})
	if len(specs) == 0 {
		return tailorkit.Outcome{}, fmt.Errorf("step %s could not be decoded", id)
	}
	seqRes, err := runStepSlice(ctx, env, "step.try_alone", specs, domain.ResolveCwd(tailorkit.StrArg(args, "cwd")), tailorkit.StrArg(args, "taskId"), tailorkit.JSONMapArg(args, "args"))
	if err != nil {
		return tailorkit.Outcome{Data: seqRes}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Step %s (%s): %s", specs[0].Name, specs[0].Kind, seqRes.Status),
		Done:    seqRes,
		Data:    seqRes,
	}, nil
}
