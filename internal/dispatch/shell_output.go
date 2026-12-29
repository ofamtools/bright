package dispatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	// SettingInputCommandTimeout is how long a command may take whose output goes into a text field.
	SettingInputCommandTimeout = "ui.input_command_timeout_sec"
	// DefaultInputCommandTimeout is in seconds.
	DefaultInputCommandTimeout = 20

	maxShellOutput = 256 << 10
)

// ShellOutput is what a command wrote. Cut is set when it wrote more than is kept.
type ShellOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	ExitCode int    `json:"exitCode"`
	Cut      bool   `json:"cut,omitempty"`
}

// firstBytes keeps the first bytes that are written to it, and takes all of them so that the
// program goes on.
type firstBytes struct {
	kept bytes.Buffer
	cut  bool
}

func (f *firstBytes) Write(p []byte) (int, error) {
	room := maxShellOutput - f.kept.Len()
	if len(p) > room {
		f.cut = true
		f.kept.Write(p[:room])
	} else {
		f.kept.Write(p)
	}
	return len(p), nil
}

// wasCut reports whether more was written than is kept.
func (f *firstBytes) wasCut() bool { return f.cut }

func (f *firstBytes) text() string { return strings.ToValidUTF8(f.kept.String(), "") }

// dispatchShellOutput runs a command and gives back what it wrote. It keeps nothing: no pane
// and no document. The result has the output also when the command failed.
func (d *Dispatcher) dispatchShellOutput(ctx context.Context, args map[string]any) (Result, error) {
	command := strings.TrimSpace(strArg(args, "command"))
	if command == "" {
		return Result{}, errors.New("shell.output needs a command")
	}
	seconds := intArg(args, "timeoutSeconds")
	if seconds <= 0 {
		seconds = DefaultInputCommandTimeout
	}
	cwd, _ := ResolveContextualCWD(ctx, d.store, d.mux, strArg(args, "cwd"), strArg(args, "paneId"), strArg(args, "taskId"), strArg(args, "projectId"))
	limited, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	out, err := runForOutput(limited, cwd, command)
	if errors.Is(limited.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("the command took longer than %d seconds and was stopped", seconds)
	}
	return Result{ActionID: "shell.output", Message: strings.TrimRight(out.Stdout, "\n"), Data: out}, err
}

func runForOutput(ctx context.Context, cwd, command string) (ShellOutput, error) {
	out := ShellOutput{Cwd: cwd}
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		out.Stdout = "[BRIGHT_NO_EXEC=1] skipped execution of: " + command
		return out, nil
	}
	if cwd != "" {
		if err := domain.CheckCwd(cwd); err != nil {
			return out, err
		}
	}
	if err := mayStart(ctx, domain.ProgramStart{Text: command}); err != nil {
		return out, err
	}
	var stdout, stderr firstBytes
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = cwd, &stdout, &stderr
	// What the command started ends with it, also when it took too long.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	out.Stdout, out.Stderr, out.Cut = stdout.text(), stderr.text(), stdout.wasCut()
	if cmd.ProcessState != nil {
		out.ExitCode = cmd.ProcessState.ExitCode()
	}
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		why := strings.TrimSpace(out.Stderr)
		if at := strings.LastIndexByte(why, '\n'); at >= 0 {
			why = why[at+1:]
		}
		err = fmt.Errorf("the command ended with exit code %d", out.ExitCode)
		if why != "" {
			err = fmt.Errorf("%w: %s", err, why)
		}
	}
	return out, err
}
