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
	if _, err := u.st.Create(t.Context(), "task", "task-row-ctx", map[string]any{
		"title": "Polish hover context menu", "status": "open",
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

	// 2. Popover renders multi-column 2-char tile grid + Dashboard-style Inspector panel.
	tile1 := findHitZone(t, u.a, "ctxmenu", contextmenu.HitKindItem, "", 1)
	modeBtn := findHitZone(t, u.a, "ctxmenu", contextmenu.HitKindMode, "", -1)

	// Hovering tile #1 live-updates the side Inspector panel without clicking.
	u.a.HandleKeyForTest(keymap.Key{
		Name:  "mouse:motion",
		Mouse: keymap.MouseEvent{Kind: keymap.MouseRelease, X: tile1.Rect.X, Y: tile1.Rect.Y},
	})
	renderFrameForMouse(u.a)
	m := appContextMenus.get(u.a)
	if m == nil || m.Hovered() != 1 {
		t.Fatalf("expected hovered tile index 1, got %v", m)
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
