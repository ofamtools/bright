package gitwork

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// outputKept is how much of the end of each failed try is kept.
const outputKept = 20_000

// TryLimit is how long one try may take when nobody says it.
const TryLimit = 30 * time.Minute

// outcome is what one try says. One that took too long says nothing about a branch.
type outcome int

const (
	passed outcome = iota
	failed
	tooLong
)

func (o outcome) String() string { return [...]string{"passed", "failed", "took too long"}[o] }

// Try is one time that the command ran.
type Try struct {
	What    string `json:"what"`
	OK      bool   `json:"ok"`
	Result  string `json:"result"`
	Seconds int    `json:"seconds"`
}

// Broken is what came of trying a command with branches.
type Broken struct {
	Breaking []string `json:"breaking"`
	OnTop    string   `json:"onTop"` // the first line of the commit on top, when it is the one that breaks it
	Output   string   `json:"output"`
	Tries    []Try    `json:"tries"`
	FailsOn  Place    `json:"failsOn"` // the base, when the command fails there without any branch
}

// Place is a branch and the commit that it had.
type Place struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

// trial tries a command with some of the branches on the base, each time in a new folder.
type trial struct {
	repo    *Repo
	bench   *bench
	base    point
	list    []point
	top     *point // goes on all of them together
	command string
	gate    Gate
	dir     string // holds the folders
	out     io.Writer
	limit   time.Duration // of each try
	known   map[string]outcome
	open    []string // the tries that took too long
	got     Broken
}

// ShowOutput sends what a command writes there too, while it runs.
func (r *Repo) ShowOutput(to io.Writer) { r.out = to }

// FindBreaking finds the branch with which a command fails: first none of them, then each one
// alone, then all, then all without one. When all pass, there is none, and what failed before was
// an accident. An error says that no single branch is to blame; the tries are given back with it.
//
// onTop, if any, is a commit that was made on all of them together and that no branch has. It is
// tried last, on all of them, when they pass without it. When that fails, no branch is to blame.
//
// The command gets MERGED_FOLDER, where it runs, and BASE_FOLDER, which has the base alone: a
// script that judges the branches is taken from there. It gets no value of Bright. A try that
// takes longer than limit is stopped, and no branch is blamed for it.
func (r *Repo) FindBreaking(ctx context.Context, base string, branches []string, onTop, command string, limit time.Duration) (Broken, error) {
	none := Broken{Breaking: []string{}, Tries: []Try{}}
	if strings.TrimSpace(command) == "" {
		return none, errors.New("say which command to try")
	}
	list, err := r.findAll(ctx, branches)
	if err != nil {
		return none, err
	}
	top, err := r.onTop(ctx, onTop)
	if err != nil {
		return none, err
	}
	on, err := r.base(ctx, base)
	if err != nil {
		return none, err
	}
	if limit <= 0 {
		limit = TryLimit
	}
	b, err := r.bench(ctx, on.commit, true)
	if err != nil {
		return none, err
	}
	defer b.close()
	dir, err := os.MkdirTemp("", "bright-try-")
	if err != nil {
		return none, err
	}
	t := &trial{repo: r, bench: b, base: on, list: list, top: top, command: command, gate: r.gate, dir: dir, out: r.out, limit: limit, known: map[string]outcome{}, got: none}
	defer t.clean(context.WithoutCancel(ctx))
	if err := t.addFolder(ctx, t.baseFolder(), on.commit); err != nil {
		return none, err
	}
	err = t.search(ctx)
	return t.result(), err
}

// onTop is the commit, named by its first line, or nil when none is asked for.
func (r *Repo) onTop(ctx context.Context, name string) (*point, error) {
	if name == "" {
		return nil, nil
	}
	p, err := r.find(ctx, name)
	if err != nil {
		return nil, err
	}
	p.name, err = r.git(ctx, "log", "-1", "--format=%s", p.commit)
	return &p, err
}

func (t *trial) result() Broken { return t.got }

func (t *trial) baseFolder() string { return filepath.Join(t.dir, "base") }

func (t *trial) blame(name string) { t.got.Breaking = append(t.got.Breaking, name) }

