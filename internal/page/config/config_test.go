package config

import (
	"iter"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// world holds deterministic records for every noun plus optional overrides.
type world struct {
	page.Snapshot // unused methods
	byKind        map[string][]domain.Record
	filterModes   []domain.Record
	highlightOff  bool
	mode          string
}

var testSnapVer atomic.Int64

func (world) Version() int64 { return testSnapVer.Add(1) }
func (world) Epoch() int64   { return 0 }

func (w world) Records(kind string) iter.Seq[domain.Record] {
	if w.byKind != nil {
		if recs, ok := w.byKind[kind]; ok {
			return slices.Values(recs)
		}
	}
	return slices.Values([]domain.Record{
		{Kind: kind, ID: "one", Props: map[string]any{"title": "Alpha", "label": "Alpha"}},
		{Kind: kind, ID: "two", Props: map[string]any{"title": "Beta", "label": "Beta"}},
	})
}

func (w world) Latest(kind string, _ int) []domain.Record {
	if kind == "filter_mode" {
		return w.filterModes
	}
	return nil
}

func (w world) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), w.mode)
}

func (w world) Flag(setting string, fallback bool) bool {
	if setting == "ui.filter_highlight" && w.highlightOff {
		return false
	}
	return fallback
}

func (w world) Starred(domain.Record) bool        { return false }
func (w world) Style(string) (icon, color string) { return "◆", "cyan" }

func TestTabsWrapAndStartAtTheFirstRow(t *testing.T) {
	s, p := world{}, Spec().New()
	p.Do(page.Select{Index: 1}, s)
	for _, step := range []struct {
		in   page.Intent
		kind string
	}{
		{page.Column{Step: 1}, "binding"},
		{page.Column{Step: -2}, "harness"},
		{page.Column{Step: 1}, "mode"},
		{Tab(3), "setting"},
		{Tab(7), "filter_mode"},
	} {
		p.Do(step.in, s)
		if f := p.Facts(s); f.Focused.Kind != step.kind || f.Cursor.At != 0 {
			t.Fatalf("%+v went to %s row %d, want %s row 0", step.in, f.Focused.Kind, f.Cursor.At, step.kind)
		}
		p.Do(page.Select{Index: 1}, s)
	}
}

func TestActivateDependsOnTheNoun(t *testing.T) {
	s, p := world{}, Spec().New()
	run := func(index int) []page.Effect {
		p.Do(Tab(index), s)
		return p.Do(page.Command{Name: "activate"}, s)
	}
	for index, action := range map[int]string{0: "ui.minor_mode.toggle", 2: "record.set", 5: "schedule.toggle", 6: "pomodoro.toggle"} {
		got := run(index)
		if r, ok := got[0].(page.Run); !ok || r.Action != action {
			t.Errorf("tab %d asked for %+v, want %s", index, got, action)
		}
	}
	if got := run(4); got[0] != (page.UseProfile{ID: "one"}) {
		t.Errorf("a profile must become the active one, got %+v", got)
	}
	for _, index := range []int{1, 3, 7} {
		if f, ok := run(index)[0].(page.Form); !ok || f.Record.ID == "" {
			t.Errorf("tab %d must open the record's form, got %+v", index, run(index))
		}
	}
}

func TestSearchNarrowsEveryTab(t *testing.T) {
	s, p := world{}, Spec().New()
	p.Do(page.Select{Index: 1}, s)
	for _, r := range "BET" {
		p.Do(page.Search{Rune: r}, s)
	}
	p.Do(Tab(1), s)
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "two" {
		t.Fatalf("the search must follow to the next tab, got %+v", f)
	}
	for range "BET" {
		p.Do(page.Search{Op: "backspace"}, s)
	}
	p.Do(page.Search{Rune: 'z'}, s)
	p.Do(page.Search{Rune: 'z'}, s)
	if f := p.Facts(s); f.HasFocused || p.Do(page.Command{Name: "activate"}, s) != nil {
		t.Fatal("no match must leave nothing to activate")
	}
}

