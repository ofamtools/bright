package pipeline

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"

	"bright/internal/domain"
)

// shellStep runs the command of a step and gives back all that it wrote.
func (e *Engine) shellStep(ctx context.Context, step StepSpec, cwd string, baseEnv []string) (any, string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", step.Command)
	if err := domain.CheckCwd(cwd); err != nil {
		return "", "", err
	}
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), baseEnv...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	return out, out, err
}
