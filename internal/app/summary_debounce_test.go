package app

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/mux"
)

func TestSummaryDebounceAgentModeAndOptOut(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	a.summarizer.setDelayOverride(25 * time.Millisecond)
	defer a.summarizer.stop()

	_, _ = st.Upsert(ctx, "setting", "summary.mode", map[string]any{"title": "Summary Mode", "value": "agent", "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.harness", map[string]any{"title": "Summary Harness", "value": "claude", "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.model", map[string]any{"title": "Summary Model", "value": "haiku", "category": "summary"})

	var calls atomic.Int32
	restore := dispatch.SetSummaryAgentRunner(func(ctx context.Context, req dispatch.AgentSummaryRequest) (dispatch.AgentSummaryResponse, error) {
		calls.Add(1)
		return dispatch.AgentSummaryResponse{
			Harness: "claude",
			Model:   req.Model,
			Stdout:  `{"title":"Agent Debounced","headline":"Debounced agent summary ready","summary":"Verified via headless agent.","bullets":["Single invocation"],"status":"done","nextStep":"Review"}`,
		}, nil
	})
	defer restore()

	p := m.add("pane-agent-db", "Agent Debounce Pane", "", "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "running"})
	tr, _ := st.Create(ctx, "turn", "tr-agent-db", map[string]any{
		"prompt": "Implement feature", "response": "Feature built", "status": "done", "paneId": p.ID, "unread": true,
	})

	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "idle", Alive: true}, "Feature built")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := st.Get(ctx, tr.Ref())
		if strings.Contains(cur.StringProp("summary"), "Debounced agent summary ready") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur, _ := st.Get(ctx, tr.Ref())
	if !strings.Contains(cur.StringProp("summary"), "Debounced agent summary ready") {
		t.Fatalf("expected agent debounced summary on turn, got %q", cur.StringProp("summary"))
	}
	// Must invoke agent strictly ONCE (pane rollup refreshes deterministically without double-calling agent).
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 headless agent invocation per turn, got %d", got)
	}

	// Opt-out mode ("off") must never write auto-summaries or invoke agent.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "summary.mode"}, "value", "off")
	trOff, _ := st.Create(ctx, "turn", "tr-off", map[string]any{
		"prompt": "Opted out turn", "response": "Should skip", "status": "done", "paneId": p.ID, "unread": true,
	})
	a.summarizer.observe(p.ID, "idle", trOff.ID, false, 20*time.Millisecond)
	time.Sleep(80 * time.Millisecond)
	curOff, _ := st.Get(ctx, trOff.Ref())
	if curOff.StringProp("summary") != "" {
		t.Fatalf("expected empty summary when summary.mode=off, got %q", curOff.StringProp("summary"))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected no additional agent calls in off mode, got %d", got)
	}

	// Opt-out mode ("heuristic") uses deterministic fallback without invoking agent.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "summary.mode"}, "value", "heuristic")
	trHeur, _ := st.Create(ctx, "turn", "tr-heur", map[string]any{
		"prompt": "Heuristic prompt", "response": "Heuristic outcome", "status": "done", "paneId": p.ID, "unread": true,
	})
	a.summarizer.observe(p.ID, "idle", trHeur.ID, false, 20*time.Millisecond)
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		curH, _ := st.Get(ctx, trHeur.Ref())
		if strings.Contains(curH.StringProp("summary"), "Heuristic outcome") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	curH, _ := st.Get(ctx, trHeur.Ref())
	if !strings.Contains(curH.StringProp("summary"), "Heuristic outcome") {
		t.Fatalf("expected heuristic summary, got %q", curH.StringProp("summary"))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("heuristic mode must not invoke agent, got calls=%d", got)
	}
}