func TestBindingsKeyAndActionFilterModesAndHighlighting(t *testing.T) {
	s := world{
		byKind: map[string][]domain.Record{
			"binding": {
				{
					Kind: "binding", ID: "bind.filter",
					Props: map[string]any{"key": "ctrl+r", "mode": "insert", "action": "ui.filter_mode.cycle", "label": "filter mode", "enabled": true},
				},
				{
					Kind: "binding", ID: "bind.ctrlr.doc",
					Props: map[string]any{"key": "g h", "mode": "normal", "action": "ctrl+r.docs", "label": "ctrl+r help", "enabled": true},
				},
			},
		},
	}
	p := Spec().New()
	p.Do(Tab(1), s) // Bindings tab

	s.mode = "binding.key"
	for _, r := range "ctrl+r" {
		p.Do(page.Search{Rune: r}, s)
	}
	// In KEY mode, ONLY bind.filter (whose key is ctrl+r) matches — NOT bind.ctrlr.doc!
	f := p.Facts(s)
	if f.Cursor.Size != 1 || f.Focused.ID != "bind.filter" {
		t.Fatalf("binding.key mode must match only key='ctrl+r', got size=%d focused=%q", f.Cursor.Size, f.Focused.ID)
	}

	// Draw and confirm highlighted cells use Amber+Underline, NEVER pal.Focus!
	sc := render.NewScreen(120, 20)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{X: 0, Y: 0, W: 120, H: 20}, Palette: pal, Live: false}, s)

	var rowBuilder strings.Builder
	highlighted := 0
	rowY := rowsTop
	for x := 0; x < 120; x++ {
		cell := sc.CellAt(x, rowY)
		if cell.Rune != 0 {
			rowBuilder.WriteRune(cell.Rune)
		}
		if cell.FG == pal.Focus {
			t.Fatalf("unselected row cell %d must NEVER use pal.Focus", x)
		}
		if cell.FG == pal.Amber && (cell.Attrs&vt.AttrUnderline) != 0 {
			highlighted++
		}
	}
	if highlighted != len("ctrl+r") {
		t.Fatalf("expected %d highlighted cells for 'ctrl+r' in KEY mode, got %d (row=%q)", len("ctrl+r"), highlighted, rowBuilder.String())
	}

	// Verify ui.filter_highlight=false opt-out removes highlight attributes.
	sOff := s
	sOff.highlightOff = true
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{X: 0, Y: 0, W: 120, H: 20}, Palette: pal, Live: false}, sOff)
	for x := 0; x < 120; x++ {
		cell := sc.CellAt(x, rowY)
		if (cell.Attrs & vt.AttrUnderline) != 0 {
			t.Fatalf("opt-out ui.filter_highlight=false must disable match highlight at cell %d", x)
		}
	}

	// In binding.action the query "ctrl+r" matches ONLY bind.ctrlr.doc (action/label)!
	s.mode = "binding.action"
	if got := p.Facts(s).Extra["filterMode"]; got != "binding.action" {
		t.Fatalf("expected binding.action mode, got %q", got)
	}
	f = p.Facts(s)
	if f.Cursor.Size != 1 || f.Focused.ID != "bind.ctrlr.doc" {
		t.Fatalf("binding.action mode must match action/label only, got size=%d focused=%q", f.Cursor.Size, f.Focused.ID)
	}
}

func TestFilterModesTabExposesDefaultAndStoredRecords(t *testing.T) {
	s := world{}
	p := Spec().New()
	p.Do(Tab(7), s)
	f := p.Facts(s)
	if f.Cursor.Size != len(domain.DefaultFilterModes()) || f.Focused.Kind != "filter_mode" {
		t.Fatalf("Filter Modes tab expected %d default records, got size=%d focused=%+v", len(domain.DefaultFilterModes()), f.Cursor.Size, f.Focused)
	}
}

func TestClickTabsAndRowsWinZOrder(t *testing.T) {
	s, p := world{}, Spec().New()
	sc := render.NewScreen(120, 20)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 120, H: 20}, s)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 20}, Palette: pal, Live: true}, s)

	// Row 1 wins over list region fallback.
	z, ok := sc.HitAt(10, rowsTop+1)
	if !ok || z.Scope != "page" || z.Kind != "row" || z.Index != 1 {
		t.Fatalf("row hit = %+v (ok=%v), want row index 1", z, ok)
	}
	p.Do(page.Click{Kind: z.Kind, ID: z.ID, Index: z.Index}, s)
	if f := p.Facts(s); f.Cursor.At != 1 || f.Focused.ID != "two" {
		t.Fatalf("after clicking row 1: at=%d id=%q, want 1/two", f.Cursor.At, f.Focused.ID)
	}

	// Find tab 2 ("Themes") hit zone on y=1 and click it.
	var tabHit render.HitZone
	for x := 0; x < 120; x++ {
		if h, ok := sc.HitAt(x, 1); ok && h.Kind == "tab" && h.Index == 2 {
			tabHit = h
			break
		}
	}
	if tabHit.Kind != "tab" {
		t.Fatal("missing tab hit zone for tab 2")
	}
	p.Do(page.Click{Kind: tabHit.Kind, ID: tabHit.ID, Index: tabHit.Index}, s)
	if f := p.Facts(s); f.Focused.Kind != "theme" || f.Cursor.At != 0 {
		t.Fatalf("after clicking tab 2: kind=%q at=%d, want theme/0", f.Focused.Kind, f.Cursor.At)
	}
}

