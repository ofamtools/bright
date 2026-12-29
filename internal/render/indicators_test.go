package render

import (
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
)

func TestStatusColorsUniquePerLifecycleAndNeverFocus(t *testing.T) {
	pal := DefaultPalette()
	for lifecycle, statuses := range domain.StatusLifecycles() {
		seenRGB := map[vt.Color]string{}
		for _, status := range statuses {
			col := StatusColor(status, pal)
			if col == vt.ColorDefault || col == pal.TextDim {
				t.Fatalf("lifecycle %q status %q resolved to fallback color %v", lifecycle, status, col)
			}
			if col == pal.Focus || col == pal.FocusBg {
				t.Fatalf("lifecycle %q status %q illegally resolved to Focus color %v", lifecycle, status, col)
			}
			if pal.SemanticColor(status) != col {
				t.Errorf("SemanticColor(%q) = %v, want StatusColor %v", status, pal.SemanticColor(status), col)
			}
			if prev, dup := seenRGB[col]; dup {
				t.Errorf("lifecycle %q RGB collision: %q and %q share %v", lifecycle, prev, status, col)
			}
			seenRGB[col] = status
		}
	}

	// Specifically verify running vs review vs done vs blocked vs planned vs merged vs parked vs cancelled.
	distinct := []string{"running", "review", "done", "blocked", "planned", "merged", "parked", "cancelled", "failed", "needs_input", "in_progress"}
	seen := map[vt.Color]string{}
	for _, st := range distinct {
		c := StatusColor(st, pal)
		if prev, dup := seen[c]; dup {
			t.Errorf("core statuses %q and %q share RGB %v", prev, st, c)
		}
		seen[c] = st
	}
}

func TestScreenIndicatorsCapturedEvenWhenCoveredByOverlay(t *testing.T) {
	scr := NewScreen(80, 20)
	pal := DefaultPalette()
	scr.Clear(pal.Bg)

	// Render two owned task rows and one lane badge.
	row1 := Rect{X: 2, Y: 3, W: 50, H: 1}
	scr.PushOwner(domain.Ref{Kind: "lane", ID: "lane-1"}, "Build indicators", row1)
	scr.DrawStarGutter(2, 3, true, pal.Bg, pal)
	scr.DrawText(4, 3, 20, "Build indicators", pal.Text, pal.Bg, 0)
	scr.DrawStatusChip(26, 3, 52, "review", pal)
	scr.PopOwner()

	row2 := Rect{X: 2, Y: 5, W: 50, H: 1}
	scr.PushOwner(domain.Ref{Kind: "lane", ID: "lane-2"}, "Ship release", row2)
	scr.DrawBadge(26, 5, 52, "[review]", pal.Bg, StatusColor("review", pal), true)
	scr.PopOwner()

	row3 := Rect{X: 2, Y: 7, W: 50, H: 1}
	scr.PushOwner(domain.Ref{Kind: "pane", ID: "pane-1"}, "Agent runner", row3)
	scr.DrawText(26, 7, 12, "running", StatusColor("running", pal), pal.Bg, 0)
	scr.PopOwner()

	// Draw a dot strip on row 9.
	DrawDotStrip(scr, 4, 9, 40, []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr-9"}, Kind: "pr", Glyph: "⎇", Color: "teal", Status: "merged", Label: "PR #9"},
	}, pal, DotRenderOptions{Style: domain.DotStyleBlocks, FocusIdx: -1, RowBG: pal.Bg})

	// Cover the whole canvas with an opaque modal box!
	scr.SetIndicatorRecording(false)
	scr.DrawBox(Rect{X: 0, Y: 0, W: 80, H: 20}, pal.BorderFocus, pal.Surface, true)
	scr.DrawBadge(10, 10, 40, "review", pal.Bg, pal.Magenta, true) // inside modal: must NOT be recorded!
	scr.SetIndicatorRecording(true)

	captured := scr.CaptureIndicators()
	if len(captured) == 0 {
		t.Fatal("expected captured indicators even after modal covered them")
	}

	groups := scr.AggregateCapturedIndicators()
	byKey := map[string]IndicatorGroup{}
	for _, g := range groups {
		byKey[g.Spec.Key] = g
	}
	rev, ok := byKey["status:review"]
	if !ok {
		t.Fatalf("missing status:review in aggregated groups: %+v", groups)
	}
	if rev.Count != 2 {
		t.Fatalf("status:review count = %d, want 2 (modal badge must not be double-counted)", rev.Count)
	}
	if len(rev.OwnerRects) != 2 || rev.OwnerRects[0] != row1 || rev.OwnerRects[1] != row2 {
		t.Fatalf("unexpected review OwnerRects = %+v", rev.OwnerRects)
	}
	if len(rev.OwnerRefs) != 2 || rev.OwnerRefs[0].ID != "lane-1" || rev.OwnerRefs[1].ID != "lane-2" {
		t.Fatalf("unexpected review OwnerRefs = %+v", rev.OwnerRefs)
	}
	if byKey["status:running"].Count != 1 {
		t.Fatalf("status:running count = %d, want 1", byKey["status:running"].Count)
	}
	if byKey["badge:star"].Count != 1 {
		t.Fatalf("badge:star count = %d, want 1", byKey["badge:star"].Count)
	}
	if byKey["dot:pr"].Count != 1 || byKey["status:merged"].Count != 1 {
		t.Fatalf("expected dot:pr and status:merged from DrawDotStrip, got %+v", byKey)
	}

	// Next frame Clear resets indicators cleanly so only newly rendered indicators appear.
	scr.Clear(pal.Bg)
	if got := scr.SnapshotIndicators(); len(got) != 0 {
		t.Fatalf("expected 0 indicators after Clear, got %d", len(got))
	}
}