func TestSummaryDebounceRaceSafetyAndCleanStopCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	var fired atomic.Int32

	var d *summaryDebouncer
	d = newSummaryDebouncer(func(paneID, turnID string) {
		fired.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-d.context().Done():
			select {
			case cancelled <- struct{}{}:
			default:
			}
		case <-time.After(3 * time.Second):
		}
	})
	d.setDelayOverride(15 * time.Millisecond)

	// Hammer observe concurrently from multiple goroutines to exercise -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				status := "running"
				if i%3 == 0 {
					status = "idle"
				}
				d.observe("pane-race", status, "turn-race", false, 15*time.Millisecond)
				time.Sleep(time.Millisecond)
			}
		}(g)
	}
	wg.Wait()

	// Settle in idle so the callback fires and blocks on d.context().Done().
	d.observe("pane-race", "idle", "turn-race", false, 15*time.Millisecond)
	select {
	case <-started:
	case <-time.After(1 * time.Second):
		t.Fatal("debouncer callback did not fire after settling in idle")
	}

	// Duplicate observe while in-flight must not schedule a second overlapping run.
	d.observe("pane-race", "idle", "turn-race", false, 15*time.Millisecond)

	// stop() must cancel context and wait cleanly for the in-flight callback to exit.
	d.stop()
	select {
	case <-cancelled:
	default:
		t.Fatal("stop() must cancel debouncer context before returning")
	}
	// Calling stop() a second time must be idempotent and safe.
	d.stop()
	if got := fired.Load(); got != 1 {
		t.Fatalf("expected exactly 1 in-flight execution, got %d", got)
	}
}