func (t *trial) search(ctx context.Context) error {
	got, err := t.try(ctx, "only "+t.base.name, nil)
	switch {
	case err != nil:
		return err
	case got == tooLong:
		return t.undecided()
	case got == failed:
		t.got.FailsOn = Place{Name: t.base.name, Commit: t.base.commit}
		return fmt.Errorf("it fails on %s too, so no branch is to blame", t.base.name)
	}
	var all []int
	for i, b := range t.list {
		if got, err = t.try(ctx, "with "+b.name, []int{i}); err != nil {
			return err
		}
		if got == failed {
			t.blame(b.name)
		}
		all = append(all, i)
	}
	if len(t.result().Breaking) > 0 {
		return nil
	}
	if got, err = t.try(ctx, "with all of them", all); err != nil {
		return err
	}
	if got == passed && t.top != nil {
		t.list = append(t.list, *t.top)
		if got, err = t.try(ctx, fmt.Sprintf("with all of them and %q", t.top.name), append(slices.Clone(all), len(all))); err != nil {
			return err
		}
		if got == failed {
			t.got.OnTop = t.top.name
			return nil
		}
	}
	if got != failed {
		return t.undecided()
	}
	for i := len(all) - 1; i >= 0; i-- { // who came last waits
		name := t.list[i].name
		if got, err = t.try(ctx, "without "+name, slices.Delete(slices.Clone(all), i, i+1)); err != nil {
			return err
		}
		if got == passed {
			t.blame(name)
			return nil
		}
	}
	if err := t.undecided(); err != nil {
		return err
	}
	return errors.New("each branch passes alone, all of them together fail, and leaving out one does not help")
}

// undecided is an error when a try took too long: then nobody can say that no branch is to blame.
func (t *trial) undecided() error {
	if len(t.open) == 0 {
		return nil
	}
	return fmt.Errorf("no branch can be blamed: the try %s took too long, more than %s", strings.Join(t.open, ", "), t.limit)
}

// try runs the command once with these branches. The same ones are not tried twice.
func (t *trial) try(ctx context.Context, what string, with []int) (outcome, error) {
	key := fmt.Sprint(with)
	if got, done := t.known[key]; done {
		return got, nil
	}
	folder, commit := t.baseFolder(), t.base.commit
	if len(with) > 0 {
		folder = filepath.Join(t.dir, fmt.Sprintf("try-%d", len(t.got.Tries)))
		for _, i := range with {
			next, k, err := t.bench.join(ctx, commit, t.list[i])
			if err != nil {
				return failed, err
			}
			if k != nil {
				return failed, fmt.Errorf("%s clashes with those before it, so it cannot be tried: %s", t.list[i].name, k.text())
			}
			commit = next
		}
		if err := t.addFolder(ctx, folder, commit); err != nil {
			return failed, err
		}
		defer t.removeFolder(context.WithoutCancel(ctx), folder)
	}
	begun := time.Now()
	limited, cancel := context.WithTimeout(ctx, t.limit)
	defer cancel()
	out, err := t.runIn(limited, folder)
	if ctx.Err() != nil { // it was stopped, and that is no word against a branch
		return failed, ctx.Err()
	}
	got := passed
	switch e := (*exec.ExitError)(nil); {
	case err == nil:
	case limited.Err() != nil:
		got, t.open = tooLong, append(t.open, what)
	case errors.As(err, &e):
		got = failed
	default:
		return failed, err
	}
	one := Try{What: what, OK: got == passed, Result: got.String(), Seconds: int(time.Since(begun).Round(time.Second).Seconds())}
	if got != passed {
		t.got.Output = strings.TrimSpace(t.got.Output + "\n\n== " + what + "\n" + out)
	}
	t.got.Tries, t.known[key] = append(t.got.Tries, one), got
	return got, nil
}

func (t *trial) runIn(ctx context.Context, folder string) (string, error) {
	if err := t.gate.mayStart(ctx, t.command); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", t.command)
	cmd.Dir = folder
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "BRIGHT_") && !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "PWD="+folder, "MERGED_FOLDER="+folder, "BASE_FOLDER="+t.baseFolder())
	end := &tail{}
	to := io.MultiWriter(end, t.out)
	cmd.Stdout, cmd.Stderr = to, to
	err := runGroup(cmd)
	return end.text(), err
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
		return nil
	}
	return err
}

func (t *trial) addFolder(ctx context.Context, folder, commit string) error {
	_, err := t.repo.git(ctx, "-c", noHooks, "worktree", "add", "--quiet", "--detach", "--", folder, commit)
	return err
}

// removeFolder is for the folders of this trial only, which hold nothing of anybody. One that
// cannot be removed is in the folder for temporary files.
func (t *trial) removeFolder(ctx context.Context, folder string) {
	_, _ = t.repo.git(ctx, "worktree", "remove", "--force", "--force", "--", folder)
}

func (t *trial) clean(ctx context.Context) {
	folders, _ := os.ReadDir(t.dir)
	for _, f := range folders {
		t.removeFolder(ctx, filepath.Join(t.dir, f.Name()))
	}
	_ = os.RemoveAll(t.dir)
}

// tail keeps the end of what is written.
type tail struct{ kept []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.kept = append(t.kept, p...)
	if len(t.kept) > 2*outputKept {
		t.kept = slices.Clone(t.kept[len(t.kept)-outputKept:])
	}
	return len(p), nil
}

func (t *tail) text() string {
	return strings.TrimSpace(strings.ToValidUTF8(string(t.kept[max(0, len(t.kept)-outputKept):]), ""))
}
