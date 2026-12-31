package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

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
	// Active running panes sort alphabetically: Fresh Worker (p-noturn) before Thread Worker (p-thread).
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	fDock := p.Facts(s)
	if fDock.Extra["dockFocus"] != "true" || fDock.Focused.Kind != "pane" || fDock.Focused.ID != "p-noturn" {
		t.Fatalf("after ctrl+w j: focused=%s extra=%+v, want pane:p-noturn", fDock.Focused.Ref(), fDock.Extra)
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

	// Enter on p-thread (index 1) jumps to task t2 + Hub Thread tab + focuses p-thread's turn!
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "p-thread" {
		t.Fatalf("expected p-thread selected at index 1, got %s", f.Focused.Ref())
	}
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

	// Enter on p-noturn (index 0, task t3, no turns yet) focuses t3 + Hub Panes tab + pane:p-noturn.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	p.Do(page.Select{Index: 0}, s)
	if f := p.Facts(s); f.Focused.ID != "p-noturn" {
		t.Fatalf("expected p-noturn selected at index 0, got %s", f.Focused.Ref())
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

func dockRowNames(scr *render.Screen) []string {
	hdrY, _ := findRowContaining(scr, "Active Panes (")
	if hdrY < 0 {
		return nil
	}
	lines := strings.Split(screenPlain(scr), "\n")
	var out []string
	for y := hdrY + 1; y < len(lines); y++ {
		if ln := strings.TrimSpace(lines[y]); ln != "" {
			out = append(out, lines[y])
		}
	}
	return out
}

func TestActivePanesDockActiveAlphabeticalNeverJumps(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_active_panes_dock"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Active Work", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	s.panes = []page.Pane{
		{Record: domain.Record{
			Kind: "pane", ID: "p-zeta",
			CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-1 * time.Second),
			Props: map[string]any{"title": "Zeta", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-alpha",
			CreatedAt: now.Add(-40 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
			Props: map[string]any{"title": "Alpha", "harness": "codex", "runStatus": "running", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
	}
	s.records["turn"] = []domain.Record{
		{
			Kind: "turn", ID: "tr-alpha", CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-alpha", "prompt": "Alpha task", "status": "running"},
		},
		{
			Kind: "turn", ID: "tr-zeta-1", CreatedAt: now.Add(-30 * time.Second), UpdatedAt: now.Add(-1 * time.Second),
			Props: map[string]any{"taskId": "t1", "paneId": "p-zeta", "prompt": "Zeta streaming output", "status": "running"},
		},
	}

	rows := dockRowNames(renderScreen(p, s, 140, 36))
	if len(rows) != 2 || !strings.Contains(rows[0], "Alpha") || !strings.Contains(rows[1], "Zeta") {
		t.Fatalf("expected active panes alphabetically [Alpha, Zeta], got:\n%s", strings.Join(rows, "\n"))
	}

	// Advance time and give Zeta an even newer pane UpdatedAt and a fresh turn; order must stay [Alpha, Zeta].
	s.now = now.Add(15 * time.Second)
	s.version++
	s.panes[0].Record.UpdatedAt = s.now
	s.records["turn"] = append(s.records["turn"], domain.Record{
		Kind: "turn", ID: "tr-zeta-2", CreatedAt: s.now.Add(-2 * time.Second), UpdatedAt: s.now,
		Props: map[string]any{"taskId": "t1", "paneId": "p-zeta", "prompt": "Zeta newer prompt", "status": "running"},
	})
	rowsAfter := dockRowNames(renderScreen(p, s, 140, 36))
	if len(rowsAfter) != 2 || !strings.Contains(rowsAfter[0], "Alpha") || !strings.Contains(rowsAfter[1], "Zeta") {
		t.Fatalf("active panes jumped after Zeta tick; want [Alpha, Zeta], got:\n%s", strings.Join(rowsAfter, "\n"))
	}
}

func TestActivePanesDockIdleSortedByLastPromptIgnoringFocusAndPaneUpdatedAt(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_active_panes_dock"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Idle Check", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	// p-focused was focused/entered live mode 2s ago, pane created 4d16h ago, last prompt 2h ago.
	// p-recent was not focused since yesterday, pane created 3d2h ago, last prompt 5m ago.
	s.panes = []page.Pane{
		{Record: domain.Record{
			Kind: "pane", ID: "p-focused",
			CreatedAt: now.Add(-(4*24 + 16) * time.Hour), UpdatedAt: now.Add(-2 * time.Second),
			Props: map[string]any{"title": "Focused Idle", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-recent",
			CreatedAt: now.Add(-(3*24 + 2) * time.Hour), UpdatedAt: now.Add(-24 * time.Hour),
			Props: map[string]any{"title": "Recent Prompt Idle", "harness": "codex", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
	}
	s.records["turn"] = []domain.Record{
		{
			Kind: "turn", ID: "tr-focused", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-1 * time.Second),
			Props: map[string]any{"taskId": "t1", "paneId": "p-focused", "prompt": "Old prompt from two hours ago", "status": "done"},
		},
		{
			Kind: "turn", ID: "tr-recent", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-recent", "prompt": "Fresh prompt five minutes ago", "status": "done"},
		},
	}

	rows := dockRowNames(renderScreen(p, s, 140, 36))
	if len(rows) != 2 {
		t.Fatalf("expected 2 dock rows, got %d:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[0], "Recent Prompt Idle") || !strings.Contains(rows[0], "5m") {
		t.Fatalf("row 0 must be Recent Prompt Idle with 5m relative prompt time, got %q", rows[0])
	}
	if strings.Contains(rows[0], "3d") {
		t.Fatalf("row 0 must not show pane.CreatedAt uptime (3d), got %q", rows[0])
	}
	if !strings.Contains(rows[1], "Focused Idle") || !strings.Contains(rows[1], "2h00m") {
		t.Fatalf("row 1 must be Focused Idle with 2h00m relative prompt time, got %q", rows[1])
	}
	if strings.Contains(rows[1], "4d") {
		t.Fatalf("row 1 must not show pane.CreatedAt uptime (4d), got %q", rows[1])
	}
}

func TestActivePanesDockPromptlessTurnsIgnoredAndUnpromptedIdleOrder(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_active_panes_dock"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Promptless Test", "status": "todo", "priority": "p1", "level": 1}),
	}
	s.panes = []page.Pane{
		{Record: domain.Record{
			Kind: "pane", ID: "p-shell-z",
			CreatedAt: now.Add(-68 * time.Minute), UpdatedAt: now.Add(-1 * time.Second),
			Props: map[string]any{"title": "Zed Shell", "harness": "shell", "runStatus": "idle", "alive": true, "command": "tail -f app.log"},
		}},
		{Record: domain.Record{
			Kind: "pane", ID: "p-shell-a",
			CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
			Props: map[string]any{"title": "Alpha Shell", "harness": "shell", "runStatus": "idle", "alive": true, "command": "zsh"},
		}},
		{Record: domain.Record{
			Kind: "pane", ID: "p-prompted-old",
			CreatedAt: now.Add(-24 * time.Hour), UpdatedAt: now.Add(-1 * time.Second),
			Props: map[string]any{"title": "Heartbeat Pane", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-prompted-new",
			CreatedAt: now.Add(-24 * time.Hour), UpdatedAt: now.Add(-5 * time.Hour),
			Props: map[string]any{"title": "Newer Prompt Pane", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
	}
	s.records["turn"] = []domain.Record{
		{
			Kind: "turn", ID: "tr-old-real", CreatedAt: now.Add(-90 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-prompted-old", "prompt": "Real earlier prompt", "status": "done"},
		},
		{
			// Newer promptless system/heartbeat turn on p-prompted-old must NOT bump it above p-prompted-new
			// or overwrite the summary/relative time of "Real earlier prompt".
			Kind: "turn", ID: "tr-heartbeat", CreatedAt: now.Add(-10 * time.Second),
			Props: map[string]any{"taskId": "t1", "paneId": "p-prompted-old", "prompt": "   ", "title": "System heartbeat", "status": "done"},
		},
		{
			Kind: "turn", ID: "tr-newer-real", CreatedAt: now.Add(-15 * time.Minute),
			Props: map[string]any{"taskId": "t1", "paneId": "p-prompted-new", "prompt": "Newer real prompt", "status": "done"},
		},
	}

	rows := dockRowNames(renderScreen(p, s, 140, 36))
	if len(rows) != 4 {
		t.Fatalf("expected 4 dock rows, got %d:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	// Prompted idle panes first (newest prompt time first): Newer Prompt Pane (15m), Heartbeat Pane (1h30m).
	// Unprompted idle panes below them in stable alphabetical order: Alpha Shell (3h00m), Zed Shell (1h08m).
	if !strings.Contains(rows[0], "Newer Prompt Pane") || !strings.Contains(rows[0], "15m") {
		t.Fatalf("row 0 want Newer Prompt Pane (15m), got %q", rows[0])
	}
	if !strings.Contains(rows[1], "Heartbeat Pane") || !strings.Contains(rows[1], "Real earlier prompt") || !strings.Contains(rows[1], "1h30m") {
		t.Fatalf("row 1 want Heartbeat Pane with 'Real earlier prompt' and 1h30m (ignoring promptless heartbeat), got %q", rows[1])
	}
	if strings.Contains(rows[1], "System heartbeat") || strings.Contains(rows[1], "10s") {
		t.Fatalf("row 1 leaked promptless turn summary or timestamp: %q", rows[1])
	}
	if !strings.Contains(rows[2], "Alpha Shell") || !strings.Contains(rows[2], "3h00m") {
		t.Fatalf("row 2 want unprompted Alpha Shell (3h00m), got %q", rows[2])
	}
	if !strings.Contains(rows[3], "Zed Shell") || !strings.Contains(rows[3], "1h08m") {
		t.Fatalf("row 3 want unprompted Zed Shell (1h08m), got %q", rows[3])
	}
}

func TestActivePanesDockOptOutLegacyRecencySort(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_active_panes_dock"] = true
	s.flags["ui.tasks_dock_stable_active_sort"] = false

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Legacy Sort", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	s.panes = []page.Pane{
		{Record: domain.Record{
			Kind: "pane", ID: "p-alpha",
			CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
			Props: map[string]any{"title": "Alpha", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-zeta",
			CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-5 * time.Second),
			Props: map[string]any{"title": "Zeta", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
	}

	rows := dockRowNames(renderScreen(p, s, 140, 36))
	if len(rows) != 2 || !strings.Contains(rows[0], "Zeta") || !strings.Contains(rows[1], "Alpha") {
		t.Fatalf("with ui.tasks_dock_stable_active_sort=false, want legacy recency [Zeta, Alpha], got:\n%s", strings.Join(rows, "\n"))
	}
}

func TestActivePanesDockStatusAndConversationGutter(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	s.now = now
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_active_panes_dock"] = true
	s.flags["ui.tasks_dock_gutter"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Dock Gutter", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	s.panes = []page.Pane{
		{Record: domain.Record{
			Kind: "pane", ID: "p-ask",
			CreatedAt: now.Add(-15 * time.Minute),
			Props:     map[string]any{"title": "Asker", "harness": "claude", "runStatus": "needs_input", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-run",
			CreatedAt: now.Add(-10 * time.Minute),
			Props:     map[string]any{"title": "Worker", "harness": "codex", "runStatus": "running", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-unread",
			CreatedAt: now.Add(-20 * time.Minute),
			Props:     map[string]any{"title": "Reviewer", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-replied",
			CreatedAt: now.Add(-30 * time.Minute),
			Props:     map[string]any{"title": "Finisher", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1"},
		}, Task: "t1"},
		{Record: domain.Record{
			Kind: "pane", ID: "p-shell",
			CreatedAt: now.Add(-40 * time.Minute),
			Props:     map[string]any{"title": "Shell", "harness": "shell", "runStatus": "idle", "alive": true, "command": "zsh"},
		}},
	}
	s.records["turn"] = []domain.Record{
		{Kind: "turn", ID: "tr-ask-1", CreatedAt: now.Add(-5 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-ask", "prompt": "Need your call", "status": "needs_input"}},
		{Kind: "turn", ID: "tr-run-1", CreatedAt: now.Add(-4 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-run", "prompt": "Build gutter", "status": "running"}},
		{Kind: "turn", ID: "tr-run-2", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-run", "prompt": "Add tests", "status": "working", "unread": true}},
		{Kind: "turn", ID: "tr-unr-1", CreatedAt: now.Add(-3 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-unread", "prompt": "Audit diff", "response": "2 findings ready", "unread": true, "status": "done"}},
		{Kind: "turn", ID: "tr-rep-1", CreatedAt: now.Add(-8 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-replied", "prompt": "Format code", "response": "Formatted cleanly", "unread": false, "status": "done"}},
	}
	s.records["decision"] = []domain.Record{
		{Kind: "decision", ID: "dec-1", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{"taskId": "t1", "paneId": "p-ask", "title": "Ship now?", "status": "open"}},
	}

	pal := render.DefaultPalette()
	scr := renderScreen(p, s, 140, 36)
	hdrY, hdrRow := findRowContaining(scr, "Active Panes (5)")
	if hdrY < 0 {
		t.Fatalf("missing dock header:\n%s", screenPlain(scr))
	}
	if !strings.Contains(hdrRow, "1 unread") || !strings.Contains(hdrRow, "1?") {
		t.Fatalf("dock header missing unread/ask counts: %q", hdrRow)
	}

	plainLines := strings.Split(screenPlain(scr), "\n")
	findDockRow := func(name string) (int, string) {
		for y := hdrY + 1; y < len(plainLines); y++ {
			if strings.Contains(plainLines[y], name) {
				return y, plainLines[y]
			}
		}
		return -1, ""
	}

	yAsk, rowAsk := findDockRow("Asker")
	yRun, rowRun := findDockRow("Worker")
	yUnr, rowUnr := findDockRow("Reviewer")
	yRep, rowRep := findDockRow("Finisher")
	yShl, rowShl := findDockRow("Shell")
	for _, tc := range []struct {
		name     string
		y        int
		row      string
		bar      rune
		wantSub  string
		wantCol  int
		wantRune rune
	}{
		{"Asker", yAsk, rowAsk, '┃', "≡1", 4, '?'},
		{"Worker", yRun, rowRun, '▎', "≡2", 4, '…'},
		{"Reviewer", yUnr, rowUnr, '▎', "≡1", 4, '●'},
		{"Finisher", yRep, rowRep, '▏', "≡1", 4, '✓'},
		{"Shell", yShl, rowShl, '▏', "│", 4, '·'},
	} {
		if tc.y < 0 {
			t.Fatalf("missing dock row for %s", tc.name)
		}
		if got := scr.CellAt(0, tc.y).Rune; got != tc.bar {
			t.Errorf("%s left rail = %q, want %q (row=%q)", tc.name, got, tc.bar, tc.row)
		}
		if got := scr.CellAt(tc.wantCol, tc.y).Rune; got != tc.wantRune {
			t.Errorf("%s conversation glyph at x=%d = %q, want %q (row=%q)", tc.name, tc.wantCol, got, tc.wantRune, tc.row)
		}
		if !strings.Contains(tc.row, tc.wantSub) || !strings.Contains(tc.row, "│") {
			t.Errorf("%s dock gutter missing %q or │ separator: %q", tc.name, tc.wantSub, tc.row)
		}
		if rowHasColor(scr, tc.y, 0, 140, pal.Focus) || rowHasColor(scr, tc.y, 0, 140, pal.FocusBg) {
			t.Errorf("unfocused dock row %s must never use Focus colors", tc.name)
		}
	}

	// Verify pane names stay strictly column-aligned across every row in the dock.
	askNameX := runewidth.StringWidth(rowAsk[:strings.Index(rowAsk, "Asker")])
	for _, pair := range []struct{ name, row string }{
		{"Worker", rowRun}, {"Reviewer", rowUnr}, {"Finisher", rowRep}, {"Shell", rowShl},
	} {
		gotX := runewidth.StringWidth(pair.row[:strings.Index(pair.row, pair.name)])
		if gotX != askNameX {
			t.Errorf("pane name %q starts at x=%d, want aligned x=%d", pair.name, gotX, askNameX)
		}
	}

	// Verify indicators are recorded for g ? Indicators Help.
	scrRec := render.NewScreen(140, 36)
	scrRec.BeginFrame(pal.Bg)
	scrRec.SetIndicatorRecording(true)
	p.Do(page.Settle{W: 140, H: 36}, s)
	p.Draw(page.Canvas{Screen: scrRec, Area: render.Rect{X: 0, Y: 0, W: 140, H: 36}, Palette: pal, Live: true}, s)
	seenInd := map[string]bool{}
	for _, ind := range scrRec.SnapshotIndicators() {
		seenInd[ind.Key] = true
	}
	for _, wantKey := range []string{"badge:open_questions", "badge:unread", "dock:conversation_pending", "dock:conversation_replied", "dock:conversation_turns"} {
		if !seenInd[wantKey] {
			t.Errorf("expected recorded dock indicator %q for g ? help", wantKey)
		}
	}

	// Opt-out via ui.tasks_dock_gutter=false removes the gutter rail, conversation glyphs, and │ separator.
	s.flags["ui.tasks_dock_gutter"] = false
	scrOff := renderScreen(p, s, 140, 36)
	offLines := strings.Split(screenPlain(scrOff), "\n")
	offHdrY, _ := findRowContaining(scrOff, "Active Panes (5)")
	for y := offHdrY + 1; y < len(offLines); y++ {
		if strings.Contains(offLines[y], "Reviewer") {
			if strings.Contains(offLines[y], "│") || strings.Contains(offLines[y], "≡1") {
				t.Errorf("ui.tasks_dock_gutter=false should hide conversation gutter, got %q", offLines[y])
			}
			if got := scrOff.CellAt(0, y).Rune; got == '▎' || got == '┃' || got == '▏' {
				t.Errorf("ui.tasks_dock_gutter=false should hide left status rail, got %q", got)
			}
		}
	}
}

func TestActivePanesDockAutoMarkReadAndOptOut(t *testing.T) {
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
	}
	paneRec := domain.Record{
		Kind: "pane", ID: "p-read",
		CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
		Props: map[string]any{"title": "Worker", "harness": "claude", "runStatus": "idle", "alive": true, "taskId": "t1", "unread": true},
	}
	s.panes = []page.Pane{{Record: paneRec, Task: "t1"}}
	s.records["pane"] = []domain.Record{paneRec}
	s.records["turn"] = []domain.Record{{
		Kind: "turn", ID: "tr-done", CreatedAt: now.Add(-2 * time.Minute),
		Props: map[string]any{"taskId": "t1", "paneId": "p-read", "harness": "claude", "status": "done", "unread": true, "prompt": "Hi", "response": "Done"},
	}}

	hasTurnPatch := func(effs []page.Effect) bool {
		for _, e := range effs {
			if pt, ok := e.(page.Patch); ok && pt.Ref == (domain.Ref{Kind: "turn", ID: "tr-done"}) && pt.Props["unread"] == false {
				return true
			}
		}
		return false
	}

	// Focus dock and press v (dock_open_live) -> Attach + unread=false patch.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if eff := p.Do(page.Command{Name: "dock_open_live"}, s); len(eff) < 2 || !hasTurnPatch(eff) {
		t.Fatalf("dock_open_live should attach and mark finished turn read, got %#v", eff)
	}

	// Focus dock and press enter (dock_activate) -> jumps to thread and marks finished turn read.
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if eff := p.Do(page.Command{Name: "dock_activate"}, s); !hasTurnPatch(eff) {
		t.Fatalf("dock_activate should mark finished turn read, got %#v", eff)
	}

	// Opt-outs suppress read patches.
	s.flags[domain.LivePaneAutoReadSetting] = false
	s.flags[domain.ViewAutoReadSetting] = false
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if eff := p.Do(page.Command{Name: "dock_open_live"}, s); hasTurnPatch(eff) {
		t.Fatalf("ui.live_pane_auto_read=false must suppress read patch, got %#v", eff)
	}
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if eff := p.Do(page.Command{Name: "dock_activate"}, s); hasTurnPatch(eff) {
		t.Fatalf("ui.view_auto_read=false must suppress read patch, got %#v", eff)
	}
}
