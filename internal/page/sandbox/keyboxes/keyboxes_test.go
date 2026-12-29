package keyboxes

import (
	"slices"
	"strings"
	"testing"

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
	cards := BuildCards(sampleBindings(), audit.SimContext{}, FilterOpen, "")
	titles := make([]string, len(cards))
	for i, c := range cards {
		if c.Prefix != "" {
			titles[i] = "Prefix " + c.Prefix
		} else {
			titles[i] = c.Title
		}
	}
	for _, want := range []string{
		"Open Lowercase (Global)",
		"Minor-Only Lowercase",
		"Open Uppercase (Global)",
		"Minor-Only Uppercase",
		"Open Symbols",
		"Open Ctrl+Keys",
		"Open Alt+Keys",
		"Open Function Keys",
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

	// Verify Prefix g shows 0 a-z free cleanly.
	var gCard Card
	for _, c := range cards {
		if c.Prefix == "g" {
			gCard = c
		}
	}
	if gCard.FreeLowerCount != 0 || gCard.UsedCount != 26 || !strings.Contains(gCard.RightText, "26 used · 0 a-z free") {
		t.Fatalf("unexpected Prefix g card: %+v", gCard)
	}

	// Verify Minor-Only Lowercase contains 'a' and Open Lowercase does not.
	var openLow, minorLow []string
	for _, c := range cards {
		switch c.ID {
		case "open:lower":
			for _, pl := range c.Pills {
				openLow = append(openLow, pl.Key)
			}
		case "minor:lower":
			for _, pl := range c.Pills {
				minorLow = append(minorLow, pl.Key)
			}
		}
	}
	if !slices.Contains(minorLow, "a") || slices.Contains(openLow, "a") || slices.Contains(openLow, "j") {
		t.Errorf("bad lower classification: open=%v minor=%v", openLow, minorLow)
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
	for _, c := range BuildCards(bs, ctx, FilterAll, "") {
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
