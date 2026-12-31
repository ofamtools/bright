package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
)

type activeRunSnap struct {
	pagerSnap
	runs  map[string]page.RunInfo
	steps map[string][]page.Step
}

func (s activeRunSnap) Run(rec domain.Record) page.RunInfo { return s.runs[rec.ID] }
func (s activeRunSnap) Steps(rec domain.Record) []page.Step {
	return s.steps[rec.ID]
}

func TestDashboardBigDigitsAndLivePipelinesStrip(t *testing.T) {
	now := time.Unix(1000, 0)
	baseRecs := []domain.Record{
		{Kind: "pipeline", ID: "pipe-rel", Props: map[string]any{"title": "Release Train"}},
		{Kind: "queue", ID: "q-rel", Props: map[string]any{"title": "Release Queue", "queueKind": "pipeline", "runPipelineId": "pipe-rel"}},
		{
			Kind:      "run",
			ID:        "run-live-1",
			CreatedAt: now.Add(-125 * time.Second),
			UpdatedAt: now.Add(-5 * time.Second),
			Props:     map[string]any{"title": "Run #1", "pipelineId": "pipe-rel", "status": "running", "branch": "feat/big-digits"},
		},
		{
			Kind:      "run",
			ID:        "run-live-2",
			CreatedAt: now.Add(-45 * time.Second),
			UpdatedAt: now.Add(-10 * time.Second),
			Props:     map[string]any{"title": "Nightly Check", "status": "paused", "currentStep": "Verify artifacts"},
		},
		{
			Kind:      "queue_entry",
			ID:        "qe-queued-3",
			CreatedAt: now.Add(-30 * time.Second),
			UpdatedAt: now.Add(-15 * time.Second),
			Props:     map[string]any{"title": "Queued Polish", "queueId": "q-rel", "state": domain.EntryReady, "branch": "feat/polish"},
		},
	}

	makeSnap := func(flags map[string]bool, settings map[string]string, recs []domain.Record) activeRunSnap {
		return activeRunSnap{
			pagerSnap: pagerSnap{flags: flags, settings: settings, recs: recs},
			runs: map[string]page.RunInfo{
				"run-live-1": {
					Results: []page.StepResult{
						{Name: "Merge", Status: "passed"},
						{Name: "Test", Status: "passed"},
						{Name: "Build & Sign", Status: "running"},
					},
				},
			},
			steps: map[string][]page.Step{
				"pipe-rel": {{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}},
			},
		}
	}

	t.Run("renders big digits and active pipelines strip, and clicking opens the run", func(t *testing.T) {
		snap := makeSnap(
			map[string]bool{
				domain.DashboardSmoothSetting:               false,
				domain.DashboardBigDigitsSetting:            true,
				domain.DashboardActivePipelinesStripSetting: true,
			},
			map[string]string{
				domain.DashboardActivePipelinesMaxSetting: "2",
			},
			baseRecs,
		)
		p := newPage()
		p.Do(page.Settle{W: 140, H: 44, Scrolloff: 3}, snap)
		scr, text := renderFrame(p, snap, 140, 44)

		if !strings.ContainsAny(text, "█▀▄") {
			t.Fatalf("expected half-block big digits on scoreboard:\n%s", text)
		}
		for _, want := range []string{
			"ACTIVE RELEASES & PIPELINES",
			"1 running",
			"+1 more",
			"Release Train",
			"Build & Sign",
			"2/4",
			"Nightly Check",
			"Verify artifacts",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("frame missing %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "Queued Polish") {
			t.Errorf("expected 3rd active flow to be capped when max=2:\n%s", text)
		}

		hits := findHits(scr, 140, 44, sheet.ZoneActiveFlow)
		if !hits["run-live-1"] || !hits["run-live-2"] {
			t.Fatalf("missing ZoneActiveFlow hits, got %v", hits)
		}

		effects := p.Do(page.Click{Kind: sheet.ZoneActiveFlow, ID: "run-live-1", Index: 0}, snap)
		var opened domain.Ref
		for _, eff := range effects {
			if o, ok := eff.(page.Open); ok {
				opened = o.Ref
			}
		}
		if opened != (domain.Ref{Kind: "run", ID: "run-live-1"}) {
			t.Fatalf("click on active flow emitted %+v, want page.Open{run:run-live-1}", effects)
		}

		// Keyboard navigation to stop index 2 (second active flow) + enter opens run-live-2.
		p.Do(page.Select{Index: 2}, snap)
		if !p.view.OnActiveFlows || p.view.ActiveFlowIdx != 1 {
			t.Fatalf("expected focus on active flow idx 1, got OnActiveFlows=%v idx=%d", p.view.OnActiveFlows, p.view.ActiveFlowIdx)
		}
		enterEff := p.Do(page.Command{Name: "activate"}, snap)
		opened = domain.Ref{}
		for _, eff := range enterEff {
			if o, ok := eff.(page.Open); ok {
				opened = o.Ref
			}
		}
		if opened != (domain.Ref{Kind: "run", ID: "run-live-2"}) {
			t.Fatalf("enter on active flow emitted %+v, want page.Open{run:run-live-2}", enterEff)
		}
	})

	t.Run("settings opt-out hides strip and disables big digits", func(t *testing.T) {
		snap := makeSnap(
			map[string]bool{
				domain.DashboardSmoothSetting:               false,
				domain.DashboardBigDigitsSetting:            false,
				domain.DashboardActivePipelinesStripSetting: false,
			},
			nil,
			baseRecs,
		)
		p := newPage()
		p.Do(page.Settle{W: 140, H: 44, Scrolloff: 3}, snap)
		_, text := renderFrame(p, snap, 140, 44)
		if strings.ContainsAny(text, "█▀▄") {
			t.Errorf("expected no half-block digits when ui.dashboard_big_digits=false:\n%s", text)
		}
		if strings.Contains(text, "ACTIVE RELEASES & PIPELINES") {
			t.Errorf("expected no active pipelines strip when ui.dashboard_active_pipelines_strip=false:\n%s", text)
		}
	})

	t.Run("auto-collapses to 0 rows when no run or queue_entry is active", func(t *testing.T) {
		snap := makeSnap(
			map[string]bool{
				domain.DashboardSmoothSetting:               false,
				domain.DashboardActivePipelinesStripSetting: true,
			},
			nil,
			[]domain.Record{
				{Kind: "run", ID: "run-done", Props: map[string]any{"title": "Old run", "status": "passed"}},
			},
		)
		p := newPage()
		p.Do(page.Settle{W: 140, H: 44, Scrolloff: 3}, snap)
		_, text := renderFrame(p, snap, 140, 44)
		if strings.Contains(text, "ACTIVE RELEASES & PIPELINES") {
			t.Errorf("expected strip to auto-collapse when idle:\n%s", text)
		}
		if len(p.view.Board.ActiveFlows) != 0 {
			t.Errorf("expected 0 active flows, got %d", len(p.view.Board.ActiveFlows))
		}
	})

	t.Run("phone pager framing stays intact when active flows strip is visible", func(t *testing.T) {
		recs, live := pagedRecords()
		recs = append(recs, baseRecs...)
		snap := activeRunSnap{
			pagerSnap: pagerSnap{
				flags: map[string]bool{
					domain.DashboardFitCardsSetting:             true,
					domain.DashboardSmoothSetting:               false,
					domain.DashboardBigDigitsSetting:            true,
					domain.DashboardActivePipelinesStripSetting: true,
				},
				settings: map[string]string{
					domain.DashboardTasksModeSetting:          domain.DashboardTasks,
					domain.DashboardActivePipelinesMaxSetting: fmt.Sprint(2),
				},
				recs: recs,
				live: live,
			},
		}
		const w, h = 54, 20
		p := newPage()
		p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
		p.Do(page.Click{Kind: sheet.ZonePage, ID: "flows", Index: 1}, snap)
		p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

		card, ok := p.view.FocusedCard()
		if !ok {
			t.Fatal("missing focused flows card")
		}
		viewH := p.view.ViewHeight()
		if gap := card.Y - p.view.Scroll; gap < 0 || gap > 1 {
			t.Errorf("phone card top offset = %d (card.Y=%d scroll=%d), want 0..1", gap, card.Y, p.view.Scroll)
		}
		if card.Y+card.H > p.view.Scroll+viewH {
			t.Errorf("phone card bottom %d exceeds viewport %d", card.Y+card.H, p.view.Scroll+viewH)
		}
	})
}
