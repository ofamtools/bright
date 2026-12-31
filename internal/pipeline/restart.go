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

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// againTimes is how often a run starts again when its pipeline does not say it, so that a version
// of Mabuchii that ends at once does not start it for ever.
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
		return nil, fmt.Errorf("another Mabuchii follows the run %s: %w", runID, err)
	}
	return func() { _ = f.Close() }, nil
}

// cutRun is a run that a restart cut off.
type cutRun struct {
	run, pipe domain.Record
	work      *atWork // its step that is still at work
	err       error   // why it cannot go on with that
}

// childRun is a run that goes on after a restart, and that a step of another one waits for.
type childRun struct {
	parentID, runID, pipelineID, asks string
	now                               bool // it is from the step at which the other one goes on
}

// restartPatience is how long a new daemon waits for a locked database before it answers anybody.
const restartPatience = 30 * time.Second

// AgainAfterRestart lets the runs go on that the last daemon left and whose pipeline wants it. One
// with a step that is still at work goes on there. Any other begins again with its first step.
// The daemon calls it once, when it can answer. When it returns, each of them has its new run, unless
// the database is locked for long: then they follow as soon as it is free.
func (e *Engine) AgainAfterRestart() {
	if !e.begin() {
		return
	}
	done := make(chan struct{})
	go func() {
		defer e.end()
		defer close(done)
		e.allAgain(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(restartPatience):
		fmt.Fprintln(os.Stderr, "mabuchii: the runs that a restart cut off go on as soon as the database is free")
	}
}

func (e *Engine) allAgain(ctx context.Context) {
	var runs []domain.Record
	err := e.whenFree("the runs that a restart cut off", func() (err error) {
		runs, err = e.store.List(ctx, domain.Query{Kind: "run", IncludeArchived: true})
		return err
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mabuchii: the runs that a restart cut off: %v\n", err)
		return
	}
	runs = slices.DeleteFunc(runs, domain.RunEnded)
	// Those that were at work take their turn before those that waited for it.
	waited := func(run domain.Record) int {
		if run.StringProp("status") == "queued" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(runs, func(a, b domain.Record) int {
		return cmp.Or(waited(a)-waited(b), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	var cut []*cutRun
	var over []domain.Record // they had ended, and those that waited for them do not know it
	for _, run := range runs {
		if e.endedAlready(ctx, run) {
			over = append(over, run)
			continue
		}
		pipe, err := e.recordWhenFree(ctx, domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")})
		if err != nil || domain.ReadPipelineFields(pipe).AfterRestart != domain.RestartAgain {
			continue
		}
		unlock, err := e.lockRun(run.ID)
		if err != nil {
			continue
		}
		defer unlock()
		cut = append(cut, &cutRun{run: run, pipe: pipe})
	}
	// A run came after the one that started it. So from the last to the first, each finds which of
	// those that it started go on.
	children := map[string][]domain.Record{}
	for _, run := range over {
		by := run.StringProp("startedByRunId")
		children[by] = append(children[by], run)
	}
	byAgeDown := slices.Clone(cut)
	slices.SortStableFunc(byAgeDown, func(a, b *cutRun) int { return b.run.CreatedAt.Compare(a.run.CreatedAt) })
	for _, c := range byAgeDown {
		c.err = e.whenFree("what was at work in the run "+c.run.ID, func() (err error) {
			c.work, err = stillAtWork(ctx, e.store, e.paneLives, c.run, children[c.run.ID])
			return err
		})
		if by := c.run.StringProp("startedByRunId"); c.work != nil {
			children[by] = append(children[by], c.run)
		}
	}
	again := map[string]*cutRun{}
	var begin []func()
	for _, c := range cut {
		if start := e.startAgain(ctx, c, again[c.run.StringProp("startedByRunId")]); start != nil {
			again[c.run.ID] = c
			begin = append(begin, start)
		}
	}
	for _, run := range over {
		if parent := again[run.StringProp("startedByRunId")]; parent != nil {
			values, _ := run.Props["values"].(map[string]any)
			e.goesOnIn(ctx, parent, run, run.ID, values)
		}
	}
	for _, start := range begin { // only now, so that a step finds the run that it waited for
		go start()
	}
}

func (e *Engine) recordWhenFree(ctx context.Context, ref domain.Ref) (rec domain.Record, err error) {
	err = e.whenFree("the "+ref.Kind+" "+ref.ID, func() error {
		rec, err = e.store.Get(ctx, ref)
		return err
	})
	return rec, err
}

// goesOnIn notes that the step of a run which goes on gets a run that it started before, when it asks
// for the same again. started is that run as it was before the restart.
func (e *Engine) goesOnIn(ctx context.Context, parent *cutRun, started domain.Record, newID string, values map[string]any) {
	by, err := e.store.RunNow(ctx, started.StringProp("startedByRunId"))
	if err != nil {
		return
	}
	e.startMu.Lock()
	defer e.startMu.Unlock()
	e.goOn = append(e.goOn, childRun{by.ID, newID, started.StringProp("pipelineId"), whatIsAsked(started.StringProp("taskId"), values), startedNow(parent, started)})
}

// startedNow reports whether a run is from the step at which the other one goes on.
func startedNow(c *cutRun, run domain.Record) bool {
	return c != nil && c.work != nil && c.work.started(run)
}

func (e *Engine) paneLives(paneID string) bool {
	if e.mux == nil {
		return false
	}
	pane, ok := e.mux.Get(paneID)
	return ok && pane.Alive
}

// startAgain ends a run that was cut off and makes the one that goes on from it. Each names the other.
// begin executes it, and is nil when there is none. parent is the run that started it, if that goes on.
func (e *Engine) startAgain(ctx context.Context, c, parent *cutRun) (begin func()) {
	old, pipe := c.run, c.pipe
	end := func(status, summary, newID string) {
		logs := ParseStepLogs(old)
		for i := range logs {
			if logs[i].Status == "running" || logs[i].Status == "needs_input" {
				logs[i].Status, logs[i].EndedAt = "cancelled", time.Now().UTC()
			}
		}
		_ = e.whenFree("the run "+old.ID+" that a restart cut off", func() error {
			_, err := e.store.Patch(store.Automatic(ctx), old.Ref(), map[string]any{
				"status": status, "summary": summary, "currentStep": "", "stepLogs": logs, "goesOnAs": newID,
			})
			return err
		})
	}
	// The run names the next one before that is made, so a start that got only so far is seen here.
	newID := cmp.Or(old.StringProp("goesOnAs"), domain.NewID("run"))
	if _, err := e.recordWhenFree(ctx, domain.Ref{Kind: "run", ID: newID}); err == nil {
		end("cancelled", "A restart cut it off. It goes on as the run "+newID, newID)
		return func() {}
	} else if !errors.Is(err, store.ErrNotFound) { // not known, so the next start looks again
		fmt.Fprintf(os.Stderr, "mabuchii: the run %s does not go on: %v\n", old.ID, err)
		return nil
	}
	if c.err != nil {
		end("failed", "A restart cut it off, and it could not go on: "+c.err.Error(), "")
		return nil
	}
	if parent != nil && parent.work == nil && c.work == nil {
		end("cancelled", "A restart cut it off. The run "+old.StringProp("startedByRunId")+" that started it begins again, and starts it anew", "")
		return nil
	}
	times := domain.ReadPipelineFields(pipe).RestartTimes
	if times <= 0 {
		times = againTimes
	}
	if n := old.IntProp("restarts"); n >= times && beginsAnew(old, c.work) {
		end("failed", fmt.Sprintf("A restart cut it off. It was started again %d times already, and more is not allowed (restartTimes)", n), "")
		_, _ = e.store.Patch(store.Automatic(ctx), pipe.Ref(), map[string]any{"status": "failed"})
		return nil
	}
	if !e.begin() {
		return nil
	}
	values, _ := old.Props["values"].(map[string]any)
	var p *preparedRun
	err := e.whenFree("the run "+newID+" that goes on after a restart", func() (err error) {
		if _, err = e.store.Patch(store.Automatic(ctx), old.Ref(), map[string]any{"goesOnAs": newID}); err != nil {
			return err
		}
		e.startMu.Lock()
		defer e.startMu.Unlock()
		p, err = e.prepare(ctx, RunRequest{PipelineID: pipe.ID, TaskID: old.StringProp("taskId"), Values: values, RunID: newID, NoWait: true}, &old, c.work)
		return err
	})
	if err != nil {
		e.end()
		if !errors.Is(err, ErrStopped) {
			end("failed", "A restart cut it off, and it could not start again: "+err.Error(), "")
		}
		return nil
	}
	end("cancelled", "A restart cut it off. It goes on as the run "+newID, newID)
	if by := p.run.StringProp("startedByRunId"); by != "" {
		now := startedNow(parent, old)
		e.startMu.Lock()
		e.goOn = append(e.goOn, childRun{by, newID, pipe.ID, whatIsAsked(p.taskID, p.values), now})
		e.startMu.Unlock()
	}
	if old.StringProp("status") == "paused" {
		e.Pause(newID)
	}
	return func() {
		defer e.end()
		_, _ = e.execute(ctx, p)
	}
}

// beginsAnew reports whether the next run does again what this one did. One that waited for its turn
// did nothing yet, and a step that is still at work only goes on.
func beginsAnew(run domain.Record, work *atWork) bool {
	return work == nil && run.StringProp("status") != "queued"
}

// goesOnFor is the run that a step started before a restart and that goes on, when the step asks for
// the same again.
func (e *Engine) goesOnFor(ctx context.Context, req RunRequest) (run domain.Record, ok bool) {
	by := e.startedBy(ctx, req)
	if by == "" || len(e.goOn) == 0 {
		return run, false
	}
	pipe, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: req.PipelineID})
	if err != nil {
		return run, false
	}
	values, err := plainValues(req.Values)
	if err != nil {
		return run, false
	}
	asks := whatIsAsked(cmp.Or(req.TaskID, pipe.StringProp("taskId")), values)
	i := slices.IndexFunc(e.goOn, func(c childRun) bool { return c.parentID == by && c.pipelineID == req.PipelineID && c.asks == asks })
	if i < 0 {
		return run, false
	}
	child := e.goOn[i]
	e.goOn = slices.Delete(e.goOn, i, i+1)
	run, err = e.store.RunNow(ctx, child.runID)
	return run, err == nil && (child.now || !domain.RunEnded(run)) // else a later step wants it once more
}

// fromBefore is what a run takes from the one that it goes on from.
func fromBefore(old domain.Record, work *atWork) map[string]any {
	props := map[string]any{"goesOnFrom": old.ID, "restarts": old.IntProp("restarts")}
	if beginsAnew(old, work) {
		props["restarts"] = old.IntProp("restarts") + 1
	}
	if old.StringProp("status") == "queued" {
		props["waitsSince"] = domain.RunWaitsSince(old).Format(time.RFC3339)
	}
	keep := []string{"startedByRunId", "after", "memory", "contractSHA", "artifacts"}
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
