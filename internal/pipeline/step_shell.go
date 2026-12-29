package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// shellStep runs the command of a step and gives back all that it wrote. While it runs, the last
// lines of that are on the run.
func (e *Engine) shellStep(ctx context.Context, step StepSpec, cwd string, baseEnv []string, waited *time.Duration, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	tell := func(tail string) { onProgress("", "", "", "Executing "+step.Name, tail) }
	out, wait, err := runCommandTimed(ctx, e.store.MayStart, step, cwd, baseEnv, tell)
	if waited != nil {
		*waited = wait
	}
	// 75 says that it could not do its work, as on a full disk. That is no answer: the run ends.
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 75 {
		return nil, out, fmt.Errorf("%s: %w", lastNonEmptyLines(out, 1), err)
	}
	return out, out, err
}
