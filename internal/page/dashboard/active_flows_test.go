package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

type activeRunSnap struct {
	pagerSnap
	runs   map[string]page.RunInfo
	steps  map[string][]page.Step
	update page.PendingUpdate
	keys   map[string]string
}

func (s activeRunSnap) Run(rec domain.Record) page.RunInfo  { return s.runs[rec.ID] }
func (s activeRunSnap) Steps(rec domain.Record) []page.Step { return s.steps[rec.ID] }
func (s activeRunSnap) PendingUpdate() page.PendingUpdate   { return s.update }
func (s activeRunSnap) KeyFor(action string) string         { return s.keys[action] }
func (s activeRunSnap) KeyForMode(action, _ string) string  { return s.keys[action] }
func (activeRunSnap) PageKey(string) string                 { return "" }
func (activeRunSnap) MuxLeader() string                     { return "ctrl+a" }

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

func TestDashboardUpdateButtonBadge(t *testing.T) {
	now := time.Unix(1000, 0)
	pending := page.PendingUpdate{
		Available:        true,
		ClientOutdated:   true,
		DaemonOutdated:   true,
		RunningVersion:   "v0.3.428",
		InstalledVersion: "v0.3.430",
		DaemonVersion:    "v0.3.428",
		Versions:         []string{"v0.3.429", "v0.3.430"},
		Changes:          5,
		Summary:          "v0.3.429 and v0.3.430: 5 changes",
	}

	t.Run("pinned at top when idle, motion-focusable and clickable, shows versions and live key", func(t *testing.T) {
		snap := activeRunSnap{
			pagerSnap: pagerSnap{
				flags: map[string]bool{
					domain.DashboardSmoothSetting:               false,
					domain.DashboardActivePipelinesStripSetting: true,
					domain.DashboardUpdateBadgeSetting:          true,
					domain.ChromeKeyHintsSetting:                true,
				},
			},
			update: pending,
			keys:   map[string]string{"app.upgrade": "g U"},
		}
		p := newPage()
		p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)
		scr, text := renderFrame(p, snap, 140, 40)

		for _, want := range []string{
			"ACTIVE RELEASES & PIPELINES",
			"update ready",
			"⬆ Update",
			"v0.3.428 → v0.3.430",
			"v0.3.429",
			"v0.3.430",
			"5 changes",
			"client + daemon",
			"g U",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("frame missing %q:\n%s", want, text)
			}
		}

		// Locate the rendered Update button row via its clickable ZoneUpdateButton hit zone.
		updateRowY := -1
		for y := 0; y < 40 && updateRowY < 0; y++ {
			for x := 0; x < 140; x++ {
				if h, ok := scr.HitAt(x, y); ok && h.Kind == sheet.ZoneUpdateButton && h.ID == "upgrade" {
					updateRowY = y
					break
				}
			}
		}
		if updateRowY < 0 {
			t.Fatalf("missing ZoneUpdateButton hit zone in rendered frame:\n%s", text)
		}

		// Unfocused Update button must never use pal.Focus.
		pal := render.DefaultPalette()
		for x := 0; x < 140; x++ {
			c := scr.CellAt(x, updateRowY)
			if c.FG == pal.Focus || c.BG == pal.Focus {
				t.Fatalf("unfocused update button row used pal.Focus at x=%d y=%d: %+v", x, updateRowY, c)
			}
		}

		// Clicking ZoneUpdateButton dispatches app.upgrade.
		clickEff := p.Do(page.Click{Kind: sheet.ZoneUpdateButton, ID: "upgrade"}, snap)
		if len(clickEff) != 1 {
			t.Fatalf("click returned %+v, want 1 Bound effect", clickEff)
		}
		if b, ok := clickEff[0].(page.Bound); !ok || b.Action != "app.upgrade" {
			t.Fatalf("click returned %#v, want page.Bound{Action: app.upgrade}", clickEff[0])
		}

		// Keyboard motion lands on StopUpdate at index 1 (right after StopGauge) and Enter triggers app.upgrade.
		stops, _ := p.view.Stops(0)
		if len(stops) < 2 || stops[0].Section != sheet.StopGauge || stops[1].Section != sheet.StopUpdate {
			t.Fatalf("unexpected stops with update button: %+v", stops)
		}
		p.Do(page.Select{Index: 1}, snap)
		p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)
		if !p.view.OnUpdate {
			t.Fatalf("expected OnUpdate=true after selecting stop 1")
		}
		facts := p.Facts(snap)
		if facts.About == nil || !strings.Contains(facts.About.Title, "v0.3.430") {
			t.Fatalf("expected Inspector About for focused update button, got %+v", facts.About)
		}
		focusedScr, _ := renderFrame(p, snap, 140, 40)
		focusedRowY := -1
		for y := 0; y < 40 && focusedRowY < 0; y++ {
			for x := 0; x < 140; x++ {
				if h, ok := focusedScr.HitAt(x, y); ok && h.Kind == sheet.ZoneUpdateButton && h.ID == "upgrade" {
					focusedRowY = y
					break
				}
			}
		}
		if focusedRowY < 0 {
			t.Fatalf("focused update button row missing ZoneUpdateButton hit zone")
		}
		sawFocus := false
		for x := 0; x < 140; x++ {
			c := focusedScr.CellAt(x, focusedRowY)
			if c.FG == pal.Focus || c.BG == pal.Focus {
				sawFocus = true
				break
			}
		}
		if !sawFocus {
			t.Fatalf("focused update button row y=%d should use pal.Focus chrome", focusedRowY)
		}

		enterEff := p.Do(page.Command{Name: "activate"}, snap)
		if len(enterEff) != 1 {
			t.Fatalf("activate on focused update button returned %+v, want 1 Bound effect", enterEff)
		}
		if b, ok := enterEff[0].(page.Bound); !ok || b.Action != "app.upgrade" {
			t.Fatalf("activate returned %#v, want page.Bound{Action: app.upgrade}", enterEff[0])
		}

		// Custom rebind updates live keycap dynamically.
		snap.keys = map[string]string{"app.upgrade": "alt+u"}
		_, rebText := renderFrame(p, snap, 140, 40)
		if strings.Contains(rebText, " g U ") {
			t.Errorf("expected old key g U to disappear after rebind:\n%s", rebText)
		}
		if !strings.Contains(rebText, "alt+u") && !strings.Contains(rebText, "⌥u") {
			t.Errorf("expected rebound keycap for app.upgrade:\n%s", rebText)
		}
	})

	t.Run("stays above active flow rows when pipelines are running", func(t *testing.T) {
		snap := activeRunSnap{
			pagerSnap: pagerSnap{
				flags: map[string]bool{
					domain.DashboardSmoothSetting:               false,
					domain.DashboardActivePipelinesStripSetting: true,
					domain.DashboardUpdateBadgeSetting:          true,
				},
				recs: []domain.Record{
					{
						Kind:      "run",
						ID:        "run-1",
						CreatedAt: now.Add(-60 * time.Second),
						UpdatedAt: now.Add(-5 * time.Second),
						Props:     map[string]any{"title": "Release Train", "status": "running", "currentStep": "Build"},
					},
				},
			},
			update: pending,
			keys:   map[string]string{"app.upgrade": "g U"},
		}
		p := newPage()
		p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)
		stops, _ := p.view.Stops(0)
		if len(stops) < 3 || stops[0].Section != sheet.StopGauge || stops[1].Section != sheet.StopUpdate || stops[2].Section != sheet.StopActiveFlow {
			t.Fatalf("expected StopGauge -> StopUpdate -> StopActiveFlow, got %+v", stops)
		}
		_, text := renderFrame(p, snap, 140, 40)
		updIdx := strings.Index(text, "⬆ Update")
		runIdx := strings.Index(text, "Release Train")
		if updIdx < 0 || runIdx < 0 || updIdx >= runIdx {
			t.Fatalf("expected Update button above active flow row (upd=%d run=%d):\n%s", updIdx, runIdx, text)
		}
	})

	t.Run("opt-out ui.dashboard_update_badge=false hides update button and collapses idle strip", func(t *testing.T) {
		snap := activeRunSnap{
			pagerSnap: pagerSnap{
				flags: map[string]bool{
					domain.DashboardSmoothSetting:               false,
					domain.DashboardActivePipelinesStripSetting: true,
					domain.DashboardUpdateBadgeSetting:          false,
				},
			},
			update: pending,
			keys:   map[string]string{"app.upgrade": "g U"},
		}
		p := newPage()
		p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)
		_, text := renderFrame(p, snap, 140, 40)
		if strings.Contains(text, "⬆ Update") || strings.Contains(text, "ACTIVE RELEASES & PIPELINES") {
			t.Errorf("expected update button and idle strip hidden when ui.dashboard_update_badge=false:\n%s", text)
		}
	})
}

