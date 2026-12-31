package pipeline

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// recordStep calls one action of Mabuchii.
func (e *Engine) recordStep(ctx context.Context, step StepSpec, m RunManifest) (any, string, error) {
	e.mu.Lock()
	inv := e.invoker
	e.mu.Unlock()
	if inv == nil {
		return nil, "", fmt.Errorf("no action invoker wired for record step")
	}
	expandedArgs := cloneScopeArgs(step.Args)
	// Automatically supply runId (and cwd when in a registered worktree) to actions that accept them.
	if _, hasRun := expandedArgs["runId"]; !hasRun && (strings.HasPrefix(step.Action, "pr.") || strings.HasPrefix(step.Action, "worktree.") || strings.HasPrefix(step.Action, "branch.") || strings.HasPrefix(step.Action, "pipeline.")) {
		expandedArgs["runId"] = m.RunID
	}
	if _, hasCwd := expandedArgs["cwd"]; !hasCwd && m.WorktreePath != "" && step.Action == "pr.create" {
		expandedArgs["cwd"] = m.WorktreePath
	}
	res, err := inv(domain.WithOrigin(inRun(ctx, m.RunID), "Pipeline"), step.Action, expandedArgs)
	if err != nil {
		if res == nil && !domain.IsOffLimits(err) {
			res = err.Error()
		}
		return res, stringifyStepData(res), err
	}
	return res, stringifyStepData(res), nil
}
