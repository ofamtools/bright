package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func TestChromeKeyHintsLeftRailAndTopBar(t *testing.T) {
	u := newSideTabsUI(t, 160, 40)
	pal := u.a.ui.currentPalette()

	// 1. Setting ui.chrome_key_hints is seeded enabled under appearance.
	rec, err := u.st.Get(t.Context(), domain.Ref{Kind: "setting", ID: domain.ChromeKeyHintsSetting})
	if err != nil {
		t.Fatalf("seeded setting %s missing: %v", domain.ChromeKeyHintsSetting, err)
	}
	if !rec.BoolProp("value") || rec.StringProp("category") != "appearance" {
		t.Fatalf("setting %s = %+v, want value=true category=appearance", domain.ChromeKeyHintsSetting, rec.Props)
	}

	// 2. Left rail + New Pane and PAGES container header show live keycap hints,
	// while individual page rows stay clean and no keycap uses pal.Focus.
	u.screen()
	sideW := u.a.sideTabsWidth(160)
	if sideW < 22 {
		t.Fatalf("sideTabsWidth(160) = %d, want >= 22", sideW)
	}
	newPaneRow := chromeRowText(u.a.screen, 2, sideW)
	if !strings.Contains(newPaneRow, "+ New Pane") || !strings.Contains(newPaneRow, " s ") {
		t.Fatalf("+ New Pane row missing live pane.spawn keycap 's': %q", newPaneRow)
	}
	if idx := strings.LastIndex(newPaneRow, " s "); idx >= 0 {
		if c := u.a.screen.CellAt(idx+1, 2); c.FG == pal.Focus || c.BG == pal.Focus {
			t.Fatalf("+ New Pane keycap used pal.Focus: %+v", c)
		}
	}

	pagesRow := chromeRowText(u.a.screen, 4, sideW)
	if !strings.Contains(pagesRow, "▾ PAGES") || !strings.Contains(pagesRow, ` g \ `) {
		t.Fatalf("PAGES container header missing live ui.tabs.focus keycap: %q", pagesRow)
	}
	if idx := strings.Index(pagesRow, ` g \ `); idx >= 0 {
		if c := u.a.screen.CellAt(idx+1, 4); c.FG == pal.Focus || c.BG == pal.Focus {
			t.Fatalf("PAGES header keycap used pal.Focus: %+v", c)
		}
	}

	// Individual page rows beneath PAGES must NOT get keycap hints.
	firstPageRow := chromeRowText(u.a.screen, 5, sideW)
	if strings.Contains(firstPageRow, ` g \ `) || strings.Contains(firstPageRow, " s ") {
		t.Fatalf("individual page row must NOT show container keycap hints: %q", firstPageRow)
	}

	// 3. Wide top bar shows subtle clickable Command Palette (:) and Help (?) keycaps.
	u.set("setting", domain.TabsPlaceSetting, "value", domain.TabsAtTop)
	u.a.refreshCacheIfNeeded()
	u.screen()
	topRow := chromeRowText(u.a.screen, 0, 160)
	if !strings.Contains(topRow, " : ") || !strings.Contains(topRow, " ? ") {
		t.Fatalf("wide top bar missing live palette/help keycaps:\n%q", topRow)
	}
	palZone := findHitZone(t, u.a, "shell", "badge", "palette", -1)
	helpZone := findHitZone(t, u.a, "shell", "badge", "help", -1)
	if c := u.a.screen.CellAt(palZone.Rect.X+1, 0); c.FG == pal.Focus || c.BG == pal.Focus {
		t.Fatalf("palette keycap used pal.Focus: %+v", c)
	}
	if c := u.a.screen.CellAt(helpZone.Rect.X+1, 0); c.FG == pal.Focus || c.BG == pal.Focus {
		t.Fatalf("help keycap used pal.Focus: %+v", c)
	}
	clickHitCenter(u.a, palZone)
	if u.a.ui.currentOverlay() != overlayPalette {
		t.Fatalf("clicking top bar palette keycap opened overlay=%v, want overlayPalette", u.a.ui.currentOverlay())
	}
	u.press("esc")
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "help", -1))
	if u.a.ui.currentOverlay() != overlayHelp {
		t.Fatalf("clicking top bar help keycap opened overlay=%v, want overlayHelp", u.a.ui.currentOverlay())
	}
	u.press("esc")

	// 4. Narrow top bar omits optional palette/help keycaps so tabs/badges/ms are never crowded.
	u.a.SetSize(80, 30)
	u.screen()
	narrowTop := chromeRowText(u.a.screen, 0, 80)
	if hasShellBadge(u.a.screen, 80, "palette") || hasShellBadge(u.a.screen, 80, "help") {
		t.Fatalf("narrow top bar should hide optional palette/help keycaps:\n%q", narrowTop)
	}

	// 5. Rebinding actions dynamically updates live chrome keycaps (zero hardcoded keys).
	u.a.SetSize(160, 40)
	u.set("setting", domain.TabsPlaceSetting, "value", domain.TabsAtSide)
	u.set("binding", "spec.ui.palette.open", "key", "f6")
	u.set("binding", "spec.ui.help.open", "key", "f7")
	u.set("binding", "spec.ui.tabs.focus", "key", "f8")
	u.set("binding", "spec.pane.spawn", "key", "f9")
	u.a.refreshCacheIfNeeded()
	u.screen()
	if got := chromeRowText(u.a.screen, 2, sideW); !strings.Contains(got, " f9 ") {
		t.Fatalf("rebound pane.spawn keycap not reflected in + New Pane: %q", got)
	}
	if got := chromeRowText(u.a.screen, 4, sideW); !strings.Contains(got, " f8 ") {
		t.Fatalf("rebound ui.tabs.focus keycap not reflected in PAGES header: %q", got)
	}
	if got := chromeRowText(u.a.screen, 0, 160); !strings.Contains(got, " f6 ") || !strings.Contains(got, " f7 ") {
		t.Fatalf("rebound palette/help keycaps not reflected in top bar: %q", got)
	}

	// 6. Opt-out ui.chrome_key_hints=false hides all container & chrome keycaps cleanly.
	u.set("setting", domain.ChromeKeyHintsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.screen()
	if got := chromeRowText(u.a.screen, 2, sideW); !strings.Contains(got, "+ New Pane") || strings.Contains(got, " f9 ") {
		t.Fatalf("ui.chrome_key_hints=false must hide + New Pane keycap: %q", got)
	}
	if got := chromeRowText(u.a.screen, 4, sideW); !strings.Contains(got, "▾ PAGES") || strings.Contains(got, " f8 ") {
		t.Fatalf("ui.chrome_key_hints=false must hide PAGES header keycap: %q", got)
	}
	if hasShellBadge(u.a.screen, 160, "palette") || hasShellBadge(u.a.screen, 160, "help") {
		t.Fatalf("ui.chrome_key_hints=false must hide top bar palette/help keycaps:\n%q", chromeRowText(u.a.screen, 0, 160))
	}
}

func hasShellBadge(scr *render.Screen, w int, id string) bool {
	for x := range w {
		for _, z := range scr.HitsAt(x, 0) {
			if z.Scope == "shell" && z.Kind == "badge" && z.ID == id {
				return true
			}
		}
	}
	return false
}
