package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"bright/internal/store"
)

// openCommitFile is in the folder of a run while a commit of it is under way. It says where, so
// that a commit is found again that Bright did not see the end of.
const openCommitFile = "open-commit.json"

type commitPlace struct {
	Top    string `json:"top"`
	GitDir string `json:"gitDir"`
}

// remember notes where a commit is made. done forgets it, unless there is something to finish.
func (r *runFiles) remember(c stepCommit) (done func(), err error) {
	name := filepath.Join(filepath.Dir(r.saved), openCommitFile)
	raw, err := json.Marshal(c.place())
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
// owner puts back. It waits for a git that is still at work. StopCleanups ends it. tell gets what
// somebody has to know.
func (e *Engine) FinishCommits(tell func(text string)) {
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
			notes, err := finishCommit(ctx, runner, place)
			for _, note := range notes {
				tell(note)
			}
			if err != nil {
				if ctx.Err() == nil {
					tell(err.Error())
				}
				return // the next start tries it again
			}
			_ = os.Remove(name)
		})
	}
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
	c := stepCommit{runner: runner, top: place.Top, gitDir: place.GitDir}
	for c.isOpen() {
		if _, err := os.Stat(place.Top); errors.Is(err, os.ErrNotExist) {
			return notes, nil // the worktree was removed
		}
		unlock, err := lockCommits(ctx, place.GitDir)
		if err != nil {
			return notes, err
		}
		more, err := c.finishEarlier(ctx)
		unlock()
		notes = append(notes, more...)
		if err != nil {
			return notes, fmt.Errorf("finish the commit in %s: %w", place.Top, err)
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
