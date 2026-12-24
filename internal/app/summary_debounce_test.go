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
