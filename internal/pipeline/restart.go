package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// againTimes is how often a run starts again when its pipeline does not say it, so that a version
// of Bright that ends at once does not start it for ever.
const againTimes = 3

// lockRun says that this program follows a run. The end of the program ends it, however it ends.
func (e *Engine) lockRun(runID string) (unlock func(), err error) {
	if path := e.store.Path(); path == "" || path == ":memory:" {
		return func() {}, nil // no other program can see it
	}
	f, err := os.OpenFile(filepath.Join(RunArtifactsDir(e.store, runID), "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another Bright follows the run %s: %w", runID, err)
	}
	return func() { _ = f.Close() }, nil
}

// AgainAfterRestart starts the runs again that the last daemon left and whose pipeline wants it.
// The daemon calls it once, when it can answer. When it returns, each of them has its new run.
func (e *Engine) AgainAfterRestart() {
	ctx := context.Background()
	runs, err := e.store.List(ctx, domain.Query{Kind: "run", IncludeArchived: true})
	if err != nil {
		fmt.Fprintf(os.Stderr, "bright: the runs that a restart cut off: %v\n", err)
		return
	}
	runs = slices.DeleteFunc(runs, domain.RunEnded)
	slices.SortStableFunc(runs, func(a, b domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	again := map[string]bool{}
	for _, run := range runs {
		pipe, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")})
		if err != nil || domain.ReadPipelineFields(pipe).AfterRestart != domain.RestartAgain {
			continue
		}
		unlock, err := e.lockRun(run.ID)
		if err != nil {
			continue
		}
		again[run.ID] = e.startAgain(ctx, run, pipe, again[run.StringProp("startedByRunId")])
		unlock()
	}
}

// startAgain ends a run that was cut off and starts one that goes on from it. Each names the other.
func (e *Engine) startAgain(ctx context.Context, old, pipe domain.Record, parentAgain bool) bool {
	end := func(status, summary, newID string) {
		logs := ParseStepLogs(old)
		for i := range logs {
			if logs[i].Status == "running" || logs[i].Status == "needs_input" {
				logs[i].Status, logs[i].EndedAt = "cancelled", time.Now().UTC()
				e.stopPaneOf(ctx, old, logs[i].PaneID)
			}
		}
		props := map[string]any{"status": status, "summary": summary, "currentStep": "", "stepLogs": logs}
		if newID != "" {
			props["goesOnAs"] = newID
		}
		_, _ = e.store.Patch(store.Automatic(ctx), old.Ref(), props)
	}
	if next, err := e.goesOnAs(ctx, old); err == nil && next.ID != old.ID { // the last start got only so far
		end("cancelled", "A restart cut it off. It goes on as the run "+next.ID, next.ID)
		return true
	}
	if parentAgain {
		end("cancelled", "A restart cut it off. The run "+old.StringProp("startedByRunId")+" that started it begins again, and starts it anew", "")
		return true
	}
	times := domain.ReadPipelineFields(pipe).RestartTimes
	if times <= 0 {
		times = againTimes
	}
	if n := e.timesAgain(ctx, old); n >= times {
		end("failed", fmt.Sprintf("A restart cut it off. It was started again %d times already, and more is not allowed (restartTimes)", n), "")
		_, _ = e.store.Patch(store.Automatic(ctx), pipe.Ref(), map[string]any{"status": "failed"})
		return false
	}
	if !e.begin() {
		return false
	}
	values, _ := old.Props["values"].(map[string]any)
	e.startMu.Lock()
	p, err := e.prepare(ctx, RunRequest{PipelineID: pipe.ID, TaskID: old.StringProp("taskId"), Values: values, NoWait: true}, &old)
	e.startMu.Unlock()
	if err != nil {
		e.end()
		if !errors.Is(err, ErrStopped) {
			end("failed", "A restart cut it off, and it could not start again: "+err.Error(), "")
		}
		return false
	}
	end("cancelled", "A restart cut it off. It goes on as the run "+p.run.ID, p.run.ID)
	if old.StringProp("status") == "paused" {
		e.Pause(p.run.ID)
	}
	go func() {
		defer e.end()
		_, _ = e.execute(ctx, p)
	}()
	return true
}

// timesAgain is how often a restart started this run already.
func (e *Engine) timesAgain(ctx context.Context, run domain.Record) (n int) {
	for seen := map[string]bool{}; run.StringProp("goesOnFrom") != "" && !seen[run.ID]; n++ {
		seen[run.ID] = true
		earlier, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: run.StringProp("goesOnFrom")})
		if err != nil {
			return n + 1
		}
		run = earlier
	}
	return n
}

// stopPaneOf stops the agent of the step that was cut off, if the run had opened its pane. It would
// go on beside the agent that now gets the same step, in the same worktree. Its text stays.
func (e *Engine) stopPaneOf(ctx context.Context, run domain.Record, paneID string) {
	if e.mux == nil || paneID == "" {
		return
	}
	if pane, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil && pane.StringProp("runId") == run.ID {
		_ = e.mux.Stop(paneID)
	}
}

// fromBefore is what a run takes from the one that it goes on from.
func fromBefore(old domain.Record) map[string]any {
	props := map[string]any{"goesOnFrom": old.ID}
	keep := []string{"startedByRunId", "memory"}
	if wt := strings.TrimSpace(old.StringProp("worktreePath")); wt != "" {
		if info, err := os.Stat(wt); err == nil && info.IsDir() {
			keep = append(keep, "useWorktree", "repoId", "worktreeId", "worktreePath", "branch")
		}
	}
	for _, name := range keep {
		if v, ok := old.Props[name]; ok {
			props[name] = v
		}
	}
	return props
}

// takeWorktree gives the worktree of the old run to the one that goes on from it.
func (e *Engine) takeWorktree(ctx context.Context, old domain.Record, p *preparedRun) {
	if p.run.StringProp("worktreePath") == "" {
		return
	}
	p.cwd = p.run.StringProp("worktreePath")
	wt, err := e.store.Get(ctx, domain.Ref{Kind: "worktree", ID: p.run.StringProp("worktreeId")})
	if err != nil {
		return
	}
	props := map[string]any{}
	for _, name := range []string{"runId", "madeForRun"} {
		if wt.StringProp(name) == old.ID {
			props[name] = p.run.ID
		}
	}
	if len(props) > 0 {
		_, _ = e.store.Patch(store.Automatic(ctx), wt.Ref(), props)
	}
	_, _ = e.store.Relate(ctx, p.run.Ref(), "uses_worktree", wt.Ref(), nil)
}

// readMemory is what the earlier run knew about its answers.
func readMemory(run domain.Record) *stepMemory {
	m := &stepMemory{}
	if raw, err := json.Marshal(run.Props["memory"]); err == nil {
		_ = json.Unmarshal(raw, m)
	}
	return m
}

// saveMemory writes it with the run when it has changed, so that the counts go on after a restart.
func (e *Engine) saveMemory(ctx context.Context, p *preparedRun, m *stepMemory) {
	raw, err := json.Marshal(m)
	if err != nil || string(raw) == cmp.Or(p.savedMemory, "{}") {
		return
	}
	if _, err := e.store.Patch(store.Automatic(ctx), p.run.Ref(), map[string]any{"memory": json.RawMessage(raw)}); err == nil {
		p.savedMemory = string(raw)
	}
}