func TestSearchHighlightsInsideTheValueOfASetting(t *testing.T) {
	for query, want := range map[string]string{"away": "away", "true": "on", "turn": "turn"} {
		s := world{mode: "substring", byKind: map[string][]domain.Record{"setting": {
			{Kind: "setting", ID: "a", Props: map[string]any{"title": "A", "value": "when away", "options": []any{"ask", "when away"}}},
			{Kind: "setting", ID: "b", Props: map[string]any{"title": "B", "value": true, "valueType": "bool"}},
			{Kind: "setting", ID: "c", Props: map[string]any{"title": "C", "value": "pane,turn", "listOf": "noun"}},
		}}}
		p := Spec().New()
		p.Do(Tab(3), s)
		for _, r := range query {
			p.Do(page.Search{Rune: r}, s)
		}
		sc, pal, got := render.NewScreen(140, 20), render.DefaultPalette(), ""
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 20}, Palette: pal}, s)
		for x := range 140 {
			if cell := sc.CellAt(x, rowsTop); cell.Attrs&vt.AttrUnderline != 0 {
				got += string(cell.Rune)
			}
		}
		if got != want {
			t.Errorf("searching %q highlights %q, want %q", query, got, want)
		}
	}
}

type keyWorld struct {
	world
	keyHintsOff bool
	modeKeys    map[string]string
}

func (k keyWorld) Flag(setting string, fallback bool) bool {
	if setting == domain.ChromeKeyHintsSetting && k.keyHintsOff {
		return false
	}
	return k.world.Flag(setting, fallback)
}
func (k keyWorld) KeyFor(action string) string           { return k.modeKeys["normal:"+action] }
func (k keyWorld) KeyForMode(action, mode string) string { return k.modeKeys[mode+":"+action] }
func (k keyWorld) PageKey(string) string                 { return "" }
func (k keyWorld) MuxLeader() string                     { return "" }

func TestConfigTabStripShowsLiveSubtabKeycapAndHonorsOptOut(t *testing.T) {
	s := keyWorld{modeKeys: map[string]string{"minor.trait.tabs:ui.subtab.cycle": "tab"}}
	p := Spec().New()
	sc, pal := render.NewScreen(160, 20), render.DefaultPalette()
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 20}, Palette: pal, Live: true}, s)
	tabRow := ""
	for x := range 160 {
		cell := sc.CellAt(x, 1)
		if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
			t.Errorf("config tab strip cell (%d,1) must not use exclusive Focus color", x)
		}
		if cell.Rune == 0 {
			tabRow += " "
		} else {
			tabRow += string(cell.Rune)
		}
	}
	if !strings.Contains(tabRow, " tab ") {
		t.Errorf("expected live 'tab' keycap hint in Config tab strip, got:\n%s", tabRow)
	}

	s.keyHintsOff = true
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 20}, Palette: pal, Live: true}, s)
	offTabRow := ""
	for x := range 160 {
		r := sc.CellAt(x, 1).Rune
		if r == 0 {
			offTabRow += " "
		} else {
			offTabRow += string(r)
		}
	}
	if strings.Contains(offTabRow, " tab ") {
		t.Errorf("ui.chrome_key_hints=false must hide 'tab' keycap from Config tab strip, got:\n%s", offTabRow)
	}
}

func TestConfigFactsNewKindMatchesActiveTab(t *testing.T) {
	p := Spec().New()
	s := world{}
	for i, tb := range tabs() {
		p.Do(Tab(i), s)
		if got := p.Facts(s).NewKind; got != tb.kind {
			t.Fatalf("tab %d (%s): NewKind = %q, want %q", i, tb.label, got, tb.kind)
		}
	}
}
