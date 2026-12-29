package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// guardedPanes asks the list as the real panes do, and starts nothing.
type guardedPanes struct {
	busyPane
	rules  store.StartRules
	starts chan string
}

func (g guardedPanes) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	if err := g.rules.MayStart(domain.ProgramStart{Harness: o.Harness, Binary: o.Harness}); err != nil {
		return mux.PaneInfo{}, err
	}
	g.starts <- o.Harness
	return g.busyPane.Spawn(o)
}

func TestAStepWaitsWhileItsProgramIsOffLimits(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	list := func(value string) {
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.OffLimitsSetting}, "value", value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Create(ctx, "pipeline", "p-1", map[string]any{"title": "Build", "steps": []map[string]any{
		{"id": "s1", "name": "Write", "kind": "agent", "harness": "claude", "prompt": "go"},
		{"id": "s2", "name": "Read", "kind": "shell", "command": "codex exec hi"},
	}}); err != nil {
		t.Fatal(err)
	}
	panes := guardedPanes{rules: st.StartRules(), starts: make(chan string, 9)}
	eng := NewEngine(st, panes, nil)
	list("brand:Anthropic,program:codex")
	done := make(chan domain.Record, 1)
	go func() {
		run, _ := eng.Run(ctx, "p-1")
		done <- run
	}()
	waits := func(step int, by string) string {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			runs, _ := st.List(ctx, domain.Query{Kind: "run"})
			if len(runs) == 1 && runs[0].StringProp("status") == "needs_input" {
				if log := ParseStepLogs(runs[0])[step]; log.Status == "needs_input" && strings.Contains(log.Output, by) {
					return runs[0].ID
				}
			}
		}
		t.Fatalf("step %d does not wait for %s", step, by)
		return ""
	}
	run := waits(0, "“brand:Anthropic”")
	if len(panes.starts) != 0 {
		t.Fatal("a blocked program started")
	}
	list("program:codex")
	select {
	case <-panes.starts:
	case <-time.After(10 * time.Second):
		t.Fatal("the step does not start when it is allowed again")
	}
	for end := time.Now().Add(5 * time.Second); !eng.Advance(run, "ok") && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
	}
	waits(1, "“program:codex”")
	eng.Advance(run, "")
	if rec := <-done; rec.StringProp("status") != "passed" || !strings.Contains(ParseStepLogs(rec)[1].Output, "Passed over: Off limits: ") {
		t.Errorf("after going on past the step: %+v", rec.Props)
	}
}

func TestShellStepsOfAnActionAskFirst(t *testing.T) {
	_, err := RunSequence(context.Background(), []StepSpec{{Kind: "shell", Command: "true"}}, SequenceOptions{})
	if err == nil || !strings.Contains(err.Error(), "nobody asked") {
		t.Errorf("a shell step without a gate: %v", err)
	}
}
