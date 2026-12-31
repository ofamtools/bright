package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
)

func renderFrameForMouse(a *App) {
	var sink bytes.Buffer
	a.RenderFrame(&sink)
}

func findHitZone(t *testing.T, a *App, scope, kind, id string, index int) render.HitZone {
	t.Helper()
	sw, sh := a.screen.Size()
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			for _, z := range a.screen.HitsAt(x, y) {
				if z.Scope != scope || z.Kind != kind {
					continue
				}
				if id != "" && z.ID != id {
					continue
				}
				if index >= 0 && z.Index != index {
					continue
				}
				return z
			}
		}
	}
	t.Fatalf("hit zone not found: scope=%q kind=%q id=%q index=%d", scope, kind, id, index)
	return render.HitZone{}
}

func clickHitCenter(a *App, z render.HitZone) {
	cx := z.Rect.X + z.Rect.W/2
	cy := z.Rect.Y + z.Rect.H/2
	clickAt(a, cx, cy)
}

// clickAt is a whole click: the button goes down and up.
func clickAt(a *App, x, y int) {
	a.HandleKeyForTest(keymap.MouseClick(x, y))
	a.HandleKeyForTest(keymap.Key{Name: "mouse:release", Mouse: keymap.MouseEvent{Kind: keymap.MouseRelease, X: x, Y: y}})
}

func TestMouseTopBarTabSwitching(t *testing.T) {
	h := newUI(t)
	a := h.a
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.NestedPaneNavSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.SetSize(160, 40)
	renderFrameForMouse(a)

	targets := []pageID{pageTasks, pageData, pageByPane, pageQuestions}
	for _, want := range targets {
		z := findHitZone(t, a, "shell", "tab", string(want), -1)
		clickHitCenter(a, z)
		if got := a.ui.currentPage(); got != want {
			t.Fatalf("after clicking tab %q, page = %q, want %q", want, got, want)
		}
		renderFrameForMouse(a)
	}
}

func TestMouseTopBarTabDetachesLivePTYAndSwitchesPage(t *testing.T) {
	a, _, m := newRealShellTestApp(t)
	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-mouse-pty",
		Title:   "Mouse PTY",
		Harness: "shell",
		Command: "sleep 10",
		Cols:    80,
		Rows:    16,
	})
	if err != nil {
		t.Fatalf("spawn pane: %v", err)
	}

	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.NestedPaneNavSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.PanesReplacesAgentsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.SetSize(160, 40)
	a.switchPage(pageAgents)
	a.refreshCacheIfNeeded()
	a.attachLivePane(info.ID)
	renderFrameForMouse(a)

	if a.ui.majorMode != "terminal" {
		t.Fatalf("expected majorMode=terminal while attached, got %q", a.ui.majorMode)
	}

	tasksTab := findHitZone(t, a, "shell", "tab", string(pageTasks), -1)
	clickHitCenter(a, tasksTab)

	if a.ui.majorMode == "terminal" {
		t.Fatalf("expected clicking top-bar tab to detach live PTY, still in terminal mode")
	}
	if _, attached := a.ui.attachedTerminal(); attached {
		t.Fatalf("expected no attached terminal after top-bar tab click")
	}
	if got := a.ui.currentPage(); got != pageTasks {
		t.Fatalf("page after tab click from live PTY = %q, want %q", got, pageTasks)
	}
}

func TestMouseQuestionsBadgeJumpsToQuestionsPage(t *testing.T) {
	ctx := context.Background()
	h := newUI(t)
	a := h.a
	a.SetSize(160, 40)

	_, err := h.st.Create(ctx, "question", "q-mouse-badge", map[string]any{
		"title":        "Ship mouse support?",
		"status":       "open",
		"questionKind": "decision",
		"direction":    "from_agent",
	})
	if err != nil {
		t.Fatalf("create question: %v", err)
	}
	a.refreshCacheIfNeeded()
	a.switchPage(pageTasks)
	renderFrameForMouse(a)

	badge := findHitZone(t, a, "shell", "badge", "questions", -1)
	clickHitCenter(a, badge)
	if got := a.ui.currentPage(); got != pageQuestions {
		t.Fatalf("page after clicking ? NQ badge = %q, want %q", got, pageQuestions)
	}
}

