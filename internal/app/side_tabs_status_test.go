package app

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
)

func findSideRowY(t *testing.T, u *pageTabsUI, sideW int, needle string) int {
	t.Helper()
	lines := strings.Split(u.side(sideW), "\n")
	for y, line := range lines {
		if strings.Contains(line, needle) {
			return y
		}
	}
	t.Fatalf("nav row containing %q not found in sidebar:\n%s", needle, u.side(sideW))
	return -1
}

func sideRowCells(u *pageTabsUI, y, w int) []vt.Cell {
	out := make([]vt.Cell, w)
	for x := range w {
		out[x] = u.a.screen.CellAt(x, y)
	}
	return out
}

func rowTextFromCells(cells []vt.Cell) string {
	var b strings.Builder
	for _, c := range cells {
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return b.String()
}

func TestNavActivitySettingsRegisteredInAppearanceCategory(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	for _, id := range []string{domain.NavActivityAnimationSetting, domain.NavStatusGutterSetting} {
		rec := u.get("setting", id)
		if rec.StringProp("category") != "appearance" {
			t.Errorf("%s category = %q, want %q", id, rec.StringProp("category"), "appearance")
		}
		if !rec.BoolProp("value") {
			t.Errorf("%s default value = false, want true", id)
		}
		if rec.StringProp("valueType") != "bool" {
			t.Errorf("%s valueType = %q, want bool", id, rec.StringProp("valueType"))
		}
	}
}

func TestNavActivityAnimatesActivePipelinesAndPanesAndHonorsOptOut(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.a.switchPage(pageFocus)
	u.screen()

	// Idle state: no active nav items -> tickNavActivity does zero work.
	if u.a.navAnim.active() {
		t.Fatal("navAnim should be idle when no page has active work")
	}
	var out bytes.Buffer
	u.a.tickNavActivity(&out, time.Now().Add(time.Second))
	if out.Len() != 0 {
		t.Fatalf("idle tickNavActivity wrote %d bytes, want 0", out.Len())
	}

	// Activate a running pipeline and a running pane.
	u.add("run", "run-live", map[string]any{"title": "Deploy", "pipelineId": "pipe-tdd-7step", "status": "running"})
	u.mux.add("p-live", "Builder", "", "running")
	u.a.refreshCacheIfNeeded()
	u.screen()

	if !u.a.navAnim.active() {
		t.Fatal("navAnim should be active when a pipeline and pane are running")
	}

	sideW := u.a.sideTabsWidth(180)
	pal := u.a.ui.currentPalette()
	pipeY := findSideRowY(t, u, sideW, "Pipelines")
	paneY := findSideRowY(t, u, sideW, "Panes")

	beforePipe := sideRowCells(u, pipeY, sideW-1)
	beforePane := sideRowCells(u, paneY, sideW-1)

	// Verify animation advances foreground shimmer across time frames without touching pal.Focus or label text.
	changedPipe, changedPane := false, false
	now := time.Now()
	for range 8 {
		now = now.Add(navAnimGap * 2)
		out.Reset()
		u.a.tickNavActivity(&out, now)
		if out.Len() == 0 {
			t.Fatal("active tickNavActivity produced no output")
		}
		afterPipe := sideRowCells(u, pipeY, sideW-1)
		afterPane := sideRowCells(u, paneY, sideW-1)
		if rowTextFromCells(afterPipe) != rowTextFromCells(beforePipe) {
			t.Fatalf("animation altered Pipelines text: got %q, want %q", rowTextFromCells(afterPipe), rowTextFromCells(beforePipe))
		}
		for _, c := range append(afterPipe, afterPane...) {
			if c.FG == pal.Focus {
				t.Fatalf("active nav animation must never use exclusive pal.Focus (%v)", pal.Focus)
			}
		}
		for i := range afterPipe {
			if afterPipe[i].FG != beforePipe[i].FG {
				changedPipe = true
			}
		}
		for i := range afterPane {
			if afterPane[i].FG != beforePane[i].FG {
				changedPane = true
			}
		}
		beforePipe, beforePane = afterPipe, afterPane
	}
	if !changedPipe || !changedPane {
		t.Fatalf("expected active nav shimmer to animate FG over time: pipe=%t pane=%t", changedPipe, changedPane)
	}

	// Opt-out ui.nav_activity_animation=false disables animation and stops ticking.
	u.set("setting", domain.NavActivityAnimationSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.screen()
	if u.a.navAnim.active() {
		t.Fatal("navAnim should be inactive when ui.nav_activity_animation=false")
	}
	staticBefore := sideRowCells(u, pipeY, sideW-1)
	out.Reset()
	u.a.tickNavActivity(&out, now.Add(time.Second))
	if out.Len() != 0 {
		t.Fatalf("tickNavActivity wrote %d bytes while ui.nav_activity_animation=false", out.Len())
	}
	staticAfter := sideRowCells(u, pipeY, sideW-1)
	for i := range staticBefore {
		if staticBefore[i] != staticAfter[i] {
			t.Fatalf("cell %d changed while ui.nav_activity_animation=false", i)
		}
	}
}

func TestNavStatusGutterWaitingDoneAndActiveCoexistence(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	// Disable the 5s new-decision row flash so steady-state waiting gutter color is inspected directly.
	u.set("setting", domain.DecisionMovementSetting, "value", false)
	u.a.switchPage(pageFocus)
	sideW := u.a.sideTabsWidth(180)
	gutterX := sideW - 3 // r.W = sideW - 1, end = r.W - 1, gutterX = end - 1
	pal := u.a.ui.currentPalette()

	// 1. Waiting items show amber waiting gutter glyph; Done with nothing active shows emerald done glyph.
	u.add("decision", "d-wait", map[string]any{"title": "Approve?", "status": "open", "choices": []any{"Yes", "No"}})
	u.add("run", "run-done", map[string]any{"title": "Shipped", "pipelineId": "pipe-tdd-7step", "status": "passed"})
	u.add("task", "t-done", map[string]any{"title": "Finished task", "status": "done"})
	u.a.refreshCacheIfNeeded()
	u.screen()

	decY := findSideRowY(t, u, sideW, "Decisions")
	pipeY := findSideRowY(t, u, sideW, "Pipelines")
	taskY := findSideRowY(t, u, sideW, "Tasks")

	decGutter := u.a.screen.CellAt(gutterX, decY)
	if string(decGutter.Rune) != navGutterWaitingGlyph || decGutter.FG != pal.Amber {
		t.Fatalf("Decisions waiting gutter = %q FG=%v, want %q Amber=%v", decGutter.Rune, decGutter.FG, navGutterWaitingGlyph, pal.Amber)
	}
	if decGutter.FG == pal.Focus {
		t.Fatal("waiting gutter must never use pal.Focus")
	}

	pipeGutter := u.a.screen.CellAt(gutterX, pipeY)
	if string(pipeGutter.Rune) != navGutterDoneGlyph || pipeGutter.FG != pal.Emerald {
		t.Fatalf("Pipelines done gutter (nothing active) = %q FG=%v, want %q Emerald=%v", pipeGutter.Rune, pipeGutter.FG, navGutterDoneGlyph, pal.Emerald)
	}
	taskGutter := u.a.screen.CellAt(gutterX, taskY)
	if string(taskGutter.Rune) != navGutterDoneGlyph || taskGutter.FG != pal.Emerald {
		t.Fatalf("Tasks done gutter (nothing active) = %q FG=%v, want %q Emerald=%v", taskGutter.Rune, taskGutter.FG, navGutterDoneGlyph, pal.Emerald)
	}

	// 2. When a pipeline becomes active (with done still present, nothing waiting),
	//    animation turns on AND the done gutter yields to blank space.
	u.add("run", "run-active", map[string]any{"title": "Running", "pipelineId": "pipe-tdd-7step", "status": "running"})
	u.a.refreshCacheIfNeeded()
	u.screen()

	if !u.a.navAnim.active() {
		t.Fatal("Pipelines should animate once a run is active")
	}
	pipeY = findSideRowY(t, u, sideW, "Pipelines")
	if got := u.a.screen.CellAt(gutterX, pipeY).Rune; got != ' ' && got != 0 {
		t.Fatalf("Pipelines done gutter should yield when active with nothing waiting, got %q", got)
	}

	// 3. Active + Waiting simultaneously: Pipelines animates AND shows amber waiting gutter!
	u.add("run", "run-paused", map[string]any{"title": "Needs review", "pipelineId": "pipe-tdd-7step", "status": "paused"})
	u.a.refreshCacheIfNeeded()
	u.screen()

	if !u.a.navAnim.active() {
		t.Fatal("Pipelines should still animate when both active and waiting")
	}
	pipeY = findSideRowY(t, u, sideW, "Pipelines")
	bothGutter := u.a.screen.CellAt(gutterX, pipeY)
	if string(bothGutter.Rune) != navGutterWaitingGlyph || bothGutter.FG != pal.Amber {
		t.Fatalf("active+waiting Pipelines gutter = %q FG=%v, want %q Amber=%v", bothGutter.Rune, bothGutter.FG, navGutterWaitingGlyph, pal.Amber)
	}

	// 4. Opt-out ui.nav_status_gutter=false hides both waiting and done gutter glyphs cleanly.
	u.set("setting", domain.NavStatusGutterSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.screen()

	sideText := u.side(sideW)
	if strings.Contains(sideText, navGutterWaitingGlyph) || strings.Contains(sideText, navGutterDoneGlyph) {
		t.Fatalf("ui.nav_status_gutter=false should hide status gutter glyphs:\n%s", sideText)
	}
}

func TestNavStatusGutterAndAnimationInFoldedSidebar(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	u.set("setting", domain.DecisionMovementSetting, "value", false)
	u.a.switchPage(pageFocus)
	u.add("decision", "d-fold", map[string]any{"title": "Fold?", "status": "open", "choices": []any{"A", "B"}})
	u.add("task", "t-fold-done", map[string]any{"title": "Done task", "status": "done"})
	u.add("run", "run-fold-live", map[string]any{"title": "Live run", "pipelineId": "pipe-tdd-7step", "status": "running"})
	u.a.refreshCacheIfNeeded()

	// Fold the sidebar cleanly.
	u.press("g", "|")
	u.wantWidth(foldedTabs)
	u.screen()

	pal := u.a.ui.currentPalette()
	// Locate rows by their shell tab hit zones so we verify hit zones stay intact too.
	decZone := findHitZone(t, u.a, "shell", "tab", "questions", -1)
	taskZone := findHitZone(t, u.a, "shell", "tab", "tasks", -1)
	pipeZone := findHitZone(t, u.a, "shell", "tab", "pipelines", -1)

	if c := u.a.screen.CellAt(0, decZone.Rect.Y); string(c.Rune) != navGutterWaitingGlyph || c.FG != pal.Amber {
		t.Fatalf("folded Decisions gutter = %q FG=%v, want %q Amber", c.Rune, c.FG, navGutterWaitingGlyph)
	}
	if c := u.a.screen.CellAt(0, taskZone.Rect.Y); string(c.Rune) != navGutterDoneGlyph || c.FG != pal.Emerald {
		t.Fatalf("folded Tasks done gutter = %q FG=%v, want %q Emerald", c.Rune, c.FG, navGutterDoneGlyph)
	}
	if !u.a.navAnim.active() {
		t.Fatal("folded active Pipelines row should still animate")
	}

	// Clicking the folded Pipelines hit zone still opens Pipelines cleanly.
	clickHitCenter(u.a, pipeZone)
	if !u.a.ui.onPage(pagePipelines) {
		t.Fatalf("clicking folded Pipelines row opened %s, want pipelines", u.a.ui.currentPage())
	}

	// Opt-out hides folded gutter glyphs cleanly.
	u.set("setting", domain.NavStatusGutterSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.screen()
	if c := u.a.screen.CellAt(0, decZone.Rect.Y); string(c.Rune) == navGutterWaitingGlyph {
		t.Fatal("folded waiting gutter stayed visible with ui.nav_status_gutter=false")
	}
}

func TestNavStatusCoverageAcrossDomains(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	u.mux.add("p-act", "Active Pane", "", "running")
	u.mux.add("p-wait", "Waiting Pane", "", "needs_input")
	u.mux.add("p-done", "Done Pane", "", "idle")
	u.add("run", "r-act", map[string]any{"title": "R1", "pipelineId": "pipe-tdd-7step", "status": "running"})
	u.add("run", "r-wait", map[string]any{"title": "R2", "pipelineId": "pipe-tdd-7step", "status": "paused"})
	u.add("run", "r-done", map[string]any{"title": "R3", "pipelineId": "pipe-tdd-7step", "status": "passed"})
	u.add("decision", "dec-1", map[string]any{"title": "Open", "status": "open", "choices": []any{"A", "B"}})
	u.add("decision", "dec-2", map[string]any{"title": "Answered", "status": "answered", "choices": []any{"A", "B"}, "answer": "A"})
	u.add("queue_entry", "qe-1", map[string]any{"title": "Taken", "state": domain.EntryTaken})
	u.add("queue_entry", "qe-2", map[string]any{"title": "Waits", "state": domain.EntryWaitsForYou})
	u.add("queue_entry", "qe-3", map[string]any{"title": "Done", "state": domain.EntryDone})
	u.add("release", "rel-1", map[string]any{"title": "v1", "state": domain.ReleaseAtWork})
	u.add("release", "rel-2", map[string]any{"title": "v2", "state": domain.ReleaseWaits})
	u.add("release", "rel-3", map[string]any{"title": "v3", "state": domain.ReleaseOut})
	u.add("lane", "ln-1", map[string]any{"title": "L1", "laneStatus": "running"})
	u.add("lane", "ln-2", map[string]any{"title": "L2", "laneStatus": "review"})
	u.add("lane", "ln-3", map[string]any{"title": "L3", "laneStatus": "merged"})
	u.add("task", "tk-1", map[string]any{"title": "T1", "status": "in_progress"})
	u.add("task", "tk-2", map[string]any{"title": "T2", "status": "blocked"})
	u.add("task", "tk-3", map[string]any{"title": "T3", "status": "done"})
	u.add("checklist_item", "ci-1", map[string]any{"title": "C1", "status": "in_progress"})
	u.add("checklist_item", "ci-2", map[string]any{"title": "C2", "status": "blocked"})
	u.add("checklist_item", "ci-3", map[string]any{"title": "C3", "checked": true})
	u.add("pr", "pr-1", map[string]any{"title": "PR1", "account": "me", "mine": true, "status": "open", "checksPending": 1})
	u.add("pr", "pr-2", map[string]any{"title": "PR2", "account": "me", "mine": true, "status": "merged"})
	u.a.refreshCacheIfNeeded()

	in := u.a.pageListInput(u.a.sideCounts(), false)
	want := map[string]domain.NavStatus{
		"by_pane":      {Active: 1, Waiting: 1, Done: 1},
		"agents":       {Active: 1, Waiting: 1, Done: 1},
		"pipelines":    {Active: 1, Waiting: 1, Done: 1},
		"questions":    {Active: 0, Waiting: 1, Done: 1},
		"queues":       {Active: 1, Waiting: 1, Done: 1},
		"coordination": {Active: 1, Waiting: 1, Done: 1},
		"releases":     {Active: 1, Waiting: 1, Done: 1},
		"lanes":        {Active: 1, Waiting: 1, Done: 1},
		"tasks":        {Active: 1, Waiting: 1, Done: 1},
		"checklists":   {Active: 1, Waiting: 1, Done: 1},
		"prs":          {Active: 1, Waiting: 0, Done: 1},
	}
	for id, exp := range want {
		got := in.NavStatuses[id]
		if got.Active < exp.Active || got.Waiting < exp.Waiting || got.Done < exp.Done {
			t.Errorf("NavStatuses[%q] = %+v, want at least %+v", id, got, exp)
		}
	}
}
