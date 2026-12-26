package pipeline

import (
	"context"
	"fmt"
)

// shellStep runs the command of a step and gives back all that it wrote. While it runs, the last
// lines of that are on the run.
func (e *Engine) shellStep(ctx context.Context, step StepSpec, cwd string, baseEnv []string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	out, err := runCommand(ctx, e.store.MayStart, step, cwd, baseEnv, func(tail string) {
		onProgress("", "", "", fmt.Sprintf("Executing %s", step.Name), tail)
	})
	return out, out, err
}
