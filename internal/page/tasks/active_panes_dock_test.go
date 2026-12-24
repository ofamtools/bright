package tasks

import (
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func TestActivePanesDockRendersNamePromptSummaryDurationAndPriority(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_active_panes_dock"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Ship Dock", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Audit Perf", "status": "todo", "priority": "p2", "level": 1}),
	}

	pNeed := domain.Record{
		Kind: "pane", ID: "p-need",
		CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
		Props: map[string]any{"title": "Approver", "harness": "claude", "runStatus": "needs_input", "alive": true, "taskId": "t2"},
	}
	pRun := domain.Record{
		Kind: "pane", ID: "p-run",
		CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-10 * time.Second),
		Props: map[string]any{"title": "Builder", "harness": "codex", "runStatus": "running", "alive": true, "taskId": "t1"},
	}
	pIdle := domain.Record{
		Kind: "pane", ID: "p-idle",
		CreatedAt: now.Add(-68 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
		Props: map[string]any{"title": "Shell Watch", "harness": "shell", "runStatus": "idle", "alive": true, "command": "go test ./..."},
	}
	pDead := domain.Record{
		Kind: "pane", ID: "p-dead",
		CreatedAt: now.Add(-2 * time.Hour),
		Props:     map[string]any{"title": "Old Exited", "harness": "claude", "runStatus": "exited", "alive": false, "taskId": "t1"},
	}
	s.panes = []page.Pane{
		{Record: pIdle},
		{Record: pDead, Task: "t1"},
		{Record: pRun, Task: "t1"},
		{Record: pNeed, Task: "t2"},
	}
	s.records["turn"] = []domain.Record{
		{
			Kind: "turn", ID: "tr-old", CreatedAt: now.Add(-10 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-run", "prompt": "Old prompt text", "status": "done"},
		},
		{
			Kind: "turn", ID: "tr-new", CreatedAt: now.Add(-4 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-run", "prompt": "Implement the active panes dock\nwith single-line summary", "status": "running"},
		},
		{
			Kind: "turn", ID: "tr-need", CreatedAt: now.Add(-45 * time.Second),
			Props: map[string]any{"taskId": "t2", "paneId": "p-need", "prompt": "Confirm schema migration before applying", "status": "needs_input"},
		},
	}

	pal := render.DefaultPalette()
	scr := renderScreen(p, s, 140, 36)
	plain := screenPlain(scr)

	// Header shows 3 live panes (excluding exited), needs input + running counts.
	hdrY, hdrRow := findRowContaining(scr, "Active Panes (3)")
	if hdrY < 0 {
		t.Fatalf("expected Active Panes (3) dock header at bottom:\n%s", plain)
	}
	if !strings.Contains(hdrRow, "1 needs input") || !strings.Contains(hdrRow, "1 running") {
		t.Fatalf("dock header missing status summary: %q", hdrRow)
	}
	dockLines := strings.Split(plain, "\n")[hdrY:]
	dockText := strings.Join(dockLines, "\n")
	if strings.Contains(dockText, "Old Exited") {
		t.Fatalf("exited pane must not appear in Active Panes dock:\n%s", dockText)
	}

	findInDock := func(needle string) (int, string) {
		lines := strings.Split(plain, "\n")
		for y := hdrY + 1; y < len(lines); y++ {
			if strings.Contains(lines[y], needle) {
				return y, lines[y]
			}
		}
		return -1, ""
	}
	// Priority order: needs_input -> running -> idle.
	yNeed, rowNeed := findInDock("Approver")
	yRun, rowRun := findInDock("Builder")
	yIdle, rowIdle := findInDock("Shell Watch")
	if !(hdrY < yNeed && yNeed < yRun && yRun < yIdle) {
		t.Fatalf("expected sorted dock rows hdr=%d < need=%d < run=%d < idle=%d:\n%s", hdrY, yNeed, yRun, yIdle, plain)
	}
	if !strings.Contains(rowNeed, "Confirm schema migration before applying") || !strings.Contains(rowNeed, "45s") {
		t.Fatalf("needs_input row missing prompt summary or duration: %q", rowNeed)
	}
	if !strings.Contains(rowRun, "Implement the active panes dock with single-line summary") || !strings.Contains(rowRun, "4m") {
		t.Fatalf("running row missing collapsed single-line latest prompt or 4m duration: %q", rowRun)
	}
	if !strings.Contains(rowRun, "Old prompt text") == false {
		t.Fatalf("running row must show latest prompt, not older turn: %q", rowRun)
	}
	if !strings.Contains(rowIdle, "go test ./...") || !strings.Contains(rowIdle, "1h08m") {
		t.Fatalf("idle shell row missing command fallback or 1h08m uptime: %q", rowIdle)
	}

	// Unfocused dock must NEVER paint pal.Focus or pal.FocusBg.
	for y := hdrY; y < 36; y++ {
		if rowHasColor(scr, y, 0, 140, pal.Focus) || rowHasColor(scr, y, 0, 140, pal.FocusBg) {
			t.Fatalf("unfocused dock row y=%d must not use Focus colors:\n%s", y, plain)
		}
	}

	// Distinct styling: pane name uses bold Cyan (agent) / Violet (shell), prompt summary uses TextDim.
	builderIdx := strings.Index(rowRun, "Builder")
	promptIdx := strings.Index(rowRun, "Implement")
	if builderIdx < 0 || promptIdx < 0 {
		t.Fatalf("could not locate Builder / Implement in %q", rowRun)
	}
	builderX := runewidth.StringWidth(rowRun[:builderIdx])
	promptX := runewidth.StringWidth(rowRun[:promptIdx])
	if cell := scr.CellAt(builderX, yRun); cell.FG != pal.Cyan || cell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("pane name cell at x=%d = {FG:%v Attrs:%v}, want bold Cyan (%v)", builderX, cell.FG, cell.Attrs, pal.Cyan)
	}
	if cell := scr.CellAt(promptX, yRun); cell.FG != pal.TextDim {
		t.Fatalf("prompt summary cell at x=%d FG = %v, want TextDim (%v)", promptX, cell.FG, pal.TextDim)
	}
}

func TestActivePanesDockFocusCollapseAndJumpToTaskThreadOrAgents(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	s.flags["ui.tasks_active_panes_dock"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "First Task", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Target Task", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t3", map[string]any{"title": "No Turns Task", "status": "in_progress", "priority": "p2", "level": 1}),
	}
	pWithThread := domain.Record{
		Kind: "pane", ID: "p-thread",
		CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-10 * time.Second),
		Props: map[string]any{"title": "Thread Worker", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t2"},
	}
	pNoTurn := domain.Record{
		Kind: "pane", ID: "p-noturn",
		CreatedAt: now.Add(-4 * time.Minute), UpdatedAt: now.Add(-20 * time.Second),
		Props: map[string]any{"title": "Fresh Worker", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t3"},
	}
	pStandalone := domain.Record{
		Kind: "pane", ID: "p-solo",
		CreatedAt: now.Add(-3 * time.Minute), UpdatedAt: now.Add(-30 * time.Second),
		Props: map[string]any{"title": "Solo Pane", "harness": "claude", "runStatus": "idle", "alive": true},
	}
	s.panes = []page.Pane{
		{Record: pWithThread, Task: "t2"},
		{Record: pNoTurn, Task: "t3"},
		{Record: pStandalone},
	}
	s.records["turn"] = []domain.Record{
		{
			Kind: "turn", ID: "tr-other", CreatedAt: now.Add(-2 * time.Minute),
			Props: map[string]any{"taskId": "t2", "paneId": "p-other", "prompt": "Earlier pane", "response": "Done", "status": "done"},
		},
		{
			Kind: "turn", ID: "tr-target", CreatedAt: now.Add(-1 * time.Minute),
			Props: map[string]any{"taskId": "t2", "paneId": "p-thread", "prompt": "Build the active panes dock", "response": "Working on it", "status": "running"},
		},
	}

	// Start focused on t1 in outliner.
	if f := p.Facts(s); f.Focused.ID != "t1" || f.Extra["dockFocus"] == "true" {
		t.Fatalf("initial focus = %+v extra=%+v, want t1 outliner", f.Focused.Ref(), f.Extra)
	}

	// ctrl+w j focuses the Active Panes dock.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	fDock := p.Facts(s)
	if fDock.Extra["dockFocus"] != "true" || fDock.Focused.Kind != "pane" || fDock.Focused.ID != "p-thread" {
		t.Fatalf("after ctrl+w j: focused=%s extra=%+v, want pane:p-thread", fDock.Focused.Ref(), fDock.Extra)
	}

	// Exclusive focus: dock focused row uses pal.Focus, outliner and hub do NOT.
	pal := render.DefaultPalette()
	scr := renderScreen(p, s, 140, 36)
	hdrY, _ := findRowContaining(scr, "Active Panes (3)")
	if hdrY <= 2 {
		t.Fatalf("unexpected dock hdrY=%d", hdrY)
	}
	for y := 1; y < hdrY; y++ {
		if rowHasColor(scr, y, 0, 140, pal.Focus) || rowHasColor(scr, y, 0, 140, pal.FocusBg) {
			t.Fatalf("upper row y=%d must not hold Focus colors while dock is focused", y)
		}
	}
	if !rowHasColor(scr, hdrY+1, 0, 140, pal.Focus) {
		t.Fatalf("focused dock row y=%d must paint pal.Focus", hdrY+1)
	}

	// Collapse (z/c) shrinks dock to 1 line and re-expands on enter.
	p.Do(page.Command{Name: "dock_toggle_collapse"}, s)
	if f := p.Facts(s); f.Extra["dockCollapsed"] != "true" {
		t.Fatalf("expected dockCollapsed=true, got %+v", f.Extra)
	}
	scrCol := renderScreen(p, s, 140, 36)
	colY, colRow := findRowContaining(scrCol, "▸ Active Panes (3)")
	if colY != 35 {
		t.Fatalf("collapsed dock should occupy only the single bottom row (35), got y=%d (%q)", colY, colRow)
	}
	p.Do(page.Command{Name: "dock_activate"}, s) // enter expands collapsed dock first
	if f := p.Facts(s); f.Extra["dockCollapsed"] == "true" || f.Extra["dockFocus"] != "true" {
		t.Fatalf("enter on collapsed dock should expand it and keep focus, got %+v", f.Extra)
	}

	// Enter on p-thread jumps to task t2 + Hub Thread tab + focuses p-thread's turn!
	p.Do(page.Command{Name: "dock_activate"}, s)
	fJump := p.Facts(s)
	if fJump.Extra["dockFocus"] == "true" || fJump.Extra["hubFocus"] != "true" || fJump.Extra["threads"] != "true" {
		t.Fatalf("enter on pane with task+thread must focus Hub Thread tab, got %+v", fJump.Extra)
	}
	if fJump.Extra["task"] != "t2" || fJump.Focused.Kind != "turn" || fJump.Focused.ID != "tr-target" {
		t.Fatalf("expected task=t2 focused=turn:tr-target, got task=%q focused=%s", fJump.Extra["task"], fJump.Focused.Ref())
	}

	// ctrl+w j from Hub -> ctrl+w k returns to Hub!
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if f := p.Facts(s); f.Extra["dockFocus"] != "true" {
		t.Fatalf("expected dockFocus from Hub")
	}
	p.Do(page.Window{Step: -1, Vertical: true}, s)
	if f := p.Facts(s); f.Extra["dockFocus"] == "true" || f.Extra["hubFocus"] != "true" {
		t.Fatalf("ctrl+w k should return to Hub, got %+v", f.Extra)
	}

	// Enter on p-noturn (task t3, no turns yet) focuses t3 + Hub Panes tab + pane:p-noturn.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "p-noturn" {
		t.Fatalf("expected p-noturn selected at index 1, got %s", f.Focused.Ref())
	}
	p.Do(page.Command{Name: "dock_activate"}, s)
	fPaneJump := p.Facts(s)
	if fPaneJump.Extra["task"] != "t3" || fPaneJump.Extra["hubFocus"] != "true" || fPaneJump.Focused.Kind != "pane" || fPaneJump.Focused.ID != "p-noturn" {
		t.Fatalf("expected task=t3 focused=pane:p-noturn, got task=%q focused=%s extra=%+v", fPaneJump.Extra["task"], fPaneJump.Focused.Ref(), fPaneJump.Extra)
	}

	// v (dock_open_live) on any pane jumps directly to live pane on Agents.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	effLive := p.Do(page.Command{Name: "dock_open_live"}, s)
	if len(effLive) != 1 {
		t.Fatalf("dock_open_live effects = %#v, want 1 Attach", effLive)
	}
	if at, ok := effLive[0].(page.Attach); !ok || at.Pane != "p-noturn" || !at.OnAgents {
		t.Fatalf("dock_open_live = %#v, want Attach{Pane:p-noturn OnAgents:true}", effLive[0])
	}

	// Enter on standalone pane (no task) also jumps directly to live pane on Agents.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	p.Do(page.Select{Index: 2}, s)
	effSolo := p.Do(page.Command{Name: "dock_activate"}, s)
	if len(effSolo) != 1 {
		t.Fatalf("standalone dock_activate effects = %#v, want 1 Attach", effSolo)
	}
	if at, ok := effSolo[0].(page.Attach); !ok || at.Pane != "p-solo" || !at.OnAgents {
		t.Fatalf("standalone dock_activate = %#v, want Attach{Pane:p-solo OnAgents:true}", effSolo[0])
	}

	// Opt-out via ui.tasks_active_panes_dock=false hides dock completely.
	s.flags["ui.tasks_active_panes_dock"] = false
	scrOff := renderScreen(p, s, 140, 36)
	if strings.Contains(screenPlain(scrOff), "Active Panes") {
		t.Fatalf("ui.tasks_active_panes_dock=false must hide dock:\n%s", screenPlain(scrOff))
	}
}
