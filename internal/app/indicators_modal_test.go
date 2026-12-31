package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func newIndicatorsTestApp(t *testing.T) *App {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Dispatcher: disp})
	a.SetSize(120, 36)
	return a
}

func indicatorsScreenText(scr *render.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := scr.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestIndicatorsModalCapturesCountsMeaningsOwnersAndHighlightsWithoutFocus(t *testing.T) {
	a := newIndicatorsTestApp(t)
	pal := render.DefaultPalette()

	// Paint a simulated screen with 2 "review" lanes and 1 "running" lane with explicit OwnerRects.
	a.screen.Clear(pal.Bg)
	revOwner1 := render.Rect{X: 2, Y: 2, W: 44, H: 1}
	a.screen.PushOwner(domain.Ref{Kind: "lane", ID: "lane-a"}, "Auth refactor", revOwner1)
	a.screen.DrawText(4, 2, 20, "Auth refactor", pal.Text, pal.Bg, 0)
	a.screen.DrawStatusChip(28, 2, 46, "review", pal)
	a.screen.PopOwner()

	revOwner2 := render.Rect{X: 2, Y: 4, W: 44, H: 1}
	a.screen.PushOwner(domain.Ref{Kind: "lane", ID: "lane-b"}, "Indicators modal", revOwner2)
	a.screen.DrawText(4, 4, 20, "Indicators modal", pal.Text, pal.Bg, 0)
	a.screen.DrawStatusChip(28, 4, 46, "review", pal)
	a.screen.PopOwner()

	runOwner := render.Rect{X: 2, Y: 6, W: 44, H: 1}
	a.screen.PushOwner(domain.Ref{Kind: "lane", ID: "lane-c"}, "CI runner", runOwner)
	a.screen.DrawText(4, 6, 20, "CI runner", pal.Text, pal.Bg, 0)
	a.screen.DrawStatusChip(28, 6, 46, "running", pal)
	a.screen.PopOwner()

	// Capture rendered indicators BEFORE opening the modal (so covered items stay included).
	a.captureRenderedIndicators()

	if _, err := a.openIndicatorsModal(); err != nil {
		t.Fatalf("openIndicatorsModal: %v", err)
	}
	if !a.over.dialogOpen() {
		t.Fatal("expected indicators modal dialog to be open")
	}

	// Render modal into screen buffer.
	sw, sh := a.screen.Size()
	if !a.drawHostedModal(render.Rect{X: 0, Y: 1, W: sw, H: sh - 2}, pal) {
		t.Fatal("expected drawHostedModal to draw indicators modal")
	}

	text := indicatorsScreenText(a.screen)
	for _, want := range []string{
		"Rendered Indicators Help",
		"Review",
		"×2",
		"Running",
		"×1",
		"awaiting review",
		"Auth refactor",
		"Indicators modal",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("indicators modal missing %q in rendered output:\n%s", want, text)
		}
	}

	// Press space to toggle highlight on the focused indicator ("Review", sorted first because count=2 > 1).
	a.HandleKeyForTest(keymap.Key{Name: "space"})
	if got := a.screen.HighlightIndicatorKey(); got != "status:review" {
		t.Fatalf("HighlightIndicatorKey after space = %q, want %q", got, "status:review")
	}

	// Simulate next frame: redraw underlying items, apply highlight, verify OwnerRects are highlighted without pal.Focus.
	a.screen.Clear(pal.Bg)
	a.screen.PushOwner(domain.Ref{Kind: "lane", ID: "lane-a"}, "Auth refactor", revOwner1)
	a.screen.DrawText(4, 2, 20, "Auth refactor", pal.Text, pal.Bg, 0)
	a.screen.DrawStatusChip(28, 2, 46, "review", pal)
	a.screen.PopOwner()
	a.screen.PushOwner(domain.Ref{Kind: "lane", ID: "lane-c"}, "CI runner", runOwner)
	a.screen.DrawText(4, 6, 20, "CI runner", pal.Text, pal.Bg, 0)
	a.screen.DrawStatusChip(28, 6, 46, "running", pal)
	a.screen.PopOwner()

	beforeRev := a.screen.CellAt(8, 2)
	beforeRun := a.screen.CellAt(8, 6)
	a.captureRenderedIndicators()
	a.applyIndicatorHighlight(pal)

	afterRev := a.screen.CellAt(8, 2)
	if afterRev.BG == beforeRev.BG || afterRev.Attrs&vt.AttrBold == 0 {
		t.Fatalf("expected review OwnerRect to be highlighted: before=%+v after=%+v", beforeRev, afterRev)
	}
	if afterRun := a.screen.CellAt(8, 6); afterRun != beforeRun {
		t.Fatalf("non-highlighted running OwnerRect changed: before=%+v after=%+v", beforeRun, afterRun)
	}
	for x := revOwner1.X; x < revOwner1.X+revOwner1.W; x++ {
		c := a.screen.CellAt(x, revOwner1.Y)
		if c.FG == pal.Focus || c.FG == pal.FocusBg || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("highlighted cell (%d,%d) illegally used Focus/FocusBg: %+v", x, revOwner1.Y, c)
		}
	}

	// Pressing 'h' toggles highlight off (since Review is still selected).
	a.HandleKeyForTest(keymap.Key{Name: "h"})
	if got := a.screen.HighlightIndicatorKey(); got != "" {
		t.Fatalf("HighlightIndicatorKey after toggling off with h = %q, want empty", got)
	}

	// Pressing 'j' then 'enter' highlights "Running" (second row).
	a.HandleKeyForTest(keymap.Key{Name: "j"})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if got := a.screen.HighlightIndicatorKey(); got != "status:running" {
		t.Fatalf("HighlightIndicatorKey after j + enter = %q, want %q", got, "status:running")
	}

	// Pressing 'esc' closes the modal while keeping the highlight active for browsing!
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.over.dialogOpen() {
		t.Fatal("expected esc to close indicators modal")
	}
	if got := a.screen.HighlightIndicatorKey(); got != "status:running" {
		t.Fatalf("expected active highlight to remain after esc close, got %q", got)
	}

	// Re-open and press 'c' to clear highlight.
	if _, err := a.openIndicatorsModal(); err != nil {
		t.Fatalf("reopen indicators modal: %v", err)
	}
	a.HandleKeyForTest(keymap.Key{Name: "c"})
	if got := a.screen.HighlightIndicatorKey(); got != "" {
		t.Fatalf("HighlightIndicatorKey after c = %q, want empty", got)
	}
}

