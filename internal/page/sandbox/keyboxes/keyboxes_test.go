package keyboxes

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/render"
)

func sampleBindings() []audit.Binding {
	bs := []audit.Binding{
		{ID: "b.j", Key: "j", Mode: "normal", Action: "ui.motion", Enabled: true, Builtin: true},
		{ID: "b.k", Key: "k", Mode: "normal", Action: "ui.motion", Enabled: true, Builtin: true},
		{ID: "b.minor.a", Key: "a", Mode: "minor.task", Action: "task.add", Enabled: true, Builtin: true},
		{ID: "b.minor.A", Key: "A", Mode: "minor.task", Action: "task.archive", Enabled: true, Builtin: true},
		{ID: "b.clash.1", Key: "alt+k", Mode: "normal", Action: "act.one", Enabled: true, Priority: 50},
		{ID: "b.clash.2", Key: "alt+k", Mode: "normal", Action: "act.two", Enabled: true, Priority: 50},
		{ID: "b.ctrl.a", Key: "ctrl+d", Mode: "normal", Action: "ui.scroll", Enabled: true, Builtin: true},
		{ID: "b.f14", Key: "f14", Mode: "minor.pane.live", Action: "pane.detach", Enabled: true, Builtin: true},
		{ID: "b.F.a", Key: "F a", Mode: "normal", Action: "filter.all", Enabled: true, Builtin: true},
		{ID: "b.extra.pref", Key: "ctrl+x s", Mode: "normal", Action: "custom.save", Enabled: true},
	}
	// Fill all a-z under prefix g to test 0 a-z free card rendering.
	for ch := 'a'; ch <= 'z'; ch++ {
		bs = append(bs, audit.Binding{
			ID: "b.g." + string(ch), Key: "g " + string(ch), Mode: "normal", Action: "go." + string(ch), Enabled: true, Builtin: true,
		})
	}
	return bs
}

func TestCardTaxonomyAndPrefixDiscovery(t *testing.T) {
	cards := BuildCards(sampleBindings(), audit.SimContext{}, FilterAll, "")
	titles := make([]string, len(cards))
	for i, c := range cards {
		if c.Prefix != "" {
			titles[i] = "Prefix " + c.Prefix
		} else {
			titles[i] = c.Title
		}
	}
	for _, want := range []string{
		"Global a–z A–Z",
		"Symbols",
		"Fn Keys",
		"Prefix F",
		"Prefix ctrl+a",
		"Prefix ctrl+w",
		"Prefix ctrl+x",
		"Prefix g",
		"Prefix t",
		"Prefix y",
		"Prefix z",
	} {
		if !slices.Contains(titles, want) {
			t.Errorf("missing expected card %q in %v", want, titles)
		}
	}

	// Verify Prefix g STILL lists all 52 keys (a-z + A-Z) in-place, with used keys dimmed (PillUsed) instead of hidden!
	var gCard Card
	for _, c := range cards {
		if c.Prefix == "g" {
			gCard = c
		}
	}
	if len(gCard.Pills) != 52 || gCard.UsedCount != 26 || gCard.FreeLowerCount != 26 {
		t.Fatalf("unexpected Prefix g card: len=%d used=%d free=%d right=%q", len(gCard.Pills), gCard.UsedCount, gCard.FreeLowerCount, gCard.RightText)
	}
	if gCard.Pills[0].Key != "g a" || gCard.Pills[0].Status != PillUsed || gCard.Pills[26].Key != "g A" || gCard.Pills[26].Status != PillOpen {
		t.Fatalf("Prefix g ordering/status mismatch: [0]=%+v [26]=%+v", gCard.Pills[0], gCard.Pills[26])
	}

	// Verify Global card lists all 52 a-z + A-Z keys with accurate open/minor/used statuses.
	var alpha Card
	for _, c := range cards {
		if c.ID == "global:alpha" {
			alpha = c
		}
	}
	if len(alpha.Pills) != 52 {
		t.Fatalf("Global card len = %d, want 52 (a-z + A-Z)", len(alpha.Pills))
	}
	statusByKey := map[string]PillStatus{}
	for _, pl := range alpha.Pills {
		statusByKey[pl.Key] = pl.Status
	}
	if statusByKey["a"] != PillMinorOnly || statusByKey["j"] != PillUsed || statusByKey["q"] != PillOpen {
		t.Errorf("bad global classification: a=%v j=%v q=%v", statusByKey["a"], statusByKey["j"], statusByKey["q"])
	}

	// Modifier toggles (C, A, S, CMD, and combos) transform all cards into canonical key sequences.
	cmdCards := BuildCardsWithMods(sampleBindings(), audit.SimContext{}, FilterAll, ModCmd, "")
	if cmdCards[0].ModTag != "CMD" || cmdCards[0].Pills[0].Key != "super+a" {
		t.Fatalf("CMD toggle failed: modTag=%q first=%+v", cmdCards[0].ModTag, cmdCards[0].Pills[0])
	}
	if cmdCards[0].Pills[2].Key != "super+c" || cmdCards[0].Pills[2].Status != PillWarn {
		t.Fatalf("expected macOS-reserved super+c to carry informational PillWarn, got %+v", cmdCards[0].Pills[2])
	}
	comboCards := BuildCardsWithMods(sampleBindings(), audit.SimContext{}, FilterAll, ModCtrl|ModCmd, "")
	if comboCards[0].ModTag != "C+CMD" || comboCards[0].Pills[0].Key != "ctrl+super+a" {
		t.Fatalf("C+CMD combo failed: modTag=%q first=%+v", comboCards[0].ModTag, comboCards[0].Pills[0])
	}
}