func TestDashboardUpdateExpandableDetailsAndInspector(t *testing.T) {
	now := time.Unix(1000, 0)
	pending := page.PendingUpdate{
		Available:        true,
		ClientOutdated:   true,
		DaemonOutdated:   true,
		RunningVersion:   "v0.3.432",
		InstalledVersion: "v0.3.434",
		DaemonVersion:    "v0.3.432",
		Versions:         []string{"v0.3.433", "v0.3.434"},
		Releases: []page.PendingRelease{
			{
				Version: "v0.3.433",
				Changes: []page.PendingChange{
					{
						Title: "Perf Wave 2: TUI frame memoization",
						Text:  "Evicts dead pane VT snapshots and memoizes frame facts.",
					},
				},
			},
			{
				Version: "v0.3.434",
				Changes: []page.PendingChange{
					{
						Title: "Dashboard Inspector: previous prompt while waiting",
						Text:  "Shows previous answered prompt and response underneath waiting turn.",
					},
				},
			},
		},
		Changes: 2,
		Summary: "v0.3.433 and v0.3.434: 2 changes",
	}

	snap := activeRunSnap{
		pagerSnap: pagerSnap{
			flags: map[string]bool{
				domain.DashboardSmoothSetting:               false,
				domain.DashboardActivePipelinesStripSetting: true,
				domain.DashboardUpdateBadgeSetting:          true,
				domain.ChromeKeyHintsSetting:                true,
			},
			recs: []domain.Record{
				{
					Kind:      "run",
					ID:        "run-live-1",
					CreatedAt: now.Add(-60 * time.Second),
					UpdatedAt: now.Add(-5 * time.Second),
					Props:     map[string]any{"title": "Release Train", "status": "running", "currentStep": "Verify"},
				},
			},
		},
		update: pending,
		keys: map[string]string{
			"app.upgrade":                   "g U",
			"ui.dashboard.toggle_inspector": "|",
		},
	}

	p := newPage()
	p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)

	// 1. Folded by default: shows ▶ toggle glyph, does not show expanded change titles inline yet.
	foldedScr, foldedText := renderFrame(p, snap, 160, 44)
	if !strings.Contains(foldedText, "▶") {
		t.Fatalf("expected collapsed ▶ indicator on folded Update row:\n%s", foldedText)
	}
	if strings.Contains(foldedText, "Perf Wave 2: TUI frame memoization") {
		t.Fatalf("expected release details hidden while folded and unfocused:\n%s", foldedText)
	}
	toggleHits := findHits(foldedScr, 160, 44, sheet.ZoneUpdateToggle)
	buttonHits := findHits(foldedScr, 160, 44, sheet.ZoneUpdateButton)
	if !toggleHits["toggle"] || !buttonHits["upgrade"] {
		t.Fatalf("expected both ZoneUpdateToggle and ZoneUpdateButton hits, got toggle=%v button=%v", toggleHits, buttonHits)
	}
	foldedCardY := p.view.Cards[0].Y

	// 2. Focusing Update row while STILL folded immediately populates Dashboard Inspector & Facts.About
	// with per-version release records (v0.3.433, v0.3.434) and sets dashUpdate guard.
	p.Do(page.Select{Index: 1}, snap)
	p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)
	if !p.view.OnUpdate || p.view.UpdateExpanded {
		t.Fatalf("expected OnUpdate=true UpdateExpanded=false, got OnUpdate=%v UpdateExpanded=%v", p.view.OnUpdate, p.view.UpdateExpanded)
	}
	facts := p.Facts(snap)
	if facts.Guards["dashUpdate"] != "true" {
		t.Fatalf("expected dashUpdate guard when OnUpdate=true, got %+v", facts.Guards)
	}
	if facts.About == nil {
		t.Fatalf("expected non-nil About for focused Update row")
	}
	var saw433Fact, saw434Fact bool
	for _, kv := range facts.About.Facts {
		if kv[0] == "v0.3.433" && strings.Contains(kv[1], "Perf Wave 2") {
			saw433Fact = true
		}
		if kv[0] == "v0.3.434" && strings.Contains(kv[1], "previous prompt while waiting") {
			saw434Fact = true
		}
	}
	if !saw433Fact || !saw434Fact {
		t.Fatalf("expected per-version facts in About, got %+v", facts.About.Facts)
	}
	_, focusedFoldedText := renderFrame(p, snap, 160, 44)
	for _, want := range []string{
		"Update to v0.3.434",
		"v0.3.433",
		"Perf Wave 2",
		"v0.3.434",
		"previous prompt",
	} {
		if !strings.Contains(focusedFoldedText, want) {
			t.Errorf("right-hand Dashboard Inspector missing %q while Update row is folded:\n%s", want, focusedFoldedText)
		}
	}

	// 3. Expanding via fold command (wired to space via bind.dashboard.update_toggle) opens inline card.
	p.Do(page.Command{Name: "fold", Arg: "toggle:"}, snap)
	p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)
	if !p.view.UpdateExpanded {
		t.Fatalf("expected UpdateExpanded=true after fold toggle command")
	}
	if p.view.Cards[0].Y <= foldedCardY {
		t.Fatalf("expected cards below strip to shift down when expanded: foldedY=%d expandedY=%d", foldedCardY, p.view.Cards[0].Y)
	}
	_, expandedText := renderFrame(p, snap, 160, 44)
	for _, want := range []string{
		"▼",
		"v0.3.433",
		"Perf Wave 2: TUI frame memoization",
		"Evicts dead pane VT snapshots",
		"v0.3.434",
		"Dashboard Inspector: previous prompt while waiting",
		"Collapse",
		"g U",
		"Release Train",
	} {
		if !strings.Contains(expandedText, want) {
			t.Errorf("expanded Update card missing %q:\n%s", want, expandedText)
		}
	}

	// 4. Enter (activate) and clicking ZoneUpdateButton still trigger app.upgrade while expanded.
	actEff := p.Do(page.Command{Name: "activate"}, snap)
	if len(actEff) != 1 {
		t.Fatalf("activate while expanded returned %+v, want app.upgrade", actEff)
	}
	if b, ok := actEff[0].(page.Bound); !ok || b.Action != "app.upgrade" {
		t.Fatalf("activate while expanded returned %#v, want page.Bound{Action: app.upgrade}", actEff[0])
	}
	btnEff := p.Do(page.Click{Kind: sheet.ZoneUpdateButton, ID: "upgrade"}, snap)
	if len(btnEff) != 1 {
		t.Fatalf("clicking ZoneUpdateButton returned %+v, want app.upgrade", btnEff)
	}
	if b, ok := btnEff[0].(page.Bound); !ok || b.Action != "app.upgrade" {
		t.Fatalf("clicking ZoneUpdateButton returned %#v, want page.Bound{Action: app.upgrade}", btnEff[0])
	}

	// 5. Clicking ZoneUpdateToggle collapses back to 1-line row and restores original card Y.
	toggleEff := p.Do(page.Click{Kind: sheet.ZoneUpdateToggle, ID: "toggle"}, snap)
	if len(toggleEff) != 0 {
		t.Fatalf("clicking ZoneUpdateToggle should not trigger upgrade, got %+v", toggleEff)
	}
	p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)
	if p.view.UpdateExpanded {
		t.Fatalf("expected UpdateExpanded=false after clicking ZoneUpdateToggle")
	}
	if p.view.Cards[0].Y != foldedCardY {
		t.Fatalf("expected cards to return to foldedY=%d after collapse, got %d", foldedCardY, p.view.Cards[0].Y)
	}
}
