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
	"time"
)

// outputKept is how much of the end of each failed try is kept.
const outputKept = 20_000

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
	Output   string   `json:"output"`
	Tries    []Try    `json:"tries"`
}

// trial tries a command with some of the branches on the base, each time in a new folder.
type trial struct {
	repo    *Repo
	base    point
	list    []point
	command string
	dir     string // holds the folders
	out     io.Writer
	known   map[string]bool
	got     Broken
}

// ShowOutput sends what a command writes there too, while it runs.
func (r *Repo) ShowOutput(to io.Writer) { r.out = to }

// FindBreaking finds the branch with which a command fails: first none of them, then each one
// alone, then all, then all without one. When all pass, there is none, and what failed before was
// an accident. An error says that no single branch is to blame; the tries are given back with it.
//
// The command gets MERGED_FOLDER, where it runs, and BASE_FOLDER, which has the base alone: a
// script that judges the branches is taken from there. It gets no value of Bright.
func (r *Repo) FindBreaking(ctx context.Context, base string, branches []string, command string) (Broken, error) {
	none := Broken{Breaking: []string{}, Tries: []Try{}}
	if strings.TrimSpace(command) == "" {
		return none, errors.New("say which command to try")
	}
	list, err := r.findAll(ctx, branches)
	if err != nil {
		return none, err
	}
	on, err := r.base(ctx, base)
	if err != nil {
		return none, err
	}
	dir, err := os.MkdirTemp("", "bright-try-")
	if err != nil {
		return none, err
	}
	t := &trial{repo: r, base: on, list: list, command: command, dir: dir, out: r.out, known: map[string]bool{}, got: none}
	defer t.clean(context.WithoutCancel(ctx))
	if err := t.addFolder(ctx, t.baseFolder(), on.commit); err != nil {
		return none, err
	}
	err = t.search(ctx)
	return t.result(), err
}

func (t *trial) result() Broken { return t.got }

func (t *trial) baseFolder() string { return filepath.Join(t.dir, "base") }

func (t *trial) blame(name string) { t.got.Breaking = append(t.got.Breaking, name) }

func (t *trial) search(ctx context.Context) error {
	ok, err := t.try(ctx, "only "+t.base.name, nil)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("it fails on %s too, so no branch is to blame", t.base.name)
	}
	var all []int
	for i, b := range t.list {
		if ok, err = t.try(ctx, "with "+b.name, []int{i}); err != nil {
			return err
		}
		if !ok {
			t.blame(b.name)
		}
		all = append(all, i)
	}
	if len(t.result().Breaking) > 0 {
		return nil
	}
	if ok, err = t.try(ctx, "with all of them", all); ok || err != nil {
		return err
	}
	for i := len(all) - 1; i >= 0; i-- { // who came last waits
		name := t.list[i].name
		if ok, err = t.try(ctx, "without "+name, slices.Delete(slices.Clone(all), i, i+1)); err != nil {
			return err
		}
		if ok {
			t.blame(name)
			return nil
		}
	}
	return errors.New("each branch passes alone, all of them together fail, and leaving out one does not help")
}

// try runs the command once with these branches. The same ones are not tried twice.
func (t *trial) try(ctx context.Context, what string, with []int) (bool, error) {
	key := fmt.Sprint(with)
	if ok, done := t.known[key]; done {
		return ok, nil
	}
	folder, commit := t.baseFolder(), t.base.commit
	if len(with) > 0 {
		folder = filepath.Join(t.dir, fmt.Sprintf("try-%d", len(t.got.Tries)))
		for _, i := range with {
			next, clashes, err := t.repo.join(ctx, call{}, commit, t.list[i])
			if err != nil {
				return false, err
			}
			if len(clashes) > 0 {
				return false, fmt.Errorf("%s clashes with those before it in %s, so it cannot be tried", t.list[i].name, some(clashes))
			}
			commit = next
		}
		if err := t.addFolder(ctx, folder, commit); err != nil {
			return false, err
		}
		defer t.removeFolder(context.WithoutCancel(ctx), folder)
	}
	begun := time.Now()
	out, err := t.runIn(ctx, folder)
	if ctx.Err() != nil { // it was stopped, and that is no word against a branch
		return false, ctx.Err()
	}
	if e := (*exec.ExitError)(nil); err != nil && !errors.As(err, &e) {
		return false, err
	}
	one := Try{What: what, OK: err == nil, Result: "passed", Seconds: int(time.Since(begun).Round(time.Second).Seconds())}
	if err != nil {
		one.Result = "failed"
		t.got.Output = strings.TrimSpace(t.got.Output + "\n\n== " + what + "\n" + out)
	}
	t.got.Tries, t.known[key] = append(t.got.Tries, one), one.OK
	return one.OK, nil
}

func (t *trial) runIn(ctx context.Context, folder string) (string, error) {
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