func TestMousePickerRowClickAndOutsideDismiss(t *testing.T) {
	h := newUI(t)
	a := h.a
	a.SetSize(140, 40)
	renderFrameForMouse(a)

	var picked picker.Item
	a.openPickerWith(picker.Ask{
		Title: "Pick Action",
		Items: []picker.Item{
			{ID: "opt-0", Label: "First Option"},
			{ID: "opt-1", Label: "Second Option"},
			{ID: "opt-2", Label: "Third Option"},
		},
		Insert: true,
	}, false, false, func(it picker.Item) {
		picked = it
	})
	renderFrameForMouse(a)

	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("expected overlayPicker open, got %q", a.ui.currentOverlay())
	}

	// Single click on row 2 moves selection to index 2 without closing.
	row2 := findHitZone(t, a, "modal", "item", "opt-2", 2)
	clickHitCenter(a, row2)
	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("single click should keep picker open, got overlay=%q", a.ui.currentOverlay())
	}
	p, ok := a.hosted.modal(overlayPicker)
	if !ok {
		t.Fatalf("picker modal missing from host")
	}
	if got := p.Facts(newPageSnapshot(a)).Cursor.At; got != 2 {
		t.Fatalf("picker cursor after clicking row 2 = %d, want 2", got)
	}
	if picked.ID != "" {
		t.Fatalf("single click should not confirm item, got picked=%+v", picked)
	}

	// Click outside overlayRect (below top bar) dismisses modal cleanly.
	rect := a.ui.currentOverlayRect()
	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("expected non-empty overlayRect, got %+v", rect)
	}
	outX := rect.X + rect.W + 1
	outY := rect.Y
	if outX >= 140 {
		outX = 139
		outY = 2
	}
	a.HandleKeyForTest(keymap.MouseClick(outX, outY))
	if a.ui.hasOverlay() {
		t.Fatalf("expected click outside modal rect to dismiss overlay, still open: %q", a.ui.currentOverlay())
	}

	// Re-open picker and double-click row 1 to confirm selection end-to-end.
	a.openPickerWith(picker.Ask{
		Title: "Pick Action",
		Items: []picker.Item{
			{ID: "opt-0", Label: "First Option"},
			{ID: "opt-1", Label: "Second Option"},
			{ID: "opt-2", Label: "Third Option"},
		},
		Insert: true,
	}, false, false, func(it picker.Item) {
		picked = it
	})
	renderFrameForMouse(a)

	row1 := findHitZone(t, a, "modal", "item", "opt-1", 1)
	clickHitCenter(a, row1)
	clickHitCenter(a, row1)
	if picked.ID != "opt-1" {
		t.Fatalf("double-click picked = %+v, want opt-1", picked)
	}
	if a.ui.hasOverlay() {
		t.Fatalf("expected double-click confirm to close picker, still open: %q", a.ui.currentOverlay())
	}
}

