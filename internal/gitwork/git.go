// Package gitwork does what git does the same way every time: it says which branches clash, puts
// branches together, brings one into another, finds the next number, pushes all or nothing, and
// finds the branch that breaks a command. It never forces a push over somebody's commits, and it
// never writes over something in a folder that is not committed.
package gitwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	gitLimit = 5 * time.Minute // for one git command; a large checkout or push takes long
	// stopGrace is how long a program has to clean up when it is to stop.
	stopGrace = 5 * time.Second
	// noHooks is for folders that are Bright's own: how they come to be does not depend on what a
	// branch brings along.
	noHooks = "core.hooksPath=/dev/null"
	remote  = "origin"
)

// Repo is a git repo, seen from one folder in it.
type Repo struct {
	dir string
	key string // the file with the key for the remote; without it the login of the user counts
	out io.Writer
	// main is the main branch as the user set it, without the remote. Without it git says which.
	main string
	kept string // where copies go of what git ignores
	// limit is for one git command.
	limit time.Duration
	gate  Gate
	index string // the file that git takes as the index, when it is not the one of the folder
}

// Gate says whether a command may start on this machine.
type Gate func(ctx context.Context, command string) error

func (g Gate) mayStart(ctx context.Context, command string) error {
	if g == nil {
		return errors.New("nothing was started: nobody asked whether this command is off limits")
	}
	return g(ctx, command)
}

// AskFirst sets who is asked before a command of somebody else starts. Without it none does.
func (r *Repo) AskFirst(gate Gate) { r.gate = gate }

// In is the repo that a folder is in. pushKey may be empty.
func In(dir, pushKey string) *Repo {
	return &Repo{dir: dir, key: pushKey, out: io.Discard, limit: gitLimit}
}

// MainIs says which branch is the main one of this repo.
func (r *Repo) MainIs(name string) { r.main = name }

// KeepIn says where a copy goes of what git ignores, before a folder with it is removed.
func (r *Repo) KeepIn(folder string) { r.kept = folder }

func (r *Repo) keeps() string { return r.kept }

// at is the same repo from another folder.
func (r *Repo) at(dir string) *Repo {
	return &Repo{dir: dir, key: r.key, out: r.out, main: r.main, kept: r.kept, gate: r.gate, limit: r.limit}
}

// gitError is a git command that failed, with the reason that git gave.
type gitError struct {
	what string
	code int
	text string
	err  error
}

func (e *gitError) Error() string {
	if e.text == "" {
		return fmt.Sprintf("git %s: %v", e.what, e.err)
	}
	return fmt.Sprintf("git %s: %s", e.what, e.text)
}

func (e *gitError) Unwrap() error { return e.err }

func (e *gitError) exit() int { return e.code }

func exitCode(err error) int {
	if e := (*gitError)(nil); errors.As(err, &e) {
		return e.exit()
	}
	return -1
}

var urlLogin = regexp.MustCompile(`://[^/@\s]+@`)

// call is how a git command runs, when it is not the normal way.
type call struct {
	env        []string
	stdin      string
	attributes string // the commit that these come from, and from nowhere else
}

func (r *Repo) git(ctx context.Context, args ...string) (string, error) {
	return r.run(ctx, call{}, args...)
}

func (r *Repo) ok(ctx context.Context, args ...string) bool {
	_, err := r.git(ctx, args...)
	return err == nil
}

func (r *Repo) run(ctx context.Context, c call, args ...string) (string, error) {
	whole := ctx
	ctx, cancel := context.WithTimeout(ctx, r.limit)
	defer cancel()
	global := []string{"-C", r.dir, "-c", "core.fsmonitor=false"}
	if c.attributes != "" {
		global = append(global, "-c", "core.attributesFile=/dev/null", "--attr-source="+c.attributes)
	}
	cmd := exec.CommandContext(ctx, "git", append(global, args...)...)
	cmd.Env = append(gitEnv(), c.env...)
	if r.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+r.index)
	}
	cmd.Stdin = strings.NewReader(c.stdin)
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := runGroup(cmd)
	if err == nil {
		return strings.TrimSuffix(out.String(), "\n"), nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	for args[0] == "-c" && len(args) > 2 {
		args = args[2:]
	}
	text := strings.TrimSpace(problem.String())
	if text == "" {
		text = strings.TrimSpace(out.String()) // of a merge or a hook
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && whole.Err() == nil {
		text = strings.TrimSpace(fmt.Sprintf("it took longer than %v and was stopped. %s", r.limit, text))
	}
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return out.String(), &gitError{what: args[0], code: code, text: urlLogin.ReplaceAllString(text, "://"), err: err}
}

// gitEnv leaves out what would send git to another repo, and every question that nobody would see.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		keep := slices.ContainsFunc([]string{"GIT_CONFIG", "GIT_EXEC_PATH", "GIT_SSH", "GIT_AUTHOR_", "GIT_COMMITTER_"}, func(start string) bool {
			return strings.HasPrefix(kv, start)
		})
		if strings.HasPrefix(kv, "GIT_") && !keep {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_MERGE_AUTOEDIT=no")
}

// runGroup runs a command with all that it starts as one group without a terminal, and leaves
// nothing of that group behind, also when it is stopped.
func runGroup(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = stopGrace
	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // it ended well, and only something that it started had its output open
	}
	return err
}

// top is the folder of the checkout, and admin what git knows of this checkout alone.
func (r *Repo) top(ctx context.Context) (top, admin string, err error) {
	if top, err = r.git(ctx, "rev-parse", "--path-format=absolute", "--show-toplevel"); err != nil {
		return "", "", err
	}
	admin, err = r.git(ctx, "rev-parse", "--absolute-git-dir")
	return top, admin, err
}

// common is the .git folder that all checkouts share.
func (r *Repo) common(ctx context.Context) (string, error) {
	return r.git(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// Head is the commit that the folder is at.
func (r *Repo) Head(ctx context.Context) (string, error) {
	return r.git(ctx, "rev-parse", "--verify", "HEAD^{commit}")
}

// GoesOutWith reports whether a commit is in the one that is to go out, and not yet in the main branch as
// it was last seen.
func (r *Repo) GoesOutWith(ctx context.Context, commit, out string) bool {
	if commit == "" || !r.contains(ctx, commit, out) {
		return false
	}
	name, err := r.mainBranch(ctx)
	if err != nil {
		return true
	}
	main, err := r.find(ctx, name)
	return err != nil || !r.contains(ctx, commit, main.commit)
}

func (r *Repo) contains(ctx context.Context, commit, in string) bool {
	return r.ok(ctx, "merge-base", "--is-ancestor", commit, in)
}

// open is what is not committed in the folder, new files too.
func (r *Repo) open(ctx context.Context) ([]string, error) { return r.status(ctx, "all") }

// changed is the same without new files.
func (r *Repo) changed(ctx context.Context) ([]string, error) { return r.status(ctx, "no") }

func (r *Repo) status(ctx context.Context, untracked string) ([]string, error) {
	out, err := r.git(ctx, "status", "--porcelain", "-z", "--no-renames", "--untracked-files="+untracked)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range nulList(out) {
		if len(line) > 3 {
			files = append(files, line[3:])
		}
	}
	return files, nil
}

func nulList(out string) []string {
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(s string) bool { return s == "" })
}

func short(commit string) string { return commit[:min(len(commit), 10)] }

func some(names []string) string {
	if len(names) > 5 {
		return strings.Join(names[:5], ", ") + fmt.Sprintf(" and %d more", len(names)-5)
	}
	return strings.Join(names, ", ")
}
