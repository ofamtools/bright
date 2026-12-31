package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func assertPlainTextSpan(t *testing.T, scr *render.Screen, maxCol int, label string, pal render.Palette) (int, string) {
	t.Helper()
	y, row := findRowInCols(scr, maxCol, label)
	if y < 0 {
		t.Fatalf("row containing %q within cols [0,%d) not found:\n%s", label, maxCol, screenPlain(scr))
	}
	start := colOf(row, label)
	for i := range len([]rune(label)) {
		c := scr.CellAt(start+i, y)
		if c.FG != pal.Text {
			t.Fatalf("%q cell[%d] (%q) FG = %v, want plain pal.Text (%v)", label, i, c.Rune, c.FG, pal.Text)
		}
		if c.FG == pal.Focus || c.FG == pal.FocusBg {
			t.Fatalf("%q cell[%d] (%q) leaked Focus color: %v", label, i, c.Rune, c.FG)
		}
		if c.Attrs != 0 {
			t.Fatalf("%q cell[%d] (%q) attrs = %#x, want plain 0 (no dim/italic/strike/bold)", label, i, c.Rune, c.Attrs)
		}
	}
	return y, row
}

func focusStyleSnap(layout string) *fakeSnap {
	s := newFakeSnap()
	s.layout = layout
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t-active", map[string]any{
			"title":    "Anchor Active Task",
			"status":   "todo",
			"priority": "p2",
			"level":    1,
		}),
		rec("task", "t-blocked", map[string]any{
			"title":     "Blocked Styled Task",
			"status":    "blocked",
			"priority":  "p0",
			"starred":   true,
			"todayDate": todayISO(s),
			"level":     1,
		}),
		rec("task", "t-review", map[string]any{
			"title":    "Review Styled Task",
			"status":   "review",
			"priority": "p1",
			"level":    1,
		}),
		rec("task", "t-done-styled", map[string]any{
			"title":    "Styled Done Task",
			"body":     "Styled Done Task\nSecond line of styled done body",
			"status":   "done",
			"priority": "p1",
			"level":    1,
		}),
		rec("task", "t-done-unstyled", map[string]any{
			"title":    "Unstyled Done Task",
			"body":     "Unstyled Done Task\nSecond line of unstyled done body",
			"status":   "done",
			"priority": "p2",
			"unstyled": true,
			"level":    1,
		}),
		rec("task", "t-blocked-unstyled", map[string]any{
			"title":    "Unstyled Blocked Task",
			"status":   "blocked",
			"priority": "p0",
			"unstyled": true,
			"level":    1,
		}),
	}
	proj := rec("project", "p-bright", map[string]any{"title": "Mabuchii", "color": "violet"})
	for _, id := range []string{"t-blocked", "t-done-styled", "t-done-unstyled", "t-blocked-unstyled"} {
		s.projects[domain.Ref{Kind: "task", ID: id}] = []domain.Record{proj}
	}
	return s
}

