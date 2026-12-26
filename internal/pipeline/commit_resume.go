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

	"bright/internal/domain"
	"bright/internal/store"
)

// openCommitFile is in the folder of a run while a commit of it is under way. It says where, so
// that a commit is found again that Bright did not see the end of.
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

// FinishCommits finishes, in the background, the commits of steps that were under way when Bright
// stopped: git goes on without it, and would leave older text staged that the next commit of the
// owner puts back. It waits for a git that is still at work. StopCleanups ends it. The step says
// what became of its commit.
func (e *Engine) FinishCommits() {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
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
			begun := "Bright was stopped during the commit of this step in " + place.Top + ". "
			waits := begun + "It finishes that when git is done there."
			told := e.tellStep(ctx, place, "", waits)
			notes, err := finishCommit(ctx, runner, place)
			if ctx.Err() != nil {
				return // the next start goes on
			}
			if err != nil {
				_ = e.tellStep(ctx, place, waits, begun+"That could not be finished: "+err.Error()+". The next start of Bright tries it again.")
				return
			}
			if told == nil {
				told = e.tellStep(ctx, place, waits, begun+strings.Join(notes, " "))
			}
			if told == nil {
				_ = os.Remove(name)
			}
		})
	}
}

// tellStep puts a note where that on a commit stands: with the output of the step. It takes the
// place of an earlier one. When the run is gone, the feed gets it.
func (e *Engine) tellStep(ctx context.Context, place commitPlace, earlier, note string) error {
	ctx = store.Automatic(ctx)
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: place.Run})
	logs := ParseStepLogs(run)
	i := slices.IndexFunc(logs, func(log StepResult) bool { return log.ID == place.Step })
	if err != nil || i < 0 {
		_, err = e.store.Upsert(ctx, "turn", "commit-of-"+slugify(place.Run), map[string]any{
			"title": "A commit that Bright did not see the end of", "role": "system", "status": "done", "source": "pipeline",
			"response": strings.ReplaceAll(note, "of this step", "of a step of the run "+place.Run), "unread": true,
		})
		return err
	}
	add := func(text string) string {
		if note == "" || strings.Contains(text, note) {
			return text
		}
		if earlier != "" && strings.Contains(text, earlier) {
			return strings.Replace(text, earlier, note, 1)
		}
		return strings.TrimSpace(text + "\n\n" + note)
	}
	logs[i].AttemptLog = slices.DeleteFunc(logs[i].AttemptLog, func(line string) bool { return line == earlier || line == note })
	logs[i].AttemptLog = append(logs[i].AttemptLog, note)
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

// finishCommit returns when there is nothing left to finish.
func finishCommit(ctx context.Context, runner GitRunner, place commitPlace) (notes []string, err error) {
	if _, err := os.Stat(place.Top); errors.Is(err, os.ErrNotExist) {
		return []string{"That folder is gone."}, nil
	}
	c := stepCommit{runner: runner, top: place.Top, gitDir: place.GitDir}
	if !c.isOpen() {
		return []string{"Nothing is left to finish there."}, nil
	}
	for c.isOpen() {
		unlock, err := lockCommits(ctx, place.GitDir)
		if err != nil {
			return notes, err
		}
		more, err := c.finishEarlier(ctx)
		unlock()
		notes = append(notes, more...)
		if err != nil {
			return notes, err
		}
		if !c.isOpen() {
			break
		}
		select { // it is not known yet whether git is at work
		case <-ctx.Done():
			return notes, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return notes, nil
}