func TestMouseWheelScrollsTerminalAndStepsList(t *testing.T) {
	a, _, m := newRealShellTestApp(t)
	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-mouse-wheel",
		Title:   "Wheel Shell",
		Harness: "shell",
		Command: "i=1; while [ $i -le 80 ]; do echo WHEEL_$i; i=$((i+1)); done; sleep 10",
		Cols:    80,
		Rows:    12,
	})
	if err != nil {
		t.Fatalf("spawn pane: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText(info.ID)
		if strings.Contains(txt, "WHEEL_80") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.PanesReplacesAgentsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.SetSize(140, 32)
	a.ui.inspectorOpen = false
	a.switchPage(pageAgents)
	a.tell(pageAgents, agents.Zoom())
	a.refreshCacheIfNeeded()
	renderFrameForMouse(a)

	termHit := findHitZone(t, a, "term", "term", info.ID, -1)
	tx := termHit.Rect.X + termHit.Rect.W/2
	ty := termHit.Rect.Y + termHit.Rect.H/2
	a.HandleKeyForTest(keymap.MouseWheel(tx, ty, true))
	if got := a.terms.scroll(info.ID); got <= 0 {
		t.Fatalf("expected wheel up over terminal viewport to increase scrollback > 0, got %d", got)
	}

	// Wheel over a list page (Tasks) steps the cursor down then up.
	h := newUI(t)
	la := h.a
	la.SetSize(140, 40)
	la.switchPage(pageTasks)
	renderFrameForMouse(la)

	before, ok := la.hostedFacts()
	if !ok || before.Cursor.Size < 2 {
		t.Fatalf("expected Tasks list with >=2 rows, got ok=%v cursor=%+v", ok, before.Cursor)
	}
	la.HandleKeyForTest(keymap.MouseWheel(20, 10, false))
	afterDown, _ := la.hostedFacts()
	if afterDown.Cursor.At != before.Cursor.At+1 {
		t.Fatalf("wheel down cursor = %d, want %d", afterDown.Cursor.At, before.Cursor.At+1)
	}
	la.HandleKeyForTest(keymap.MouseWheel(20, 10, true))
	afterUp, _ := la.hostedFacts()
	if afterUp.Cursor.At != before.Cursor.At {
		t.Fatalf("wheel up cursor = %d, want %d", afterUp.Cursor.At, before.Cursor.At)
	}
}

func TestMouseDisabledSettingIgnoresClicks(t *testing.T) {
	ctx := context.Background()
	h := newUI(t)
	a := h.a
	a.SetSize(160, 40)
	a.switchPage(pageTasks)
	renderFrameForMouse(a)

	_, err := h.st.Upsert(ctx, "setting", "ui.mouse", map[string]any{"value": false})
	if err != nil {
		t.Fatalf("disable ui.mouse: %v", err)
	}
	a.refreshCacheIfNeeded()
	renderFrameForMouse(a)

	dataTab := findHitZone(t, a, "shell", "tab", string(pageData), -1)
	clickHitCenter(a, dataTab)
	if got := a.ui.currentPage(); got != pageTasks {
		t.Fatalf("with ui.mouse=false, clicking Data tab switched page to %q, want %q", got, pageTasks)
	}
}

// The step that the shell makes for pages without a wheel must not undo one that scrolled past the end.
func TestTheWheelStaysPastTheEnd(t *testing.T) {
	h := newUI(t)
	a := h.a
	a.SetSize(140, 40)
	_, err := h.st.Upsert(context.Background(), "run", "run-long", map[string]any{
		"title": "Long", "status": "failed", "pipelineId": "none",
		"stepLogs": []map[string]any{{"id": "test", "name": "Test", "kind": "shell", "status": "failed", "output": strings.TrimSuffix(strings.Repeat("a line\n", 200), "\n")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.switchPage(pagePipelines)
	rec, _ := a.lib.storedRecord(domain.Ref{Kind: "run", ID: "run-long"})
	a.tell(pagePipelines, page.Show{Record: rec})
	a.tell(pagePipelines, page.Command{Name: "activate"})
	a.tell(pagePipelines, page.Command{Name: "output"})
	renderFrameForMouse(a)
	if f, _ := a.hostedFacts(); f.Extra["view"] != "output" {
		t.Fatalf("the view is %q", f.Extra["view"])
	}
	for range 60 {
		a.HandleKeyForTest(keymap.MouseWheel(60, 20, false))
		renderFrameForMouse(a)
	}
	want := 200 - 1 - a.ui.scrolloff()
	if f, _ := a.hostedFacts(); f.Cursor.ViewTop != want {
		t.Fatalf("the first line is %d, want %d", f.Cursor.ViewTop, want)
	}
}