func TestResponsiveColumnsEqualRowHeightAndWrapping(t *testing.T) {
	cases := []struct{ w, want int }{
		{160, 5}, {148, 5}, {147, 4}, {118, 4}, {117, 3}, {88, 3}, {87, 2}, {58, 2}, {57, 1}, {40, 1},
	}
	for _, tc := range cases {
		if got := ColumnsForWidth(tc.w); got != tc.want {
			t.Errorf("ColumnsForWidth(%d) = %d, want %d", tc.w, got, tc.want)
		}
	}

	cards := BuildCards(sampleBindings(), audit.SimContext{}, FilterOpen, "")
	lay := ComputeLayout(cards, 160)
	if lay.Cols != 5 {
		t.Fatalf("expected 5 columns at width 160, got %d", lay.Cols)
	}
	// All cards in the same grid row share identical height.
	rowH := map[int]int{}
	for _, pc := range lay.Cards {
		if prev, ok := rowH[pc.Row]; ok && prev != pc.Rect.H {
			t.Errorf("row %d card %q height=%d differs from sibling height=%d", pc.Row, pc.Card.ID, pc.Rect.H, prev)
		}
		rowH[pc.Row] = pc.Rect.H
		// Every pill fits inside its card inner bounds.
		for _, pp := range pc.Pills {
			if pp.Rect.X < pc.Rect.X+2 || pp.Rect.X+pp.Rect.W > pc.Rect.X+pc.Rect.W-2 {
				t.Errorf("pill %q rect %+v overflows card %q rect %+v", pp.Pill.Key, pp.Rect, pc.Card.ID, pc.Rect)
			}
		}
	}
}

func Test2DNavigationFiltersAndSearch(t *testing.T) {
	bs := sampleBindings()
	cards := BuildCards(bs, audit.SimContext{}, FilterOpen, "")
	lay := ComputeLayout(cards, 160)

	// Horizontal step moves pill-by-pill.
	next := lay.StepHorizontal(0, 1)
	if next != 1 || lay.StepHorizontal(next, -1) != 0 {
		t.Fatalf("horizontal step failed: next=%d", next)
	}
	// Vertical step moves down to a different pill row or card row.
	down := lay.StepVertical(0, 1)
	if down == 0 || lay.Pills[down].Rect.Y <= lay.Pills[0].Rect.Y {
		t.Fatalf("vertical down failed: from %+v to %+v", lay.Pills[0].Rect, lay.Pills[down].Rect)
	}
	// Card jump moves to next non-empty card.
	jumped := lay.StepCard(0, 1)
	if lay.Pills[jumped].Pill.CardIdx == lay.Pills[0].Pill.CardIdx {
		t.Fatalf("StepCard did not advance card: stayed at %d", lay.Pills[jumped].Pill.CardIdx)
	}

	// Clashes filter finds alt+k clash.
	clashCards := BuildCards(bs, audit.SimContext{}, FilterClashes, "")
	foundClash := false
	for _, c := range clashCards {
		for _, pl := range c.Pills {
			if pl.Key == "alt+k" && pl.Status == PillClash {
				foundClash = true
			}
		}
	}
	if !foundClash {
		t.Errorf("expected FilterClashes to include alt+k clash, got %+v", clashCards)
	}

	// Search by action ID matches bound pill in FilterUsed.
	usedSearch := BuildCards(bs, audit.SimContext{}, FilterUsed, "custom.save")
	if len(usedSearch) != 1 || len(usedSearch[0].Pills) != 1 || usedSearch[0].Pills[0].Key != "ctrl+x s" {
		t.Fatalf("expected search 'custom.save' to isolate 'ctrl+x s', got %+v", usedSearch)
	}
}