func TestUnstyledTaskFlagSkipsDoneAndStatusTextStyling(t *testing.T) {
	pal := render.DefaultPalette()

	for _, layout := range []string{"lanes", "split"} {
		t.Run("page_"+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New()
			s := focusStyleSnap(layout)
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			// Focus remains on t-active (index 0); unstyled tasks are UNFOCUSED.
			scr := renderScreen(p, s, 140, 30)

			// Styled done task still renders muted italic+strikethrough.
			assertTextSpanAttrs(t, scr, listMaxCol, "Styled Done Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)

			// Unstyled done task renders plain pal.Text with zero dim/italic/strikethrough even unfocused,
			// while keeping its ✓ status glyph and project strip/badge intact.
			yUnDone, rowUnDone := assertPlainTextSpan(t, scr, listMaxCol, "Unstyled Done Task", pal)
			if glyphCol := colOf(rowUnDone, "✓"); glyphCol < 0 {
				t.Fatalf("layout=%s unstyled done task lost ✓ status glyph: %q", layout, rowUnDone)
			}
			if layout == "lanes" {
				if strip := scr.CellAt(1, yUnDone); strip.Rune != '▎' || strip.FG != pal.Violet {
					t.Fatalf("layout=lanes unstyled done task lost project strip: %+v", strip)
				}
			}

			// Unstyled blocked task also skips Rose/Bold title tint while keeping its ✗ Rose glyph.
			yUnBlk, rowUnBlk := assertPlainTextSpan(t, scr, listMaxCol, "Unstyled Blocked Task", pal)
			blkGlyphCol := colOf(rowUnBlk, "✗")
			if blkGlyphCol < 0 {
				t.Fatalf("layout=%s unstyled blocked task lost ✗ status glyph: %q", layout, rowUnBlk)
			}
			if gc := scr.CellAt(blkGlyphCol, yUnBlk); gc.FG != pal.Rose {
				t.Fatalf("layout=%s unstyled blocked ✗ glyph FG = %v, want pal.Rose (%v)", layout, gc.FG, pal.Rose)
			}

			// Even with ui.tasks_done_strikethrough=false (dim fallback), unstyled done stays plain pal.Text.
			s.flags["ui.tasks_done_strikethrough"] = false
			scrDim := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrDim, listMaxCol, "Styled Done Task", vt.AttrDim, vt.AttrStrike)
			assertPlainTextSpan(t, scrDim, listMaxCol, "Unstyled Done Task", pal)
		})
	}

	for _, treeLayout := range []string{"classic", "outline"} {
		t.Run("modal_"+treeLayout, func(t *testing.T) {
			_, modalSpec := Specs()
			modal := modalSpec.New()
			s := focusStyleSnap("split")
			if treeLayout == "outline" {
				s.records["setting"] = []domain.Record{
					rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
				}
			}

			scr := renderScreen(modal, s, 120, 30)
			assertTextSpanAttrs(t, scr, 120, "Styled Done Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
			_, rowUnDone := assertPlainTextSpan(t, scr, 120, "Unstyled Done Task", pal)
			if treeLayout == "classic" && colOf(rowUnDone, "✓") < 0 {
				t.Fatalf("modal(%s) unstyled done task lost ✓ glyph: %q", treeLayout, rowUnDone)
			}

			// With done strikethrough disabled (dim mode), unstyled done still renders plain.
			s.flags["ui.tasks_done_strikethrough"] = false
			scrDim := renderScreen(modal, s, 120, 30)
			assertTextSpanAttrs(t, scrDim, 120, "Styled Done Task", vt.AttrDim, vt.AttrStrike)
			assertPlainTextSpan(t, scrDim, 120, "Unstyled Done Task", pal)
		})
	}
}