func TestSummaryDebounceCascadesTaskAndActiveLanesAndRespectsAutoSummarize(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	a.summarizer.setDelayOverride(20 * time.Millisecond)
	a.summarizer.setScopeTimingOverride(25*time.Millisecond, 200*time.Millisecond)
	defer a.summarizer.stop()

	_, _ = st.Upsert(ctx, "setting", "summary.mode", map[string]any{"title": "Summary Mode", "value": "agent", "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.harness", map[string]any{"title": "Summary Harness", "value": "claude", "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.auto_summarize", map[string]any{"title": "Auto Summarize", "value": true, "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.auto_tag", map[string]any{"title": "Auto Tag", "value": true, "category": "summary"})

	var agentCalls atomic.Int32
	restore := dispatch.SetSummaryAgentRunner(func(ctx context.Context, req dispatch.AgentSummaryRequest) (dispatch.AgentSummaryResponse, error) {
		agentCalls.Add(1)
		return dispatch.AgentSummaryResponse{
			Harness: "claude",
			Stdout:  `{"title":"UI Fix Done","headline":"Fixed focus color bug","summary":"Resolved focus color bleed.","status":"done","tags":["ui","bug"]}`,
		}, nil
	})
	defer restore()

	tk, _ := st.Create(ctx, "task", "task-cascade", map[string]any{"title": "Fix Focus UI", "status": "in_progress"})
	activeLane, _ := st.Create(ctx, "lane", "lane-active", map[string]any{"title": "Active UI Lane", "laneStatus": "running", "taskId": tk.ID})
	doneLane, _ := st.Create(ctx, "lane", "lane-done", map[string]any{"title": "Finished Lane", "laneStatus": "done", "taskId": tk.ID})
	p := m.add("pane-cascade", "Cascade Worker", tk.ID, "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "taskId": tk.ID, "runStatus": "running"})
	tr, _ := st.Create(ctx, "turn", "tr-cascade", map[string]any{
		"prompt": "Fix focus UI bug", "response": "Fixed focus bug", "status": "done", "paneId": p.ID, "taskId": tk.ID, "unread": true,
	})

	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", TaskID: tk.ID, Status: "idle", Alive: true}, "Fixed focus bug")

	hasReport := func(scope, id string) bool {
		reps, _ := st.List(ctx, domain.Query{Kind: "summary_report"})
		for _, r := range reps {
			if r.StringProp("scope") == scope && r.StringProp("targetId") == id {
				return true
			}
		}
		return false
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hasReport(domain.SummaryScopeTask, tk.ID) && hasReport(domain.SummaryScopeLane, activeLane.ID) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !hasReport(domain.SummaryScopeTask, tk.ID) {
		t.Fatal("expected cascaded task summary_report after incoming turn summary")
	}
	if !hasReport(domain.SummaryScopeLane, activeLane.ID) {
		t.Fatal("expected cascaded active lane summary_report after incoming turn summary")
	}
	if hasReport(domain.SummaryScopeLane, doneLane.ID) {
		t.Fatal("completed lane must not be refreshed by incoming auto-cascade")
	}
	// Agent must only be invoked ONCE for the turn; task/lane cascades run deterministically!
	if got := agentCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 headless agent call across turn+pane+task+lane cascade, got %d", got)
	}
	gotTask, _ := st.Get(ctx, tk.Ref())
	if !gotTask.HasTag("ui") || !gotTask.HasTag("bug") {
		t.Fatalf("expected propagated agent tags on task, got %v", gotTask.Tags())
	}
	gotTurn, _ := st.Get(ctx, tr.Ref())
	if !gotTurn.HasTag("ui") || !gotTurn.HasTag("bug") {
		t.Fatalf("expected agent tags on turn, got %v", gotTurn.Tags())
	}

	// summary.auto_summarize=false disables automatic incoming turn summarization!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "summary.auto_summarize"}, "value", false)
	trSkip, _ := st.Create(ctx, "turn", "tr-skip-auto", map[string]any{
		"prompt": "Another turn", "response": "Output", "status": "done", "paneId": p.ID, "taskId": tk.ID, "unread": true,
	})
	a.summarizer.observe(p.ID, "idle", trSkip.ID, false, 15*time.Millisecond)
	time.Sleep(80 * time.Millisecond)
	curSkip, _ := st.Get(ctx, trSkip.Ref())
	if curSkip.StringProp("summary") != "" {
		t.Fatalf("expected empty summary when summary.auto_summarize=false, got %q", curSkip.StringProp("summary"))
	}
}

func TestAutoTagOutgoingNonBlocking(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	a.summarizer.setScopeTimingOverride(20*time.Millisecond, 100*time.Millisecond)
	defer a.summarizer.stop()

	_, _ = st.Upsert(ctx, "setting", "summary.mode", map[string]any{"title": "Summary Mode", "value": "heuristic", "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.auto_tag", map[string]any{"title": "Auto Tag", "value": true, "category": "summary"})
	_, _ = st.Upsert(ctx, "setting", "summary.auto_summarize", map[string]any{"title": "Auto Summarize", "value": true, "category": "summary"})

	tk, _ := st.Create(ctx, "task", "task-out-app", map[string]any{"title": "Pipeline schedule runner"})
	lane, _ := st.Create(ctx, "lane", "lane-out-app", map[string]any{"title": "Pipelines Lane", "laneStatus": "running", "taskId": tk.ID})
	pane, _ := st.Create(ctx, "pane", "pane-out-app", map[string]any{"title": "Worker", "taskId": tk.ID, "runStatus": "running"})
	tr, _ := st.Create(ctx, "turn", "turn-out-app", map[string]any{
		"role": "user", "status": "working", "prompt": "Add pipeline stage retry workflow for cron schedules",
		"paneId": pane.ID, "taskId": tk.ID,
	})

	a.OnOutgoingAgentPrompt(tr.ID, tk.ID, pane.ID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := st.Get(ctx, tr.Ref())
		curLane, _ := st.Get(ctx, lane.Ref())
		if cur.HasTag("pipelines") && cur.StringProp("promptSummary") != "" && curLane.HasTag("pipelines") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	curTurn, _ := st.Get(ctx, tr.Ref())
	if !curTurn.HasTag("pipelines") || curTurn.StringProp("promptSummary") == "" {
		t.Fatalf("expected outgoing auto-tag and promptSummary on turn, got tags=%v promptSummary=%q", curTurn.Tags(), curTurn.StringProp("promptSummary"))
	}
	if curTurn.StringProp("summary") != "" {
		t.Fatalf("outgoing pass must leave turn.summary empty for incoming summary, got %q", curTurn.StringProp("summary"))
	}
	curLane, _ := st.Get(ctx, lane.Ref())
	if !curLane.HasTag("pipelines") {
		t.Fatalf("expected pipelines tag propagated to active lane, got %v", curLane.Tags())
	}
}
