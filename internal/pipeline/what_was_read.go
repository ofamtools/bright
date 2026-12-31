package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// A yes counts only for what was read. A step that keeps its answer notes what it began with, and
// what is there when the answer comes is compared with that.

// workNow is what is in a folder of git.
type workNow struct {
	commit, files string // files is a checksum of them
	clean         bool   // all of them are in the commit
	changes       string // what is not
}

func (w workNow) head() string        { return w.commit }
func (w workNow) checksum() string    { return w.files }
func (w workNow) uncommitted() string { return w.changes }

// allIn is true when everything is in the commit.
func (w workNow) allIn() bool { return w.clean }

func (w workNow) inGit() bool { return w.files != "" }

// about is the commit that an answer is about: none when there are changes that are in no commit.
func (w workNow) about() string {
	if w.clean {
		return w.commit
	}
	return ""
}

func (e *Engine) workNow(ctx context.Context, cwd string) workNow {
	changes, err := e.gitOut(ctx, cwd, "-c", allUntracked, "status", "--porcelain")
	if err != nil {
		return workNow{}
	}
	changes = strings.TrimSpace(changes)
	return workNow{commit: e.head(ctx, cwd), files: e.workState(ctx, domain.RememberFiles, cwd), clean: changes == "", changes: changes}
}

// noteBegin saves what a step begins with, until it begins again.
func (e *Engine) noteBegin(ctx context.Context, step StepSpec, m RunManifest) (begin stepBegin, now workNow, err error) {
	cwd := domain.ResolveCwd(m.Cwd)
	now = e.workNow(ctx, cwd)
	begin = stepBegin{cwd: cwd}
	if step.Remember != "" {
		begin.about, begin.state = e.aboutStep(ctx, step, m, cwd), e.workState(ctx, step.Remember, cwd)
	}
	err = e.whenFree("what "+step.Name+" begins with", func() error {
		_, err := e.store.Upsert(store.Automatic(ctx), "step_signal", beginRef(m.RunID, step.ID).ID, map[string]any{
			"title": step.Name + " began", "runId": m.RunID, "stepId": step.ID, "status": "began",
			"about": begin.about, "state": begin.state, "cwd": begin.cwd,
			"commit": now.about(), "files": now.checksum(), "clean": now.allIn(),
		})
		return err
	})
	return begin, now, err
}

// mostChanges is how often files may change while a step reads them.
const mostChanges = 3

// readAnew asks the agent of a step again, when what it said yes to is not what is there now.
type readAnew struct {
	text    string // for the agent that is asked next
	changes int    // so often
}

func (r readAnew) asked() string { return r.text }

// needed looks at the answer of an agent. With a newer commit the answer is kept for the one that was
// read, and only what is new is read then. With changes that are in no commit it counts for nothing.
func (r *readAnew) needed(ctx context.Context, e *Engine, step StepSpec, m RunManifest, data any, output, paneID string) (bool, error) {
	said := saidIn(data)
	if step.Remember == "" || said.Person || step.Answers[said.Answer].Go != domain.AnswerOn {
		return false, nil
	}
	began, err := e.recordWhenFree(ctx, beginRef(m.RunID, step.ID))
	files := began.StringProp("files")
	if errors.Is(err, store.ErrNotFound) || err == nil && files == "" { // not in git
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cwd, read := began.StringProp("cwd"), began.StringProp("commit")
	now := e.workNow(ctx, cwd)
	if now.checksum() == files && (now.about() == read || step.Remember == domain.RememberFiles) {
		return false, nil
	}
	if read != "" && now.allIn() && now.head() != read {
		if _, err := e.gitOut(ctx, cwd, "merge-base", "--is-ancestor", read, now.head()); err == nil {
			e.keep(ctx, step, stepEnd{runID: m.RunID, steps: []StepSpec{step}, data: data, output: output, logs: []StepResult{{PaneID: paneID}}, manifest: &m}, said)
			r.text = fmt.Sprintf("This step has read the commit %s in this run and said %s. That is kept for that commit. Newer ones came while it was reading. Read only what is new, and answer for that: git diff %s..%s", read, said.Answer, read, now.head())
			return true, nil
		}
	}
	if r.changes++; r.changes >= mostChanges {
		return false, fmt.Errorf("the files in %s changed %d times while %s was reading them, so its answer %s counts for nothing. Changed now: %s", cwd, r.changes, step.Name, said.Answer, firstLineCompact(orNothing(now.uncommitted()), 300))
	}
	r.text = fmt.Sprintf("This step was asked before and said %s, but files changed while it was reading, so that does not count. Read everything as it is now.", said.Answer)
	if now.uncommitted() != "" {
		r.text += " These changes are in no commit:\n\n" + inOwnWords(lastNonEmptyLines(now.uncommitted(), 40))
	}
	return true, nil
}

// takeAnswerBack removes what the agent said before the step begins anew. After a restart in that
// moment it would count for the newer files.
func (e *Engine) takeAnswerBack(ctx context.Context, runID string, step StepSpec) error {
	return e.whenFree("the answer of "+step.Name+" that does not count", func() error {
		err := e.store.Delete(store.Automatic(ctx), domain.Ref{Kind: "step_signal", ID: StepSignalID(runID, step.ID)})
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	})
}

func orNothing(changes string) string {
	if changes == "" {
		return "nothing that is not in a commit"
	}
	return changes
}

// inOwnWords indents what somebody wrote, so that it cannot be read as words of Mabuchii.
func inOwnWords(text string) string {
	if text == "" {
		return ""
	}
	return "  " + strings.ReplaceAll(text, "\n", "\n  ")
}

// mostInPrompt is how long a prompt can be, and what one agent leaves for the next. A program does
// not start with arguments that are much longer.
const mostInPrompt = 100_000

// shortEnough puts a prompt that is too long into a file, and names that.
func shortEnough(prompt, path string) (string, error) {
	if len(prompt) <= mostInPrompt {
		return prompt, nil
	}
	if err := os.WriteFile(path, []byte(prompt), 0o600); err != nil {
		return "", fmt.Errorf("save the prompt of the step: %w", err)
	}
	return "What you have to do is in this file, because it is too long for here. Read all of it first, and then do it:\n  " + path, nil
}