func TestFocusedTaskRevertsOnlyTitleToPlainTextAndRestoresOnBlur(t *testing.T) {
	pal := render.DefaultPalette()

	for _, layout := range []string{"lanes", "split"} {
		t.Run("page_"+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New().(*Page)
			s := focusStyleSnap(layout)
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			// Find indices dynamically (done tasks are grouped at the bottom).
			vis := p.visible(s)
			idxOf := func(id string) int {
				for i, tk := range vis {
					if tk.ID == id {
						return i
					}
				}
				t.Fatalf("task %s not in visible rows", id)
				return -1
			}

			// 1. Focus Blocked + Starred + Today task: title is plain pal.Text/0,
			// while focus bar, star gutter, ✗ Rose glyph, ☀ Amber, and project strip keep their styling!
			p.Do(page.Select{Index: idxOf("t-blocked")}, s)
			scrBlk := renderScreen(p, s, 140, 30)
			yBlk, rowBlk := assertPlainTextSpan(t, scrBlk, listMaxCol, "Blocked Styled Task", pal)

			if bar := scrBlk.CellAt(0, yBlk); bar.Rune != '▌' || bar.FG != pal.Focus || bar.BG != pal.FocusBg {
				t.Fatalf("layout=%s focused bar = %+v, want ▌ Focus/FocusBg", layout, bar)
			}
			starX := colOf(rowBlk, "★")
			if starX < 0 || scrBlk.CellAt(starX, yBlk).FG != pal.Amber {
				t.Fatalf("layout=%s focused starred row lost Amber ★: col=%d row=%q", layout, starX, rowBlk)
			}
			glyphX := colOf(rowBlk, "✗")
			if glyphX < 0 || scrBlk.CellAt(glyphX, yBlk).FG != pal.Rose {
				t.Fatalf("layout=%s focused blocked row lost Rose ✗ glyph: col=%d cell=%+v", layout, glyphX, scrBlk.CellAt(max(0, glyphX), yBlk))
			}
			sunX := colOf(rowBlk, "☀")
			if sunX < 0 || scrBlk.CellAt(sunX, yBlk).FG != pal.Amber {
				t.Fatalf("layout=%s focused today row lost Amber ☀: col=%d row=%q", layout, sunX, rowBlk)
			}
			if layout == "lanes" {
				if strip := scrBlk.CellAt(1, yBlk); strip.Rune != '▎' || strip.FG != pal.Violet {
					t.Fatalf("layout=lanes focused row lost Violet project strip: %+v", strip)
				}
			}

			// 2. Move focus to Styled Done task:
			// - Blocked task IMMEDIATELY regains its styled title (Amber for starred/blocked)!
			// - Done task title (and expanded body in split) temporarily reverts to plain pal.Text/0,
			//   while its ✓ glyph and focus chrome keep their styling!
			p.Do(page.Select{Index: idxOf("t-done-styled")}, s)
			scrDone := renderScreen(p, s, 140, 30)
			yBlkBlur, rowBlkBlur := findRowInCols(scrDone, listMaxCol, "Blocked Styled Task")
			if c := scrDone.CellAt(colOf(rowBlkBlur, "Blocked Styled Task"), yBlkBlur); c.FG != pal.Amber {
				t.Fatalf("layout=%s blurred blocked+starred title FG = %v, want restored pal.Amber (%v)", layout, c.FG, pal.Amber)
			}
			yDone, rowDone := assertPlainTextSpan(t, scrDone, listMaxCol, "Styled Done Task", pal)
			if colOf(rowDone, "✓") < 0 {
				t.Fatalf("layout=%s focused done task lost ✓ glyph: %q", layout, rowDone)
			}
			if layout == "split" {
				s.flags["ui.tasks_hub_split"] = false
				scrExp := renderScreen(p, s, 140, 30)
				assertPlainTextSpan(t, scrExp, 140, "Styled Done Task", pal)
				assertPlainTextSpan(t, scrExp, 140, "Second line of styled done body", pal)
				s.flags["ui.tasks_hub_split"] = true
			}
			if bar := scrDone.CellAt(0, yDone); bar.Rune != '▌' || bar.FG != pal.Focus || bar.BG != pal.FocusBg {
				t.Fatalf("layout=%s focused done bar = %+v, want ▌ Focus/FocusBg", layout, bar)
			}

			// 3. Move focus back to Anchor Active Task: Styled Done Task immediately regains italic+strikethrough!
			p.Do(page.Select{Index: idxOf("t-active")}, s)
			scrBlur := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrBlur, listMaxCol, "Styled Done Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)

			// 4. Also verify when ui.tasks_done_strikethrough=false (dimmed done tasks):
			// focusing a dimmed done task strips dimming from its title, and blurring restores dim!
			s.flags["ui.tasks_done_strikethrough"] = false
			p.Do(page.Select{Index: idxOf("t-done-styled")}, s)
			scrDimFocus := renderScreen(p, s, 140, 30)
			assertPlainTextSpan(t, scrDimFocus, listMaxCol, "Styled Done Task", pal)
			p.Do(page.Select{Index: idxOf("t-active")}, s)
			scrDimBlur := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrDimBlur, listMaxCol, "Styled Done Task", vt.AttrDim, vt.AttrStrike)

			// 5. Opt-out ui.tasks_focus_plain_title=false restores styled focused titles.
			s.flags["ui.tasks_done_strikethrough"] = true
			s.flags["ui.tasks_focus_plain_title"] = false
			p.Do(page.Select{Index: idxOf("t-done-styled")}, s)
			scrOptOut := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrOptOut, listMaxCol, "Styled Done Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
		})
	}

	for _, treeLayout := range []string{"classic", "outline"} {
		t.Run("modal_"+treeLayout, func(t *testing.T) {
			_, modalSpec := Specs()
			modal := modalSpec.New().(*Page)
			s := focusStyleSnap("split")
			if treeLayout == "outline" {
				s.records["setting"] = []domain.Record{
					rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
				}
			}
			vis := modal.visible(s)
			doneIdx := -1
			for i, tk := range vis {
				if tk.ID == "t-done-styled" {
					doneIdx = i
					break
				}
			}
			if doneIdx < 0 {
				t.Fatal("t-done-styled not found in modal rows")
			}

			// Focusing done task in modal reverts title + wrapped body to plain pal.Text/0 while keeping focus bar & glyph.
			modal.Do(page.Select{Index: doneIdx}, s)
			scrSel := renderScreen(modal, s, 120, 30)
			yDone, rowDone := assertPlainTextSpan(t, scrSel, 120, "Styled Done Task", pal)
			assertPlainTextSpan(t, scrSel, 120, "Second line of styled done body", pal)
			barX := colOf(rowDone, "▌")
			if barX < 0 || scrSel.CellAt(barX, yDone).FG != pal.Focus {
				t.Fatalf("modal(%s) focused done row lost Focus ▌ bar: %q", treeLayout, rowDone)
			}

			// Moving focus away restores italic+strikethrough on Styled Done Task.
			modal.Do(page.Select{Index: 0}, s)
			scrBlur := renderScreen(modal, s, 120, 30)
			assertTextSpanAttrs(t, scrBlur, 120, "Styled Done Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
		})
	}
}