func TestRenderRegistersHitsAndExclusiveFocus(t *testing.T) {
	cards := BuildCards(sampleBindings(), audit.SimContext{}, FilterOpen, "")
	lay := ComputeLayout(cards, 160)
	sc := render.NewScreen(160, 30)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	area := render.Rect{X: 0, Y: 0, W: 160, H: 30}

	focusIdx := 2
	Render(sc, area, pal, lay, focusIdx, 0, true, FilterOpen, "")

	fp := lay.Pills[focusIdx]
	hit, ok := sc.FindHit("page", "keybox_pill", fp.Pill.Key, focusIdx)
	if !ok {
		t.Fatalf("expected HitZone for focused pill %q (idx=%d)", fp.Pill.Key, focusIdx)
	}
	// Verify focused pill uses pal.Focus background and NO other cell outside hit.Rect uses pal.Focus.
	focusCells := 0
	for y := range 30 {
		for x := range 160 {
			c := sc.CellAt(x, y)
			inFocused := hit.Rect.Contains(x, y)
			if c.BG == pal.Focus || c.FG == pal.Focus {
				if !inFocused {
					t.Errorf("pal.Focus leaked outside focused pill %+v at (%d,%d)", hit.Rect, x, y)
				}
				focusCells++
			}
		}
	}
	if focusCells == 0 {
		t.Errorf("expected focused pill %+v to paint pal.Focus background", hit.Rect)
	}
	if _, ok := sc.FindHit("page", "keybox_card", lay.Cards[0].Card.ID, 0); !ok {
		t.Errorf("expected HitZone for first card %q", lay.Cards[0].Card.ID)
	}
}

func pillFor(t *testing.T, bs []audit.Binding, ctx audit.SimContext, key string) Pill {
	t.Helper()
	var mods Mods
	if !strings.Contains(key, " ") {
		if strings.HasPrefix(key, "ctrl+") {
			mods |= ModCtrl
		}
		if strings.HasPrefix(key, "alt+") {
			mods |= ModAlt
		}
		if strings.HasPrefix(key, "super+") {
			mods |= ModCmd
		}
	}
	for _, c := range BuildCardsWithMods(bs, ctx, FilterAll, mods, "") {
		for _, pl := range c.Pills {
			if pl.Key == key {
				return pl
			}
		}
	}
	t.Fatalf("no pill for %q in %+v", key, ctx)
	return Pill{}
}

