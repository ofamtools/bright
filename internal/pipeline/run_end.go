package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// runEnd is how a run ended. It is in the folder of the run before it is in the record, so that no
// run begins again whose last word could not be saved.
type runEnd struct {
	Status  string       `json:"status"`
	Summary string       `json:"summary"`
	Logs    []StepResult `json:"logs,omitempty"`
	Newer   string       `json:"replacedById,omitempty"` // the run that took its place
}

const runEndFile = "ended.json"

func (r runEnd) props() map[string]any {
	props := map[string]any{"status": r.Status, "currentStep": "", "summary": r.Summary}
	if len(r.Logs) > 0 {
		props["stepLogs"] = r.Logs
	}
	if r.Newer != "" {
		props["replacedById"] = r.Newer
	}
	return props
}

// noteEnd writes it into the folder.
func (e *Engine) noteEnd(runID string, r runEnd) {
	raw, err := json.Marshal(r)
	path := filepath.Join(RunArtifactsDir(e.store, runID), runEndFile)
	if err == nil {
		err = os.WriteFile(path+".new", raw, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mabuchii: how the run %s ended is only in its record: %v\n", runID, err)
	}
}

// saveEnd writes it into the folder and then into the record, however long that takes.
func (e *Engine) saveEnd(ctx context.Context, ref domain.Ref, r runEnd) (run domain.Record, err error) {
	e.noteEnd(ref.ID, r)
	ctx = store.Automatic(context.WithoutCancel(ctx)) // also when nobody waits for it any more
	err = e.whenFree("the end of the run "+ref.ID, func() error {
		run, err = e.store.Patch(ctx, ref, r.props())
		return err
	})
	return run, err
}

// endedAlready finishes the record of a run that had ended when Mabuchii did, if there is such an end.
func (e *Engine) endedAlready(ctx context.Context, run domain.Record) bool {
	raw, err := os.ReadFile(filepath.Join(RunArtifactsDir(e.store, run.ID), runEndFile))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	var r runEnd
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err != nil || r.Status == "" {
		r = runEnd{Status: "failed", Summary: fmt.Sprintf("It had ended before a restart, and how cannot be read: %v", err)}
	}
	unlock, err := e.lockRun(run.ID)
	if err != nil {
		return true // the Mabuchii that follows it saves it
	}
	defer unlock()
	if saved, err := e.saveEnd(ctx, run.Ref(), r); err == nil {
		e.afterEnd(ctx, saved)
	}
	return true
}

// afterEnd is what comes after the end of a run: its pipeline says how it went, and the worktree that
// was made for it can go.
func (e *Engine) afterEnd(ctx context.Context, run domain.Record) {
	status := run.StringProp("status")
	_, _ = e.store.Patch(store.Automatic(ctx), domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")}, map[string]any{"status": status, "lastRunId": run.ID})
	if wtID := run.StringProp("worktreeId"); wtID != "" && status == "passed" {
		if delay := e.worktreeCleanupDelay(ctx); delay > 0 {
			e.cleanups.schedule(e.store, wtID, delay)
		}
	}
}