func TestDoneSeparatorWhitespaceBothSidesAndStandoutColor(t *testing.T) {
	if doneDividerLines != 3 {
		t.Fatalf("doneDividerLines = %d, want 3 (blank above + divider + blank below)", doneDividerLines)
	}
	pal := render.DefaultPalette()

	for _, layout := range []string{"lanes", "split"} {
		t.Run("layout="+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New().(*Page)
			s := doneSectionSnap(layout)
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			scr := renderScreen(p, s, 140, 30)
			yActive, _ := findRowInCols(scr, listMaxCol, "Active Last Task")
			yDiv, divRow := findRowInCols(scr, listMaxCol, "Done (2)")
			yDone1, _ := findRowInCols(scr, listMaxCol, "Done Root Alpha")
			if yActive < 0 || yDiv < 0 || yDone1 < 0 {
				t.Fatalf("missing rows active=%d div=%d done1=%d:\n%s", yActive, yDiv, yDone1, screenPlain(scr))
			}

			// Exact 1 blank breathing row above AND 1 blank breathing row below the divider.
			if yDiv != yActive+2 || yDone1 != yDiv+2 {
				t.Fatalf("layout=%s want 1 blank row above and below divider: active=%d div=%d done1=%d\n%s",
					layout, yActive, yDiv, yDone1, screenPlain(scr))
			}
			above := strings.TrimSpace(screenRow(scr, yDiv-1)[:min(listMaxCol, len(screenRow(scr, yDiv-1)))])
			below := strings.TrimSpace(screenRow(scr, yDiv+1)[:min(listMaxCol, len(screenRow(scr, yDiv+1)))])
			if above != "" || below != "" {
				t.Fatalf("layout=%s expected whitespace on both sides of divider, got above=%q below=%q", layout, above, below)
			}

			// Standout color distinct from pal.Muted (done tasks), pal.Border, and NEVER pal.Focus/FocusBg.
			labelX := colOf(divRow, "Done (2)")
			ruleX := colOf(divRow, "───")
			lc := scr.CellAt(labelX, yDiv)
			rc := scr.CellAt(ruleX, yDiv)
			if lc.FG != pal.Cyan || lc.Attrs&vt.AttrBold == 0 || lc.Attrs&(vt.AttrDim|vt.AttrItalic|vt.AttrStrike) != 0 {
				t.Fatalf("layout=%s divider label cell = %+v, want bold pal.Cyan without dim/italic/strike", layout, lc)
			}
			if rc.FG != pal.Cyan || rc.FG == pal.Muted || rc.FG == pal.Border {
				t.Fatalf("layout=%s divider rule cell = %+v, want standout pal.Cyan distinct from Muted/Border", layout, rc)
			}

			// Neither blank row nor divider row hits a task_row; rows above & below hit exact indices.
			for _, nonTaskY := range []int{yDiv - 1, yDiv, yDiv + 1} {
				if hit, ok := scr.HitAt(4, nonTaskY); ok && hit.Kind == "task_row" {
					t.Fatalf("layout=%s non-task divider band y=%d unexpectedly hit %+v", layout, nonTaskY, hit)
				}
			}
			hitAbove, okAbove := scr.HitAt(4, yActive)
			hitBelow, okBelow := scr.HitAt(4, yDone1)
			if !okAbove || hitAbove.ID != "active-last" || hitAbove.Index != 5 {
				t.Fatalf("layout=%s hit above divider = (%+v, %v), want active-last idx=5", layout, hitAbove, okAbove)
			}
			if !okBelow || hitBelow.ID != "done-tree-1" || hitBelow.Index != 6 {
				t.Fatalf("layout=%s hit below divider = (%+v, %v), want done-tree-1 idx=6", layout, hitBelow, okBelow)
			}
		})
	}

	// Colliding theme guard: even if a custom theme sets Cyan == Focus, divider never leaks Focus color.
	customPal := render.DefaultPalette()
	customPal.Cyan = customPal.Focus
	fullSpec, _ := Specs()
	p, snap := fullSpec.New().(*Page), doneSectionSnap("split")
	p.Do(page.Settle{W: 140, H: 30}, snap)
	scr := render.NewScreen(140, 30)
	scr.BeginFrame(customPal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 30}, Palette: customPal, Live: true}, snap)
	w := tasksSplitWidth(140, snap)
	y, _ := findRowInCols(scr, w, "Done (2)")
	if y < 0 {
		t.Fatalf("no divider:\n%s", screenPlain(scr))
	}
	for x := range w {
		c := scr.CellAt(x, y)
		if c.FG == customPal.Focus || c.FG == customPal.FocusBg || c.BG == customPal.Focus || c.BG == customPal.FocusBg {
			t.Fatalf("divider leaked Focus color under colliding theme at x=%d: %+v", x, c)
		}
	}
}