func TestIndicatorsModalRespectsOptOutSetting(t *testing.T) {
	a := newIndicatorsTestApp(t)
	if _, err := a.store.Upsert(context.Background(), "setting", "ui.indicators_help", map[string]any{
		"title": "Rendered Indicators Help Modal",
		"value": false,
	}); err != nil {
		t.Fatalf("upsert setting: %v", err)
	}
	var sink bytes.Buffer
	_, _, _ = a.RenderFrame(&sink)

	msg, err := a.openIndicatorsModal()
	if err != nil {
		t.Fatalf("openIndicatorsModal: %v", err)
	}
	if a.over.dialogOpen() {
		t.Fatal("expected modal not to open when ui.indicators_help=false")
	}
	if !strings.Contains(strings.ToLower(msg), "disabled") {
		t.Fatalf("expected disabled status message, got %q", msg)
	}
}

func TestIndicatorsModalDoubleClickHighlightsTheRow(t *testing.T) {
	a := newIndicatorsTestApp(t)
	pal := render.DefaultPalette()
	a.screen.Clear(pal.Bg)
	a.screen.DrawStatusChip(2, 2, 40, "review", pal)
	a.screen.DrawStatusChip(2, 4, 40, "review", pal)
	a.screen.DrawStatusChip(2, 6, 40, "running", pal)
	a.captureRenderedIndicators()
	if _, err := a.openIndicatorsModal(); err != nil {
		t.Fatalf("openIndicatorsModal: %v", err)
	}
	a.tellOpenModal(page.Click{Kind: "row", Index: 1})
	if got := a.screen.HighlightIndicatorKey(); got != "" {
		t.Fatalf("one click only selects, but it highlights %q", got)
	}
	a.tellOpenModal(page.Click{Kind: "row", Index: 1, Double: true})
	if got := a.screen.HighlightIndicatorKey(); got != "status:running" {
		t.Fatalf("HighlightIndicatorKey after a double click = %q, want %q", got, "status:running")
	}
}