func TestPillsFollowTheSimulatedModeAndPage(t *testing.T) {
	bs := []audit.Binding{
		{ID: "rl.start", Key: "ctrl+a", Mode: "insert", Action: "ui.readline", Enabled: true},
		{ID: "rl.word", Key: "alt+f", Mode: "insert", Action: "ui.readline", Enabled: true},
		{ID: "live.zoom", Key: "ctrl+a z", Mode: "minor.pane.live", Action: "pane.zoom", Enabled: true},
		{ID: "live.detach", Key: "f14", Mode: "minor.pane.live", Action: "pane.detach", Enabled: true},
		{ID: "normal.tab", Key: "ctrl+a n", Mode: "normal", Action: "ui.tab", Enabled: true},
		{ID: "pick.first", Key: "g g", Mode: "picker", Action: "ui.motion", Enabled: true},
		{ID: "pick.down", Key: "j", Mode: "picker", Action: "ui.motion", Enabled: true},
		{ID: "feed.K", Key: "K", Mode: "normal", Action: "feed.kill", When: "page==feed && !hasFocus", Enabled: true},
		{ID: "task.x", Key: "x", Mode: "normal", Action: "ui.cut", Enabled: true},
		{ID: "task.xx", Key: "x p", Mode: "minor.task", Action: "task.paste", Enabled: true},
	}
	for _, tc := range []struct {
		ctx  audit.SimContext
		key  string
		want PillStatus
	}{
		{audit.SimContext{}, "ctrl+a", PillUsed}, // insert readline never meets the leader chords
		{audit.SimContext{}, "alt+f", PillOpen},
		{audit.SimContext{}, "K", PillOpen},
		{audit.SimContext{}, "x", PillWarn}, // normal and its minor modes do meet
		{audit.SimContext{Mode: "insert"}, "ctrl+a", PillUsed},
		{audit.SimContext{Mode: "insert"}, "alt+f", PillUsed},
		{audit.SimContext{Mode: "insert"}, "j", PillOpen},
		{audit.SimContext{Mode: "picker"}, "j", PillUsed},
		{audit.SimContext{Mode: "picker"}, "g g", PillUsed},
		{audit.SimContext{Mode: "terminal"}, "f14", PillUsed},
		{audit.SimContext{Mode: "terminal"}, "ctrl+a z", PillUsed},
		{audit.SimContext{Page: "feed"}, "K", PillUsed},
		{audit.SimContext{Page: "work"}, "K", PillOpen},
	} {
		if got := pillFor(t, bs, tc.ctx, tc.key); got.Status != tc.want {
			t.Errorf("%+v %q = status %d (%s), want %d", tc.ctx, tc.key, got.Status, got.Summary, tc.want)
		}
	}
}

func TestPillColorsDisambiguatedAndExclusiveFocus(t *testing.T) {
	pal := render.DefaultPalette()

	cases := []struct {
		name     string
		pill     Pill
		focused  bool
		fg, bg   any
		wantBold bool
	}{
		{"open-lower", Pill{Status: PillOpen, Upper: false}, false, pal.Cyan, pal.Bg, true},
		{"open-upper", Pill{Status: PillOpen, Upper: true}, false, pal.Cyan, pal.Bg, false},
		{"minor-lower", Pill{Status: PillMinorOnly, Upper: false}, false, pal.Violet, pal.Bg, true},
		{"minor-upper", Pill{Status: PillMinorOnly, Upper: true}, false, pal.Violet, pal.Bg, false},
		{"used", Pill{Status: PillUsed}, false, pal.Muted, pal.Surface, false},
		{"warn", Pill{Status: PillWarn}, false, pal.Amber, pal.Bg, true},
		{"clash", Pill{Status: PillClash}, false, pal.Rose, pal.Bg, true},
		{"focused", Pill{Status: PillOpen}, true, pal.Bg, pal.Focus, true},
	}
	for _, tc := range cases {
		fg, bg, bold := pillColors(tc.pill, tc.focused, pal)
		if fg != tc.fg || bg != tc.bg || bold != tc.wantBold {
			t.Errorf("%s: got (%v,%v,%v), want (%v,%v,%v)", tc.name, fg, bg, bold, tc.fg, tc.bg, tc.wantBold)
		}
		if !tc.focused && (fg == pal.Focus || bg == pal.Focus) {
			t.Errorf("%s: unfocused pill must never use pal.Focus", tc.name)
		}
	}

	openUpFG, _, _ := pillColors(Pill{Status: PillOpen, Upper: true}, false, pal)
	minorLowFG, _, _ := pillColors(Pill{Status: PillMinorOnly, Upper: false}, false, pal)
	if openUpFG == minorLowFG {
		t.Errorf("PillOpen uppercase and PillMinorOnly lowercase must not share foreground color %v", openUpFG)
	}
}

