package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// openCommitFile is in the folder of a run while a commit of it is under way. It says where, so
// that a commit is found again that Mabuchii did not see the end of.
const openCommitFile = "open-commit.json"

type commitPlace struct {
	Top    string `json:"top"`
	GitDir string `json:"gitDir"`
	Run    string `json:"run"`
	Step   string `json:"step"` // the ID of the step
}

// remember notes where a commit is made. done forgets it, unless there is something to finish.
func (r *runFiles) remember(c stepCommit) (done func(), err error) {
	name := filepath.Join(filepath.Dir(r.saved), openCommitFile)
	place := c.place()
	place.Run, place.Step = r.run.ID, r.step
	raw, err := json.Marshal(place)
	if err != nil {
		return nil, err
	}
	return func() {
		if !c.isOpen() {
			_ = os.Remove(name)
		}
	}, os.WriteFile(name, raw, 0o600)
}

// FinishCommits finishes, in the background, the commits of steps that were under way when Mabuchii
// stopped: git goes on without it, and would leave older text staged that the next commit of the
// owner puts back. It waits for a git that is still at work. StopCleanups ends it. The step says
// what became of its commit.
func (e *Engine) FinishCommits() {
	if domain.Env("NO_EXEC") == "1" {
		return
	}
	places := openCommits(e.store)
	if len(places) == 0 {
		return
	}
	e.mu.Lock()
	runner := e.gitRunner
	e.mu.Unlock()
	if runner == nil {
		runner = defaultGitRunner
	}
	for name, place := range places {
		e.cleanups.inBackground(func(ctx context.Context) {
			_ = e.tellStep(ctx, place, "It finishes that when git is done there.")
			err := finishCommit(ctx, runner, place, func(notes []string) {
				if e.tellStep(ctx, place, strings.Join(notes, " ")) == nil {
					_ = os.Remove(name)
				}
			})
			if err != nil && ctx.Err() == nil { // after a stop the next start goes on
				_ = e.tellStep(ctx, place, "That could not be finished: "+err.Error()+". The next start of Mabuchii tries it again, or the next step there.")
			}
		})
	}
}

// tellStep puts a note where that on a commit stands: with the output of the step. It takes the
// place of an earlier one. When the run is gone, the feed gets it.
func (e *Engine) tellStep(ctx context.Context, place commitPlace, news string) error {
	ctx = store.Automatic(domain.WithBackgroundOrigin(ctx, "Pipeline"))
	begun := "Mabuchii was stopped during the commit of this step in " + place.Top + ". "
	note := begun + strings.ReplaceAll(news, "\n", " ")
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: place.Run})
	logs := ParseStepLogs(run)
	i := slices.IndexFunc(logs, func(log StepResult) bool { return log.ID == place.Step })
	if err != nil || i < 0 {
		_, err = e.store.Upsert(ctx, "turn", "commit-of-"+slugify(place.Run), map[string]any{
			"title": "A commit that Mabuchii did not see the end of", "role": "system", "status": "done", "source": "pipeline",
			"initiatedBy": domain.TurnInitiatedByPipeline,
			"response":    strings.ReplaceAll(note, "of this step", "of a step of the run "+place.Run), "unread": true,
		})
		return err
	}
	renew := func(parts []string) []string {
		return append(slices.DeleteFunc(parts, func(part string) bool { return strings.HasPrefix(part, begun) }), note)
	}
	add := func(text string) string {
		return strings.TrimSpace(strings.Join(renew(strings.Split(text, "\n\n")), "\n\n"))
	}
	logs[i].AttemptLog = renew(logs[i].AttemptLog)
	logs[i].Output = add(logs[i].Output)
	// The page reads the whole output from its file, if the step has one.
	dir := run.StringProp("artifactsDir")
	if whole := ReadStepOutput(dir, i, logs[i].ID, logs[i].Name); whole != "" {
		WriteStepOutput(dir, i, logs[i].ID, logs[i].Name, add(whole))
	}
	_, err = e.store.Patch(ctx, run.Ref(), map[string]any{"stepLogs": logs})
	return err
}

// openCommits are the places that the runs have noted, by the file with the note.
func openCommits(st *store.Store) map[string]commitPlace {
	out := map[string]commitPlace{}
	if st == nil || st.Path() == "" || st.Path() == ":memory:" {
		return out
	}
	names, _ := filepath.Glob(filepath.Join(filepath.Dir(st.Path()), "runs", "*", openCommitFile))
	for _, name := range names {
		var place commitPlace
		if raw, err := os.ReadFile(name); err == nil && json.Unmarshal(raw, &place) == nil {
			out[name] = place
		}
	}
	return out
}

// finishCommit returns when there is nothing left to finish, or when that is not to be done now.
// over gets what became of the commit, while the worktree is still locked.
func finishCommit(ctx context.Context, runner GitRunner, place commitPlace, over func(notes []string)) error {
	if _, err := os.Stat(place.GitDir); errors.Is(err, os.ErrNotExist) {
		over([]string{"That folder is gone."})
		return nil
	}
	for {
		unlock, err := lockCommits(ctx, place.GitDir)
		if err != nil {
			return err
		}
		ended, err := finishLocked(ctx, runner, place, over)
		unlock()
		if ended || err != nil {
			return err
		}
		select { // it is not known yet whether git is at work
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func finishLocked(ctx context.Context, runner GitRunner, place commitPlace, over func(notes []string)) (ended bool, err error) {
	top := place.now(ctx, runner)
	c := stepCommit{runner: runner, top: top, gitDir: place.GitDir}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !c.isOpen() {
		over([]string{"Nothing is left to finish there."})
		return true, nil
	}
	if top == "" {
		over([]string{"The worktree is not there any more, so nothing was done."})
		return true, nil
	}
	notes, err := c.finishEarlier(ctx)
	if err != nil {
		return false, err
	}
	if c.isOpen() {
		return false, c.free(ctx)
	}
	over(notes)
	return true, nil
}

// now is where the worktree is now: it can have moved, and another repo can be at its old place.
// It is empty when the worktree is not found.
func (p commitPlace) now(ctx context.Context, runner GitRunner) string {
	tops := []string{p.Top}
	if raw, err := os.ReadFile(filepath.Join(p.GitDir, "gitdir")); err == nil { // of a linked worktree
		link := strings.TrimSpace(string(raw))
		if !filepath.IsAbs(link) {
			link = filepath.Join(p.GitDir, link)
		}
		tops = append(tops, filepath.Dir(link))
	}
	for _, top := range tops {
		if out, err := runner(ctx, top, "rev-parse", "--absolute-git-dir"); err == nil && strings.TrimSpace(out) == p.GitDir {
			return top
		}
	}
	return ""
}
