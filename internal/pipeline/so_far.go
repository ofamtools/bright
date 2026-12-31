package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// soFar is what a run has to know to go on in the middle. A run whose pipeline goes on after a
// restart saves it in its folder before each step.
type soFar struct {
	Step       string               `json:"step"`             // that begins now
	Token      string               `json:"token,omitempty"`  // of the agent that had the step the time before
	Reason     string               `json:"reason,omitempty"` // why the work came to it
	Locked     string               `json:"locked,omitempty"` // checksum of the files that it must not change
	Gave       map[string]*StepGave `json:"gave"`             // what the steps before it gave back
	Last       any                  `json:"last,omitempty"`
	LastOutput string               `json:"lastOutput,omitempty"`
	OutputPath string               `json:"outputPath,omitempty"` // of the step before
}

const soFarFile = "so-far.json"

func (s soFar) save(dir string) error {
	raw, err := json.Marshal(s)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, soFarFile+".new"), raw, 0o600)
	}
	if err == nil {
		err = os.Rename(filepath.Join(dir, soFarFile+".new"), filepath.Join(dir, soFarFile))
	}
	if err != nil {
		return fmt.Errorf("save how far the run is: %w", err)
	}
	return nil
}

func readSoFar(dir string) (s soFar, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, soFarFile))
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	return s, err
}

// takesFilesOf copies what a run noted about its files into the folder of the one that goes on from it.
func takesFilesOf(from, to string) error {
	for _, name := range []string{soFarFile, changedFiles} {
		raw, err := os.ReadFile(filepath.Join(from, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(to, name), raw, 0o600)
		}
		if err != nil {
			return fmt.Errorf("take over what the run noted before the restart: %w", err)
		}
	}
	return nil
}

// atWork is a step that a restart cut off and that goes on all the same, because its agent lives, or
// has answered, or because the run that it started goes on. Its run begins there again.
type atWork struct {
	at      int
	log     StepResult
	sofar   soFar
	agent   bool
	guest   bool   // Mabuchii did not open its pane for this step
	harness string // of the agent
	leaving bool   // a fresh agent was asked for, and this one is still to go
	taken   atomic.Bool
}

// stillAtWork finds the step of a run that goes on. children are the runs that it started and that go
// on. It is an error when somebody works on the step still and the run cannot go on there.
func stillAtWork(ctx context.Context, st *store.Store, lives func(paneID string) bool, run domain.Record, children []domain.Record) (*atWork, error) {
	steps, logs := ParseSteps(run), ParseStepLogs(run)
	i := slices.IndexFunc(logs, func(l StepResult) bool { return l.Status == "running" || l.Status == "needs_input" })
	if i < 0 || len(steps) != len(logs) {
		return nil, nil
	}
	w := &atWork{at: i, log: logs[i], agent: strings.EqualFold(steps[i].Kind, "agent")}
	var err error
	w.sofar, err = readSoFar(RunArtifactsDir(st, run.ID))
	if w.agent {
		// The log has the pane of the time before until the agent of this time is there.
		if w.log.PaneID == "" || w.log.Token == "" || err == nil && w.sofar.Token == w.log.Token {
			return nil, nil
		}
		_, said, err := saidBy(ctx, st, run.ID, w.log)
		if err != nil {
			return nil, err
		}
		asked, wish := freshOf(ctx, st, run.ID, w.log.ID)
		w.leaving = wish && asked.StringProp("token") == w.log.Token
		if !said && !w.leaving && !lives(w.log.PaneID) {
			return nil, nil
		}
		pane, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: w.log.PaneID})
		w.harness = pane.StringProp("harness")
		before, err := st.RunAndBefore(ctx, run.ID)
		if err != nil {
			return nil, err
		}
		w.guest = pane.StringProp("stepId") != w.log.ID || !slices.ContainsFunc(before, func(r domain.Record) bool { return r.ID == pane.StringProp("runId") })
	} else if !slices.ContainsFunc(children, w.started) {
		return nil, nil // none of them is from this step
	}
	if err == nil && w.sofar.Step != w.log.ID {
		err = fmt.Errorf("it is about the step %q", w.sofar.Step)
	}
	if err != nil {
		return nil, fmt.Errorf("the step %q is still at work, but what the steps before it gave cannot be read: %w", w.log.Name, err)
	}
	return w, nil
}

// started reports whether a run is from this step, and not from one before it.
func (w *atWork) started(run domain.Record) bool { return !run.CreatedAt.Before(w.log.StartedAt) }

// saidBy is what the agent of a step said with which it is done, under any ID that the run had.
func saidBy(ctx context.Context, st *store.Store, runID string, log StepResult) (domain.Record, bool, error) {
	runs, err := st.RunAndBefore(ctx, runID)
	for _, run := range runs {
		said, err := st.Get(ctx, domain.Ref{Kind: "step_signal", ID: StepSignalID(run.ID, log.ID)})
		if err == nil && said.StringProp("token") == log.Token {
			return said, true, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return domain.Record{}, false, err
		}
	}
	return domain.Record{}, false, err
}