func TestDrawLegendColorsHitsActiveAndNarrow(t *testing.T) {
	pal := render.DefaultPalette()

	rowText := func(sc *render.Screen, y, w int) string {
		var b strings.Builder
		for x := range w {
			c := sc.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			if c.Rune == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(c.Rune)
			}
		}
		return b.String()
	}

	// Full width: all 5 legend pills match pillColors 1:1, register sandbox_filter hits, and never use pal.Focus.
	sc := render.NewScreen(100, 3)
	sc.BeginFrame(pal.Bg)
	DrawLegend(sc, render.Rect{X: 0, Y: 1, W: 100, H: 1}, pal, FilterAll)
	line := rowText(sc, 1, 100)
	for _, want := range []string{"Legend:", "Open", "Minor-only", "Used", "Warn", "Clash"} {
		if !strings.Contains(line, want) {
			t.Errorf("expected full legend to contain %q, got %q", want, line)
		}
	}
	for x := range 100 {
		c := sc.CellAt(x, 1)
		if c.FG == pal.Focus || c.BG == pal.Focus {
			t.Errorf("legend must never use pal.Focus at x=%d", x)
		}
	}
	for _, wantHit := range []struct {
		id     string
		filter Filter
		status PillStatus
	}{
		{"open", FilterOpen, PillOpen},
		{"minor", FilterMinorOnly, PillMinorOnly},
		{"used", FilterUsed, PillUsed},
		{"clashes", FilterClashes, PillClash},
	} {
		hit, ok := sc.FindHit("page", "sandbox_filter", wantHit.id, int(wantHit.filter))
		if !ok {
			t.Fatalf("missing sandbox_filter hit for legend %q", wantHit.id)
		}
		wantFG, wantBG, _ := pillColors(Pill{Status: wantHit.status}, false, pal)
		cell := sc.CellAt(hit.Rect.X+1, hit.Rect.Y)
		if cell.FG != wantFG || cell.BG != wantBG {
			t.Errorf("legend %q colors = (%v,%v), want pillColors (%v,%v)", wantHit.id, cell.FG, cell.BG, wantFG, wantBG)
		}
	}
	if warnCol := strings.Index(line, "Warn"); warnCol < 0 {
		t.Fatalf("legend missing Warn swatch: %q", line)
	} else {
		wantFG, wantBG, _ := pillColors(Pill{Status: PillWarn}, false, pal)
		cell := sc.CellAt(warnCol, 1)
		if cell.FG != wantFG || cell.BG != wantBG {
			t.Errorf("legend Warn colors = (%v,%v), want pillColors (%v,%v)", cell.FG, cell.BG, wantFG, wantBG)
		}
		if hit, ok := sc.HitAt(warnCol, 1); !ok || hit.Kind != "sandbox_filter" || hit.ID != "clashes" {
			t.Errorf("legend Warn hit = (%+v, %v), want sandbox_filter/clashes", hit, ok)
		}
	}

	// Active filter indicator appears on the active legend swatch.
	sc.BeginFrame(pal.Bg)
	DrawLegend(sc, render.Rect{X: 0, Y: 1, W: 100, H: 1}, pal, FilterMinorOnly)
	if activeLine := rowText(sc, 1, 100); !strings.Contains(activeLine, "● Minor-only") {
		t.Errorf("expected active indicator on Minor-only, got %q", activeLine)
	}

	// Narrow widths compact cleanly without clipping or overflowing right bound.
	for _, w := range []int{46, 38, 24} {
		scN := render.NewScreen(60, 3)
		scN.BeginFrame(pal.Bg)
		DrawLegend(scN, render.Rect{X: 2, Y: 1, W: w, H: 1}, pal, FilterAll)
		for x := 2 + w; x < 60; x++ {
			if c := scN.CellAt(x, 1); c.Rune != 0 && c.Rune != ' ' {
				t.Errorf("width %d overflowed past right edge at x=%d: %q", w, x, c.Rune)
			}
		}
		got := rowText(scN, 1, 2+w)
		if w == 46 && !strings.Contains(got, "Minor") {
			t.Errorf("expected compact 'Minor' at width 46, got %q", got)
		}
		if w == 38 && strings.Contains(got, "Legend:") {
			t.Errorf("expected tight width 38 to omit 'Legend:' prefix so swatches fit, got %q", got)
		}
	}
}

