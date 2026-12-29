package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// defaultExtensionExecRunner really runs the program or the command of an extension.
func defaultExtensionExecRunner(ctx context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		target := cmp.Or(req.Command, strings.TrimSpace(req.Binary+" "+strings.Join(req.Args, " ")))
		return ExtensionExecResult{
			Stdout:   "[BRIGHT_NO_EXEC=1] skipped execution of: " + target,
			ExitCode: 0,
		}, nil
	}
	if req.Cwd != "" {
		if err := domain.CheckCwd(req.Cwd); err != nil {
			return ExtensionExecResult{ExitCode: -1}, err
		}
	}

	if err := mayStart(ctx, domain.ProgramStart{Binary: req.Binary, Args: req.Args, Text: req.Command}); err != nil {
		return ExtensionExecResult{ExitCode: -1}, err
	}

	var cmd *exec.Cmd
	switch {
	case strings.TrimSpace(req.Binary) != "":
		cmd = exec.CommandContext(ctx, req.Binary, req.Args...)
	case strings.TrimSpace(req.Command) != "":
		cmd = exec.CommandContext(ctx, "sh", "-c", req.Command)
	default:
		return ExtensionExecResult{ExitCode: -1}, errors.New("extension exec request requires binary or command")
	}

	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	}
	if req.Stdin != "" {
		cmd.Stdin = strings.NewReader(req.Stdin)
	}
	if len(req.Env) > 0 {
		env := append([]string(nil), os.Environ()...)
		for k, v := range req.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)
	if err == nil {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: 0,
			Duration: dur,
		}, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: 124,
			Duration: dur,
		}, fmt.Errorf("extension command timed out: %w", ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: exitErr.ExitCode(),
			Duration: dur,
		}, nil
	}
	return ExtensionExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: -1,
		Duration: dur,
	}, err
}