// goesOn is in the context of the step that goes on after a restart.
type goesOnKey struct{}

func goesOn(ctx context.Context) *atWork {
	w, _ := ctx.Value(goesOnKey{}).(*atWork)
	return w
}

// bringAlong gives the run that goes on what its step noted under the earlier IDs of the run: with
// what it began, and what its agent said while nobody waited.
func (w *atWork) bringAlong(ctx context.Context, st *store.Store, runID string) (began domain.Record) {
	copyTo := func(id string, rec domain.Record) {
		if rec.ID != id {
			props := maps.Clone(rec.Props)
			props["runId"] = runID
			_, _ = st.Upsert(store.Automatic(ctx), rec.Kind, id, props)
		}
	}
	runs, _ := st.RunAndBefore(ctx, runID)
	for _, run := range runs {
		if run.ID == runID {
			continue
		}
		if rec, err := st.Get(ctx, beginRef(run.ID, w.log.ID)); err == nil {
			began = rec
			copyTo(beginRef(runID, w.log.ID).ID, rec)
			break
		}
	}
	if said, ok, _ := saidBy(ctx, st, runID, w.log); ok && w.agent {
		copyTo(StepSignalID(runID, w.log.ID), said)
	}
	return began
}

// leaves is true for an agent that does not get its step back.
func (w *atWork) leaves() bool { return w.leaving }

// giveTo gives the agent to the step that waits, once.
func (w *atWork) giveTo(ctx context.Context, st *store.Store, wait agentWait) (agentWait, bool) {
	if !w.agent || w.taken.Swap(true) {
		return wait, false
	}
	wait.commit = w.bringAlong(ctx, st, wait.runID).StringProp("commit")
	wait.paneID, wait.token, wait.guest, wait.before = w.log.PaneID, w.log.Token, w.guest, true
	wait.harness = cmp.Or(w.harness, wait.harness)
	return wait, true
}

// takeOver gives a step the agent that had it before a restart, instead of a new one. The agent is not
// asked again. It is false when there is none, and when a person asks for a new one after that.
func (e *Engine) takeOver(ctx context.Context, wait agentWait) (agentWait, bool) {
	if w := goesOn(ctx); w != nil {
		return w.giveTo(ctx, e.store, wait)
	}
	return wait, false
}

// restore puts a prepared run where the one before it was cut off.
func (w *atWork) restore(p *preparedRun, old domain.Record) {
	p.goesOn = w
	copy(p.logs, ParseStepLogs(old))
	log := &p.logs[w.at]
	who := "the run that it started"
	if w.agent {
		who = "its agent in " + log.PaneID
		if w.leaving {
			who = "a fresh agent, as soon as the one in " + log.PaneID + " is gone"
		}
	}
	log.AttemptLog = append(log.AttemptLog, fmt.Sprintf("attempt %d: Mabuchii began anew at %s, and it goes on with %s", log.Attempts, time.Now().Format("15:04"), who))
}

// began is what the step had to leave alone when it began, and whether it was at work since.
func (w *atWork) began() (locked string, working bool) {
	return w.sofar.Locked, w.log.Status == "running"
}

// scope adds what the steps before it gave back.
func (w *atWork) scope(s *Scope) (prevOutputPath string) {
	maps.Copy(s.Results, w.sofar.Gave)
	s.Last, s.LastOutput = w.sofar.Last, w.sofar.LastOutput
	return w.sofar.OutputPath
}

// begins is where the run begins.
func (w *atWork) begins() stepNext { return stepNext{to: w.at, reason: w.sofar.Reason} }

func (w *atWork) name() string { return w.log.Name }

func (w *atWork) pane() string { return w.log.PaneID }

// stepsOfManifest takes over what the manifest of the run before says about its steps.
func stepsOfManifest(ctx context.Context, st *store.Store, oldID string, m *RunManifest) {
	raw, err := os.ReadFile(filepath.Join(RunArtifactsDir(st, oldID), "manifest.json"))
	var old RunManifest
	if err == nil && json.Unmarshal(raw, &old) == nil && len(old.Steps) == len(m.Steps) {
		m.Steps = old.Steps
	}
}

// asLocked is a pipeline with the checksum of its locked files from when the run began, also when that
// was before a restart.
func asLocked(pipe, run domain.Record) domain.Record {
	if sha := run.StringProp("contractSHA"); sha != "" && strings.TrimSpace(pipe.StringProp("contractSHA")) == "" {
		pipe.Props = maps.Clone(pipe.Props)
		pipe.Props["contractSHA"] = sha
	}
	return pipe
}