func TestTermKeyReservationsBadgeInspectorAndOptOut(t *testing.T) {
	reserved := map[string]keymap.TermReservation{
		"super+w":      {Key: "super+w", Terminal: "macos", Action: "close window"},
		"super+c":      {Key: "super+c", Terminal: "ghostty", Action: "copy_to_clipboard:mixed"},
		"super+,":      {Key: "super+,", Terminal: "ghostty", Action: "open_config:os_open"},
		"ctrl+super+f": {Key: "ctrl+super+f", Terminal: "ghostty", Action: "toggle_fullscreen"},
	}
	bs := append(sampleBindings(), audit.Binding{
		ID: "b.super.w", Key: "super+w", Mode: "normal", Action: "tab.close", Enabled: true,
	})

	cards := BuildCardsWithReserved(bs, audit.SimContext{}, FilterAll, ModCmd, "", reserved)
	findPill := func(cs []Card, key string) (Pill, bool) {
		for _, c := range cs {
			for _, pl := range c.Pills {
				if pl.Key == key {
					return pl, true
				}
			}
		}
		return Pill{}, false
	}

	// Unbound reserved super+c carries PillWarn, TermReserved metadata, and ⚠ badge glyph.
	plC, ok := findPill(cards, "super+c")
	if !ok || plC.Status != PillWarn || plC.TermReserved == nil || plC.TermReserved.Terminal != "ghostty" {
		t.Fatalf("unexpected super+c pill: %+v (ok=%v)", plC, ok)
	}
	if got := pillBadgeLabel(plC); got != "c⚠" {
		t.Errorf("pillBadgeLabel(super+c) = %q, want c⚠", got)
	}

	// Bound reserved super+w stays interactive/used while preserving TermReserved + ⚠ + subtle amber surface tint.
	plW, ok := findPill(cards, "super+w")
	if !ok || plW.Status != PillUsed || plW.TermReserved == nil || !strings.Contains(plW.Summary, "close window") {
		t.Fatalf("unexpected bound super+w pill: %+v (ok=%v)", plW, ok)
	}
	pal := render.DefaultPalette()
	fg, bg, _ := pillColors(plW, false, pal)
	if fg != pal.Amber || bg != pal.Surface || fg == pal.Focus || bg == pal.Focus {
		t.Errorf("bound reserved pill colors = (%v,%v), want subtle (Amber, Surface) without Focus", fg, bg)
	}

	// Symbols card & prefix chords under CMD also surface reservations.
	if plComma, ok := findPill(cards, "super+,"); !ok || plComma.Status != PillWarn || plComma.TermReserved == nil {
		t.Fatalf("expected super+, in Symbols card to carry PillWarn + TermReserved, got %+v (ok=%v)", plComma, ok)
	}
	if plChord, ok := findPill(cards, "g super+c"); !ok || plChord.Status != PillWarn || plChord.TermReserved == nil {
		t.Fatalf("expected g super+c chord to carry PillWarn + TermReserved, got %+v (ok=%v)", plChord, ok)
	}

	// Combined modifier C+CMD detects ctrl+super+f.
	combo := BuildCardsWithReserved(bs, audit.SimContext{}, FilterAll, ModCtrl|ModCmd, "", reserved)
	if plF, ok := findPill(combo, "ctrl+super+f"); !ok || plF.Status != PillWarn || plF.TermReserved == nil {
		t.Fatalf("expected ctrl+super+f to carry PillWarn + TermReserved, got %+v (ok=%v)", plF, ok)
	}

	// Search by terminal name or action finds matching reserved pills.
	searched := BuildCardsWithReserved(bs, audit.SimContext{}, FilterAll, ModCmd, "open_config", reserved)
	if _, ok := findPill(searched, "super+,"); !ok {
		t.Errorf("expected search 'open_config' to match super+,")
	}

	// Opt-out (nil reserved map) removes reservation annotations and restores PillOpen.
	off := BuildCardsWithReserved(bs, audit.SimContext{}, FilterAll, ModCmd, "", nil)
	if plOff, ok := findPill(off, "super+c"); !ok || plOff.Status != PillOpen || plOff.TermReserved != nil || pillBadgeLabel(plOff) != "c" {
		t.Fatalf("opt-out super+c = %+v (ok=%v), want PillOpen without reservation", plOff, ok)
	}

	// Render fits w⚠/c⚠ pills cleanly inside card bounds and keeps pal.Focus exclusive to focused pill.
	lay := ComputeLayout(cards, 140)
	sc := render.NewScreen(140, 30)
	sc.BeginFrame(pal.Bg)
	Render(sc, render.Rect{W: 140, H: 30}, pal, lay, 0, 0, true, FilterAll, "")
	if hit, ok := sc.FindHit("page", "keybox_pill", "super+c", plC.FlatIdx); !ok {
		t.Fatalf("expected clickable HitZone for reserved super+c pill")
	} else {
		cell := sc.CellAt(hit.Rect.X+1, hit.Rect.Y)
		if cell.FG == pal.Focus || cell.BG == pal.Focus {
			t.Errorf("unfocused reserved pill must never use pal.Focus")
		}
	}
}
