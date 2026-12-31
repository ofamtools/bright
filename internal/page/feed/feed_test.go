package feed

import (
	"fmt"
	"iter"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	records  map[string][]domain.Record
	live     []domain.Record
	children map[string][]domain.Record
	alive    map[string]bool
	latest   map[string]time.Time
	recent   map[string][]string
	reply    domain.Ref
	replying bool
	dots     []domain.DotSpec
	dotFocus int
	flags    map[string]bool
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] { return slices.Values(f.records[kind]) }
func (f fakeSnap) Find(kind, _ string) []domain.Record         { return f.records[kind] }
func (f fakeSnap) Relations(string) []domain.Relation          { return nil }
func (f fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range f.records[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (f fakeSnap) Current(ref domain.Ref) (domain.Record, bool) { return f.Record(ref) }
func (f fakeSnap) LivePanes() iter.Seq[domain.Record]           { return slices.Values(f.live) }
func (f fakeSnap) ChildPanes(id string) []domain.Record         { return f.children[id] }
func (f fakeSnap) PaneAlive(id string) bool                     { return f.alive[id] }
func (f fakeSnap) AlivePanes() []string {
	var out []string
	for id, on := range f.alive {
		if on {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Tests change the records of a fakeSnap as they like, so each look finds a new version.
func (f fakeSnap) RecordsVersion(string) int64 { return fakeVersion.Add(1) }
func (f fakeSnap) Version() int64              { return fakeVersion.Add(1) }

func (f fakeSnap) Epoch() int64 { return 0 }

var fakeVersion atomic.Int64

func (f fakeSnap) PaneLatestTurn(id string) time.Time        { return f.latest[id] }
func (f fakeSnap) RecentLines(id string, _ int) []string     { return f.recent[id] }
func (f fakeSnap) LinkedTasks(domain.Ref) []string           { return nil }
func (f fakeSnap) Projects(domain.Ref) []domain.Record       { return nil }
func (f fakeSnap) Latest(kind string, _ int) []domain.Record { return f.records[kind] }
func (f fakeSnap) Replying() (domain.Ref, bool)              { return f.reply, f.replying }
func (f fakeSnap) TaskTitle(id string) string                { return id }
func (f fakeSnap) PaneTitle(id string) string                { return id }
func (f fakeSnap) Search() string                            { return "" }
func (f fakeSnap) Flag(name string, fallback bool) bool {
	if f.flags != nil {
		if v, ok := f.flags[name]; ok {
			return v
		}
	}
	return fallback
}
func (f fakeSnap) Starred(r domain.Record) bool             { return r.BoolProp("starred") }
func (f fakeSnap) Style(string) (string, string)            { return "◆", "cyan" }
func (f fakeSnap) Artifacts(string, string) []domain.Record { return nil }
func (f fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return f.dots, render.DotRenderOptions{FocusIdx: f.dotFocus}
}
func (f fakeSnap) FocusedDot() (domain.DotSpec, bool) {
	if f.dotFocus >= 0 && f.dotFocus < len(f.dots) {
		return f.dots[f.dotFocus], true
	}
	return domain.DotSpec{}, false
}

func TestComputeRowCols(t *testing.T) {
	cols := ComputeRowCols(3, 10, 140, 8)
	if cols.Gutter.W != gutterWidth || cols.Card.W != 56 {
		t.Fatalf("unexpected row cols: %+v", cols)
	}
	if cols.Shell.W < 40 || cols.Extra.W < 8 {
		t.Fatalf("missing side shell or extra dots area: %+v", cols)
	}
}

func TestFeedFilteringPagingAndCardModalPTY(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trA1 := domain.Record{ID: "tr-a1", Kind: "turn", CreatedAt: t0, Props: map[string]any{"prompt": "A1", "paneId": "p-a", "status": "done", "starred": true}}
	trA2 := domain.Record{ID: "tr-a2", Kind: "turn", CreatedAt: t0.Add(time.Minute), Props: map[string]any{"prompt": "A2", "paneId": "p-a", "status": "working", "unread": true}}
	trB1 := domain.Record{ID: "tr-b1", Kind: "turn", CreatedAt: t0.Add(30 * time.Second), Props: map[string]any{"prompt": "B1", "paneId": "p-b", "status": "done"}}
	sh := domain.Record{ID: "p-sh", Kind: "pane", Props: map[string]any{"title": "Shell", "harness": "shell", "runStatus": "idle"}}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn":     {trA1, trA2, trB1},
			"question": {{ID: "q-1", Kind: "question", Props: map[string]any{"title": "Q1", "status": "open"}}},
		},
		children: map[string][]domain.Record{"p-a": {sh}},
		alive:    map[string]bool{"p-a": true, "p-sh": true},
		latest:   map[string]time.Time{"p-a": trA2.CreatedAt, "p-b": trB1.CreatedAt},
		dotFocus: -1,
	}

	comp := composer.New()
	fullSpec, modalSpec := Specs(comp)
	p, m := fullSpec.New(), modalSpec.New()

	// Newest pane first; h/l pages pane turns.
	if got := p.Facts(s).Focused.ID; got != "tr-a2" {
		t.Fatalf("focused = %q, want tr-a2", got)
	}
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != "tr-a1" {
		t.Fatalf("after h: focused = %q, want tr-a1", got)
	}
	p.Do(page.Column{Step: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "tr-a2" {
		t.Fatalf("after l: focused = %q, want tr-a2", got)
	}

	// Live filter hides dead pane p-b; signals view switches to questions.
	p.Do(Filter("live"), s)
	if sz := p.Facts(s).Cursor.Size; sz != 1 {
		t.Fatalf("live filter size = %d, want 1", sz)
	}
	p.Do(Filter("signals"), s)
	if got := p.Facts(s).Focused.Kind; got != "question" {
		t.Fatalf("signals focused kind = %q, want question", got)
	}
	p.Do(Filter("reset"), s)

	// Card modal cycles 3 views independently and requests primary + side-shell terminals via Canvas.Terminal.
	m.Do(page.Show{Record: trA2}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	if p.Facts(s).Extra["view"] != "0" || m.Facts(s).Extra["view"] != "2" {
		t.Fatalf("expected inline view 0 and modal view 2, got inline=%s modal=%s", p.Facts(s).Extra["view"], m.Facts(s).Extra["view"])
	}
	var terms []page.Terminal
	m.Draw(page.Canvas{
		Screen:   render.NewScreen(120, 36),
		Area:     render.Rect{X: 10, Y: 4, W: 100, H: 28},
		Palette:  render.DefaultPalette(),
		Live:     true,
		Terminal: func(tm page.Terminal) { terms = append(terms, tm) },
	}, s)
	if len(terms) != 2 || terms[0].Pane != "p-a" || !terms[0].Focused || terms[1].Pane != "p-sh" || terms[1].Focused {
		t.Fatalf("modal PTY terminals = %+v", terms)
	}

	// Tab focuses side shell; attach emits Attach for side shell.
	m.Do(page.Command{Name: "tab"}, s)
	effs := m.Do(page.Command{Name: "attach"}, s)
	if len(effs) != 1 || effs[0] != (page.Attach{Pane: "p-sh"}) {
		t.Fatalf("attach effects = %+v, want Attach{p-sh}", effs)
	}
}

func TestFeedGuardsXAndDByComposerTextAndSignalsView(t *testing.T) {
	comp := composer.New()
	fullSpec, modalSpec := Specs(comp)
	p := fullSpec.New()
	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn":     {{ID: "tr-1", Kind: "turn", Props: map[string]any{"prompt": "hi", "paneId": "p1", "status": "done"}}},
			"question": {{ID: "q-1", Kind: "question", Props: map[string]any{"title": "Q1", "status": "open"}}},
		},
		dotFocus: -1,
	}

	// Verify key table guard for x (D now routes via minor.page.feed in bindings.json using Facts.Guards).
	foundX := false
	for _, k := range fullSpec.Keys {
		if k.Name == "x" && k.Mode == "normal" {
			foundX = true
			if k.When != "hasText && signals!=true" {
				t.Fatalf("feed key %q When = %q, want %q", "x", k.When, "hasText && signals!=true")
			}
		}
	}
	if !foundX {
		t.Fatalf("missing normal-mode key %q in feedKeys", "x")
	}

	// Empty composer -> hasText is absent -> x/D not captured
	f := p.Facts(s)
	if f.Extra["hasText"] == "true" || f.Guards["hasText"] == "true" {
		t.Fatalf("empty composer must not set hasText, got extra=%+v guards=%+v", f.Extra, f.Guards)
	}

	// Non-empty composer in cards view -> hasText=="true" && signals=="false" -> D/x captured
	for _, r := range "hello" {
		p.Do(page.Type{Rune: r}, s)
	}
	f = p.Facts(s)
	if f.Extra["hasText"] != "true" || f.Extra["signals"] != "false" || f.Guards["hasText"] != "true" || f.Guards["signals"] != "false" {
		t.Fatalf("non-empty cards view extra=%+v guards=%+v, want hasText=true signals=false", f.Extra, f.Guards)
	}

	// Signals view with non-empty composer -> signals=="true" -> x/D not captured
	p.Do(Filter("signals"), s)
	f = p.Facts(s)
	if f.Extra["signals"] != "true" || f.Guards["signals"] != "true" {
		t.Fatalf("signals view must set signals=true, got extra=%+v guards=%+v", f.Extra, f.Guards)
	}

	// Card modal includes ctrl+n / ctrl+p readline motions
	hasN, hasP := false, false
	for _, k := range modalSpec.Keys {
		if k.Name == "ctrl+n" && k.Intent == (page.Command{Name: "down"}) {
			hasN = true
		}
		if k.Name == "ctrl+p" && k.Intent == (page.Command{Name: "up"}) {
			hasP = true
		}
	}
	if !hasN || !hasP {
		t.Fatalf("card modal missing readline keys: ctrl+n=%v ctrl+p=%v", hasN, hasP)
	}
}

func TestFeedCardsAndSignalsViewport(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	turns := make([]domain.Record, 10)
	sigs := make([]domain.Record, 15)
	latest := map[string]time.Time{}
	alive := map[string]bool{}
	for i := range turns {
		pid := fmt.Sprintf("p-%02d", i)
		ts := t0.Add(time.Duration(i) * time.Minute)
		turns[i] = domain.Record{
			ID:        fmt.Sprintf("tr-%02d", i),
			Kind:      "turn",
			CreatedAt: ts,
			Props:     map[string]any{"prompt": fmt.Sprintf("Prompt %d", i), "paneId": pid, "status": "done"},
		}
		latest[pid] = ts
		alive[pid] = true
	}
	for i := range sigs {
		sigs[i] = domain.Record{
			ID:    fmt.Sprintf("q-%02d", i),
			Kind:  "question",
			Props: map[string]any{"title": fmt.Sprintf("Question %d", i), "status": "open"},
		}
	}
	s := fakeSnap{
		records:  map[string][]domain.Record{"turn": turns, "question": sigs},
		alive:    alive,
		latest:   latest,
		dotFocus: -1,
	}

	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	// Cards view: settle with compact height so only a subset of cards fit
	p.Do(page.Settle{W: 100, H: 24}, s)
	c := p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom <= 0 || c.ViewBottom >= len(turns)-1 {
		t.Fatalf("cards initial viewport = [%d,%d] has=%v (total %d)", c.ViewTop, c.ViewBottom, c.HasViewport, len(turns))
	}
	// Scroll to last turn
	p.Do(page.Select{Index: len(turns) - 1}, s)
	c = p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop == 0 || c.ViewBottom != len(turns)-1 {
		t.Fatalf("cards scrolled viewport = [%d,%d] has=%v, want top>0 bottom=%d", c.ViewTop, c.ViewBottom, c.HasViewport, len(turns)-1)
	}

	// Signals view: settle and scroll exposes sigList.ViewRange
	p.Do(Filter("signals"), s)
	p.Do(page.Settle{W: 100, H: 20}, s)
	c = p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom >= len(sigs)-1 {
		t.Fatalf("signals initial viewport = [%d,%d] has=%v (total %d)", c.ViewTop, c.ViewBottom, c.HasViewport, len(sigs))
	}
	p.Do(page.Select{Index: len(sigs) - 1}, s)
	c = p.Facts(s).Cursor
	if c.ViewTop == 0 || c.ViewBottom != len(sigs)-1 {
		t.Fatalf("signals scrolled viewport = [%d,%d], want top>0 bottom=%d", c.ViewTop, c.ViewBottom, len(sigs)-1)
	}
}

type versionedFeed struct {
	fakeSnap
	version   int64
	documents int
}

func (s *versionedFeed) Version() int64              { return s.version }
func (s *versionedFeed) RecordsVersion(string) int64 { return s.version }
func (s *versionedFeed) Records(kind string) iter.Seq[domain.Record] {
	if kind == "document" {
		s.documents++
	}
	return s.fakeSnap.Records(kind)
}

func TestFeedReusesCardsAndRefreshesLiveText(t *testing.T) {
	tr := domain.Record{Kind: "turn", ID: "new", CreatedAt: time.Unix(1, 0), Props: map[string]any{"paneId": "p", "prompt": "Hello"}}
	old := domain.Record{Kind: "turn", ID: "old", Props: map[string]any{"paneId": "p"}}
	s := &versionedFeed{fakeSnap: fakeSnap{
		records: map[string][]domain.Record{"turn": {tr, old}},
		alive:   map[string]bool{"p": true}, recent: map[string][]string{"p": {"before"}},
	}}
	spec, _ := Specs(nil)
	p := spec.New().(*Page)
	first := p.filteredTurns(s)
	if again := p.filteredTurns(s); &first[0] != &again[0] || first[0].ID != "new" {
		t.Fatal("card order was rebuilt or wrong")
	}
	p.Do(SetPaneTurn("p", 1), s)
	if p.filteredTurns(s)[0].ID != "old" {
		t.Fatal("paging left a stale card")
	}
	s.reply, s.replying = tr.Ref(), true
	if p.filteredTurns(s)[0].ID != "new" {
		t.Fatal("reply left a stale card")
	}

	read := func(width int) []string {
		_, answer, _, _ := p.measureStackedCard(tr, width, 24, s)
		return answer
	}
	original := read(60)
	if again := read(60); len(original) == 0 || &original[0] != &again[0] {
		t.Fatal("preview was rebuilt")
	}
	if narrow := read(30); &original[0] == &narrow[0] {
		t.Fatal("width change missed")
	}
	s.recent["p"][0] = "after"
	if got := read(30); !slices.Contains(got, "after") {
		t.Fatalf("stale live tail %q", got)
	}
	p.signalRecords(s)
	p.signalRecords(s)
	if s.documents != 1 {
		t.Fatalf("read documents %d times", s.documents)
	}
	s.records["document"] = []domain.Record{{Kind: "document", ID: "doc"}}
	s.version++
	if len(p.signalRecords(s)) != 1 {
		t.Fatal("new signal missed")
	}
}

func TestFeedKeepsPlaceWhenFocusedCardLeaves(t *testing.T) {
	turns := make([]domain.Record, 30)
	for i := range turns {
		id := fmt.Sprintf("turn-%02d", i)
		turns[i] = domain.Record{Kind: "turn", ID: id, Props: map[string]any{
			"prompt": id, "paneId": id, "status": "done", "unread": i != 15,
		}}
	}
	s := fakeSnap{records: map[string][]domain.Record{"turn": turns}, dotFocus: -1}
	spec, _ := Specs(composer.New())
	p := spec.New()
	size := page.Settle{W: 100, H: 30}
	p.Do(size, s)
	p.Do(page.Select{Index: 15}, s)
	top := p.Facts(s).Cursor.ViewTop
	p.Do(Filter("unread"), s)
	if f := p.Facts(s); top == 0 || f.Cursor.ViewTop != top || f.Cursor.At != 15 || f.Focused.ID != turns[16].ID {
		t.Fatalf("filter from top %d: cursor %+v on %s", top, f.Cursor, f.Focused.ID)
	}
	p.Do(page.Select{Index: 28}, s)
	s.records["turn"] = turns[:29]
	p.Do(size, s)
	if f := p.Facts(s); f.Cursor.At != 27 || f.Cursor.ViewTop == 0 || f.Focused.ID != turns[28].ID {
		t.Fatalf("last removed: cursor %+v on %s", f.Cursor, f.Focused.ID)
	}
	p.Do(page.Wheel{Delta: -1}, s)
	if f := p.Facts(s); f.Cursor.At != 26 {
		t.Fatalf("wheel up after last removed: cursor %+v", f.Cursor)
	}
}

func TestPaneRepliedAdvancesFeedAndCardModalToLatestTurn(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	mkTurn := func(id, pane, prompt string, mins int) domain.Record {
		return domain.Record{
			ID: id, Kind: "turn", CreatedAt: t0.Add(time.Duration(mins) * time.Minute),
			Props: map[string]any{"prompt": prompt, "paneId": pane, "status": "done"},
		}
	}
	trA1 := mkTurn("tr-a1", "p-a", "First", 1)
	trA2 := mkTurn("tr-a2", "p-a", "Second", 2)
	trA3 := mkTurn("tr-a3", "p-a", "Third", 3)
	trB1 := mkTurn("tr-b1", "p-b", "Other", 2)
	s := fakeSnap{
		records:  map[string][]domain.Record{"turn": {trA1, trA2, trA3, trB1}},
		alive:    map[string]bool{"p-a": true, "p-b": true},
		latest:   map[string]time.Time{"p-a": trA3.CreatedAt, "p-b": trB1.CreatedAt},
		dotFocus: -1,
	}

	fullSpec, modalSpec := Specs(composer.New())
	fp := fullSpec.New().(*Page)
	modal := modalSpec.New().(*Card)

	// Page back on p-a to oldest turn (offset 2 -> tr-a1), and open Card modal on tr-a1.
	fp.Do(SetPaneTurn("p-a", 2), s)
	if got := fp.Facts(s).Focused.ID; got != "tr-a1" {
		t.Fatalf("expected feed focused on tr-a1 at offset 2, got %s", got)
	}
	modal.Do(page.Show{Record: trA1}, s)
	if got := modal.Facts(s).Focused.ID; got != "tr-a1" {
		t.Fatalf("expected modal focused on tr-a1, got %s", got)
	}

	// Unrelated pane reply must leave p-a's offset and modal untouched.
	fp.Do(page.PaneReplied{PaneID: "p-b", TurnID: "tr-b2"}, s)
	modal.Do(page.PaneReplied{PaneID: "p-b", TurnID: "tr-b2"}, s)
	if fp.paneTurnIdx["p-a"] != 2 || modal.Facts(s).Focused.ID != "tr-a1" {
		t.Fatalf("unrelated PaneReplied disturbed p-a: idx=%d modal=%s", fp.paneTurnIdx["p-a"], modal.Facts(s).Focused.ID)
	}

	// Submit reply to p-a -> new tr-a4 arrives and both Feed card & Card modal advance to tr-a4.
	trA4 := mkTurn("tr-a4", "p-a", "Just submitted", 4)
	s.records["turn"] = append(s.records["turn"], trA4)
	s.latest["p-a"] = trA4.CreatedAt
	fp.Do(page.PaneReplied{PaneID: "p-a", TurnID: "tr-a4"}, s)
	modal.Do(page.PaneReplied{PaneID: "p-a", TurnID: "tr-a4"}, s)

	if fp.paneTurnIdx["p-a"] != 0 {
		t.Fatalf("expected paneTurnIdx[p-a] reset to 0, got %d", fp.paneTurnIdx["p-a"])
	}
	if got := fp.Facts(s).Focused.ID; got != "tr-a4" {
		t.Fatalf("expected feed card to show newest turn tr-a4, got %s", got)
	}
	if got := modal.Facts(s).Focused.ID; got != "tr-a4" {
		t.Fatalf("expected card modal to advance to tr-a4, got %s", got)
	}
}
