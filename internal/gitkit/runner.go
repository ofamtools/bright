// Package gitkit provides a stdlib-only git CLI runner with guaranteed timeouts,
// clean environment isolation, process-group teardown, -z parsing, and a 9-method Kit.
package gitkit

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultTimeout = 30 * time.Second
	ReadTimeout    = 20 * time.Second
	WriteTimeout   = 5 * time.Minute
	DefaultGrace   = 5 * time.Second
)

// Error reports a failed git invocation with captured output and exit metadata.
type Error struct {
	Args           []string
	Stdout, Stderr []byte
	ExitCode       int
	TimedOut       bool
	Err            error
}

func (e *Error) Error() string {
	cmd := "git"
	for i := 0; i < len(e.Args); i++ {
		if e.Args[i] == "-c" || e.Args[i] == "-C" {
			i++
		} else if !strings.HasPrefix(e.Args[i], "-") {
			cmd += " " + e.Args[i]
			break
		}
	}
	if msg := strings.TrimSpace(string(e.Stderr)); msg != "" {
		return cmd + ": " + msg
	}
	if e.TimedOut {
		return fmt.Sprintf("%s: timed out: %v", cmd, e.Err)
	}
	return fmt.Sprintf("%s: %v", cmd, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Result holds captured output from a git invocation.
type Result struct {
	Stdout, Stderr []byte
	ExitCode       int
}

// Call configures one git invocation on a Runner.
type Call struct {
	Dir              string
	GlobalArgs, Args []string
	Env              []string
	Stdin            io.Reader
	Timeout, Grace   time.Duration
	OnStart          func(pid int)
}

// Option configures a Runner.
type Option func(*Runner)

func WithTimeout(d time.Duration) Option   { return func(r *Runner) { r.setTimeout(d) } }
func WithGrace(d time.Duration) Option     { return func(r *Runner) { r.setGrace(d) } }
func WithGlobalArgs(args ...string) Option { return func(r *Runner) { r.addGlobalArgs(args...) } }
func WithEnv(env ...string) Option         { return func(r *Runner) { r.addEnv(env...) } }

// Runner executes git commands with guaranteed timeouts, clean env, and process-group isolation.
type Runner struct {
	timeout, grace  time.Duration
	globalArgs, env []string
}

func (r *Runner) setTimeout(d time.Duration) { r.timeout = cmp.Or(d, r.timeout) }
func (r *Runner) setGrace(d time.Duration)   { r.grace = cmp.Or(d, r.grace) }
func (r *Runner) addGlobalArgs(args ...string) {
	r.globalArgs = append(slices.Clone(r.globalArgs), args...)
}
func (r *Runner) addEnv(env ...string) { r.env = append(slices.Clone(r.env), env...) }

// NewRunner returns a Runner with safe defaults and optional overrides.
func NewRunner(opts ...Option) *Runner {
	r := &Runner{timeout: DefaultTimeout, grace: DefaultGrace, globalArgs: []string{"-c", "core.fsmonitor=false"}}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// CleanEnv strips repo-redirecting, tracing, prompt, and locale vars (GIT_DIR, GIT_WORK_TREE,
// GIT_INDEX_FILE, GIT_COMMON_DIR, GIT_OBJECT_DIRECTORY, etc.) and sets GIT_TERMINAL_PROMPT=0,
// GIT_OPTIONAL_LOCKS=0, LC_ALL=C, plus explicit extra overrides.
func CleanEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if key == "LC_ALL" || key == "LANG" || key == "SSH_ASKPASS" || key == "SSH_ASKPASS_REQUIRE" {
			continue
		}
		if strings.HasPrefix(key, "GIT_") && !strings.HasPrefix(key, "GIT_CONFIG") &&
			key != "GIT_EXEC_PATH" && !strings.HasPrefix(key, "GIT_SSH") &&
			!strings.HasPrefix(key, "GIT_AUTHOR_") && !strings.HasPrefix(key, "GIT_COMMITTER_") {
			continue
		}
		env = append(env, kv)
	}
	return mergeEnv(mergeEnv(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"), extra...)
}

func mergeEnv(base []string, overrides ...string) []string {
	if len(overrides) == 0 {
		return base
	}
	out := slices.Clone(base)
	for _, kv := range overrides {
		if key, _, ok := strings.Cut(kv, "="); ok && key != "" {
			prefix := key + "="
			if idx := slices.IndexFunc(out, func(e string) bool { return strings.HasPrefix(e, prefix) }); idx >= 0 {
				out[idx] = kv
			} else {
				out = append(out, kv)
			}
		}
	}
	return out
}

// Run executes git in dir with the Runner's defaults.
func (r *Runner) Run(ctx context.Context, dir string, args ...string) (Result, error) {
	return r.Exec(ctx, Call{Dir: dir, Args: args})
}

// Exec executes one configured git Call.
func (r *Runner) Exec(ctx context.Context, c Call) (Result, error) {
	ctx = cmp.Or(ctx, context.Background())
	runCtx, cancel := context.WithTimeout(ctx, cmp.Or(c.Timeout, r.timeout, DefaultTimeout))
	defer cancel()
	cmd := r.command(runCtx, c)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := startCmd(cmd, c.OnStart); err != nil {
		ge := buildError(ctx, runCtx, cmd, c.Args, nil, nil, err)
		return Result{ExitCode: ge.ExitCode}, ge
	}
	if err := finishCmd(runCtx, cmd); err != nil {
		ge := buildError(ctx, runCtx, cmd, c.Args, stdout.Bytes(), stderr.Bytes(), err)
		return Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: ge.ExitCode}, ge
	}
	return Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, nil
}

// ReadLimit streams git stdout up to limit bytes, canceling the process group if exceeded.
func (r *Runner) ReadLimit(ctx context.Context, c Call, limit int64) (out []byte, cut bool, err error) {
	ctx = cmp.Or(ctx, context.Background())
	runCtx, cancel := context.WithTimeout(ctx, cmp.Or(c.Timeout, r.timeout, DefaultTimeout))
	defer cancel()
	cmd := r.command(runCtx, c)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := startCmd(cmd, c.OnStart); err != nil {
		return nil, false, err
	}
	out, readErr := io.ReadAll(io.LimitReader(pipe, limit+1))
	if int64(len(out)) > limit {
		cancel()
		_ = cmd.Wait()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return out[:limit], true, nil
	}
	if waitErr := finishCmd(runCtx, cmd); waitErr != nil {
		return nil, false, buildError(ctx, runCtx, cmd, c.Args, out, stderr.Bytes(), waitErr)
	}
	return out, false, readErr
}

func (r *Runner) command(ctx context.Context, c Call) *exec.Cmd {
	full := make([]string, 0, 2+len(r.globalArgs)+len(c.GlobalArgs)+len(c.Args))
	if c.Dir != "" {
		full = append(full, "-C", c.Dir)
	}
	full = append(append(append(full, r.globalArgs...), c.GlobalArgs...), c.Args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env, cmd.Stdin = mergeEnv(CleanEnv(r.env...), c.Env...), c.Stdin
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = cmp.Or(c.Grace, r.grace, DefaultGrace)
	return cmd
}

func startCmd(cmd *exec.Cmd, onStart func(pid int)) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if onStart != nil && cmd.Process != nil {
		onStart(cmd.Process.Pid)
	}
	return nil
}

func finishCmd(ctx context.Context, cmd *exec.Cmd) error {
	err := cmd.Wait()
	if (err != nil || ctx.Err() != nil) && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return nil
	}
	return err
}

func buildError(parent, runCtx context.Context, cmd *exec.Cmd, args []string, stdout, stderr []byte, err error) *Error {
	code := -1
	if cmd != nil && cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded) && parent.Err() == nil
	if runCtx.Err() != nil {
		err = runCtx.Err()
	}
	return &Error{Args: slices.Clone(args), Stdout: stdout, Stderr: stderr, ExitCode: code, TimedOut: timedOut, Err: err}
}