func TestHighlightIndicatorPaintsOwnerRectWithoutFocusColor(t *testing.T) {
	scr := NewScreen(60, 12)
	pal := DefaultPalette()
	// Also test with a hostile custom theme where Focus collides with Cyan/Amber.
	hostile := pal
	hostile.Focus = pal.Cyan
	hostile.FocusBg = pal.Amber

	for _, tc := range []struct {
		name string
		pal  Palette
	}{
		{"default", pal},
		{"hostile-focus-clash", hostile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scr.Clear(tc.pal.Bg)

			ownerReview := Rect{X: 2, Y: 2, W: 36, H: 1}
			scr.PushOwner(domain.Ref{Kind: "lane", ID: "l-rev"}, "Review lane", ownerReview)
			scr.DrawText(4, 2, 16, "Review lane", tc.pal.Text, tc.pal.Bg, 0)
			scr.DrawStatusChip(22, 2, 38, "review", tc.pal)
			scr.PopOwner()

			ownerRun := Rect{X: 2, Y: 5, W: 36, H: 1}
			scr.PushOwner(domain.Ref{Kind: "lane", ID: "l-run"}, "Running lane", ownerRun)
			scr.DrawText(4, 5, 16, "Running lane", tc.pal.Text, tc.pal.Bg, 0)
			scr.DrawStatusChip(22, 5, 38, "running", tc.pal)
			scr.PopOwner()

			beforeRunCell := scr.CellAt(6, 5)
			beforeRevCell := scr.CellAt(6, 2)

			hits := scr.HighlightIndicator("status:review", tc.pal)
			if hits != 1 {
				t.Fatalf("HighlightIndicator hits = %d, want 1", hits)
			}

			// Owning row for "review" MUST be visibly highlighted (changed BG & Bold).
			afterRevCell := scr.CellAt(6, 2)
			if afterRevCell.BG == beforeRevCell.BG || afterRevCell.Attrs&vt.AttrBold == 0 {
				t.Fatalf("expected owner row cell to be highlighted: before=%+v after=%+v", beforeRevCell, afterRevCell)
			}
			// Non-matching "running" row MUST remain untouched.
			if got := scr.CellAt(6, 5); got != beforeRunCell {
				t.Fatalf("non-matching row changed: before=%+v after=%+v", beforeRunCell, got)
			}
			// Verify ZERO cells in the highlighted OwnerRect use Focus or FocusBg.
			for x := ownerReview.X; x < ownerReview.X+ownerReview.W; x++ {
				c := scr.CellAt(x, ownerReview.Y)
				if c.FG == tc.pal.Focus || c.FG == tc.pal.FocusBg || c.BG == tc.pal.Focus || c.BG == tc.pal.FocusBg {
					t.Fatalf("cell (%d,%d) illegally used Focus/FocusBg color: %+v", x, ownerReview.Y, c)
				}
			}
		})
	}
}

func TestSemanticColorTakesHexButNeverTheFocus(t *testing.T) {
	pal := DefaultPalette()
	if got := pal.SemanticColor("#123456"); got != vt.RGB(0x12, 0x34, 0x56) {
		t.Fatalf("hex color = %v", got)
	}
	r, g, b := pal.Focus.Components()
	if got := pal.SemanticColor(fmt.Sprintf("#%02X%02X%02X", r, g, b)); got == pal.Focus {
		t.Fatal("a hex value must not take the color of the focus")
	}
}
