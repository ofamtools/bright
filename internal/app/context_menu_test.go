package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/o-tui/contextmenu"
)

func TestDashboardRowMenuBadgeOpensMultiColumnHoverInspectorContextMenu(t *testing.T) {
	u := newHub(t, 160, 44)
	if _, err := u.st.Create(t.Context(), "agent_task", "at-row-ctx", map[string]any{
		"title":       "Polish hover context menu",
		"request":     "Polish hover context menu",
		"agentStatus": "working",
	}); err != nil {
		t.Fatal(err)
	}
	u.a.reloadCache()
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Polish hover context menu")
	renderFrameForMouse(u.a)

	// 1. Dashboard rows render clickable `···` row menu badges (ZoneRowMenu).
	badge := findHitZone(t, u.a, "page", sheet.ZoneRowMenu, "", -1)
	clickHitCenter(u.a, badge)
	if !u.a.contextMenuOpen() {
		t.Fatalf("clicking row ··· badge did not open Context Menu popover")
	}
	renderFrameForMouse(u.a)

	// 2. Popover groups actions by ContextChain (THIS RECORD / THIS PAGE / GLOBAL)
	// and renders multi-column 2-char tile grid + Dashboard-style Inspector panel.
	tile1 := findHitZone(t, u.a, "ctxmenu", contextmenu.HitKindItem, "", 1)
	modeBtn := findHitZone(t, u.a, "ctxmenu", contextmenu.HitKindMode, "", -1)
	m := appContextMenus.get(u.a)
	if m == nil {
		t.Fatalf("expected active contextmenu.Menu")
	}
	hasCue := false
	for _, it := range m.Items() {
		if it.GroupCue == "THIS RECORD" || it.GroupCue == "THIS PAGE" || it.GroupCue == "GLOBAL" {
			hasCue = true
			break
		}
	}
	if !hasCue {
		t.Fatalf("expected ContextChain GroupCue on context menu items, got %+v", m.Items())
	}

	// Hovering tile #1 via fast-path live-updates Inspector; repeat at same coords reports no change.
	if !u.a.handleMouseMotionFast(tile1.Rect.X, tile1.Rect.Y) {
		t.Fatalf("expected first hover on tile 1 to report changed=true")
	}
	if u.a.handleMouseMotionFast(tile1.Rect.X, tile1.Rect.Y) {
		t.Fatalf("expected repeated hover on same tile 1 to report changed=false (zero wasted redraw)")
	}
	renderFrameForMouse(u.a)
	if m.Hovered() != 1 {
		t.Fatalf("expected hovered tile index 1, got %d", m.Hovered())
	}
	if hoveredIt, _, ok := m.ActiveItem(); !ok || hoveredIt.ID != tile1.ID {
		t.Fatalf("ActiveItem = %+v (ok=%v), want %q", hoveredIt, ok, tile1.ID)
	}

	// 3. Clicking the header mode pill flips Tiles <-> Buttons mode live.
	clickHitCenter(u.a, modeBtn)
	renderFrameForMouse(u.a)
	if m.Mode() != contextmenu.ModeButtons {
		t.Fatalf("expected ModeButtons after clicking mode pill, got %q", m.Mode())
	}

	// 4. Pressing Esc closes the context menu cleanly.
	u.press("esc")
	if u.a.contextMenuOpen() {
		t.Fatalf("expected Esc to close Context Menu")
	}

	// 5. Right-clicking on a row also opens the Context Menu cleanly.
	u.a.HandleKeyForTest(keymap.Key{
		Name:  "mouse:right",
		Mouse: keymap.MouseEvent{Kind: keymap.MousePress, Button: 2, X: badge.Rect.X, Y: badge.Rect.Y},
	})
	if !u.a.contextMenuOpen() {
		t.Fatalf("expected right-click to open Context Menu")
	}
	u.a.closeContextMenu()

	// 6. Opt-out ui.row_menu_badge=false hides the row ··· badge cleanly.
	if _, err := u.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.RowMenuBadgeSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	u.a.reloadCache()
	u.screen()
	renderFrameForMouse(u.a)
	sw, sh := u.a.screen.Size()
	for y := range sh {
		for x := range sw {
			for _, z := range u.a.screen.HitsAt(x, y) {
				if z.Scope == "page" && z.Kind == sheet.ZoneRowMenu {
					t.Fatalf("expected zero ZoneRowMenu hits when ui.row_menu_badge=false, found %+v", z)
				}
			}
		}
	}
	_ = strings.TrimSpace
}
