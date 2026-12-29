package today

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	records       []domain.Record
	live          []domain.Record
	flags         map[string]bool
	dots          []domain.DotSpec
	onDot         bool // the focus is on the first dot
}

func (d data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	opts := render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}
	if d.onDot {
		opts.FocusIdx = 0
	}
	return d.dots, opts
}
func (d data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Flag(setting string, fallback bool) bool {
	if v, ok := d.flags[setting]; ok {
		return v
	}
	return fallback
}

func (d data) TaskTree() []domain.Record { return slices.Collect(d.Records("task")) }
func (d data) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range d.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (d data) LivePanes() iter.Seq[domain.Record] { return slices.Values(d.live) }
func (d data) Now() time.Time                     { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local) }

func task(id string, days ...any) domain.Record {
	return domain.Record{Kind: "task", ID: id, Props: map[string]any{"title": id, "todayDate": days[0], "todayHistory": days}}
}

func sample() data {
	return data{records: []domain.Record{task("a", "2026-12-23"), task("b", "2026-12-23", "2026-12-20"), task("c", "2026-12-23"), task("old", "2026-12-20")}}
}

func views() (full, modal page.Page) {
	f, m := Specs()
	return f.New(), m.New()
}

func do(p page.Page, s page.Snapshot, commands ...string) (out []page.Effect) {
	for _, c := range commands {
		out = p.Do(page.Command{Name: c}, s)
	}
	return out
}

func at(p page.Page, s page.Snapshot) string {
	f := p.Facts(s)
	return f.Extra["date"] + " " + f.Focused.ID
}

func TestBothViewsShareTheDayButNotTheCursor(t *testing.T) {
	s := sample()
	full, modal := views()
	full.Do(page.Select{Index: 2}, s)
	do(modal, s, "next")
	if at(full, s) != "2026-12-23 c" || at(modal, s) != "2026-12-23 b" {
		t.Fatalf("page at %s, modal at %s", at(full, s), at(modal, s))
	}
	do(modal, s, "older", "older") // the oldest day is the last one
	if at(full, s) != "2026-12-20 b" || at(modal, s) != "2026-12-20 b" {
		t.Fatalf("after a step back: page at %s, modal at %s", at(full, s), at(modal, s))
	}
	do(full, s, "newer", "newer")
	do(modal, s, "next", "next", "next")
	if at(full, s) != "2026-12-23 a" || at(modal, s) != "2026-12-23 c" {
		t.Fatalf("after a step forward: page at %s, modal at %s", at(full, s), at(modal, s))
	}
	modal.Do(page.Show{}, s)
	if at(modal, s) != "2026-12-23 a" {
		t.Fatalf("a modal must open on the first row, got %s", at(modal, s))
	}
}

func TestModalClosesBeforeItLeaves(t *testing.T) {
	s := sample()
	full, modal := views()
	for _, name := range []string{"add", "checklist"} {
		want := do(full, s, name)
		got := do(modal, s, name)
		if len(want) != 1 || !reflect.DeepEqual(got, append([]page.Effect{page.Close{}}, want...)) {
			t.Errorf("%s: the page asks for %v and the modal for %v", name, want, got)
		}
	}
	if got := do(modal, s, "page"); !reflect.DeepEqual(got, []page.Effect{page.Close{}, page.GoTo{Page: "today"}}) {
		t.Errorf("page: got %v", got)
	}
	if got := do(modal, data{}, "toggle"); got != nil {
		t.Errorf("an empty list has nothing to toggle, got %v", got)
	}
}

func TestChecklistStartsFromLinkedWork(t *testing.T) {
	s := sample()
	s.records = append(s.records,
		domain.Record{Kind: "decision", ID: "q", Props: map[string]any{"title": "Which?", "status": "open", "paneId": "p-live"}})
	s.live = []domain.Record{{Kind: "pane", ID: "p-live", Props: map[string]any{"title": "Live", "taskId": "a", "alive": true}}}
	full, _ := views()
	open := do(full, s, "checklist")[0].(page.Open)
	if open.Ref != (domain.Ref{Kind: "document", ID: "doc-today-a"}) || open.Missing["status"] != "blocked" {
		t.Fatalf("a question from a live pane of the task must count: %+v", open)
	}
}

func TestDrawChangesNothing(t *testing.T) {
	s := sample()
	full, modal := views()
	do(modal, s, "next")
	for _, p := range []page.Page{full, modal} {
		screen := render.NewScreen(100, 30)
		before := p.Facts(s)
		p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 100, H: 30}, Live: true}, s)
		if !reflect.DeepEqual(before, p.Facts(s)) {
			t.Error("Draw changed the page")
		}
	}
}

func TestModalReadlineWrapDeleteAndViewport(t *testing.T) {
	s := sample()
	_, modalSpec := Specs()
	modal := modalSpec.New()

	// ctrl+p wraps from 0 to last (2); ctrl+n wraps from 2 to 0
	do(modal, s, "previous_wrap")
	if got := modal.Facts(s).Cursor.At; got != 2 {
		t.Fatalf("ctrl+p wrap from 0 = %d, want 2", got)
	}
	do(modal, s, "next_wrap")
	if got := modal.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("ctrl+n wrap from 2 = %d, want 0", got)
	}

	// d in modal has When=="hasTask" and emits page.Bound{Action:"record.delete"}
	foundD := false
	for _, k := range modalSpec.Keys {
		if k.Name == "d" && k.Mode == "normal" {
			foundD = true
			if k.When != "hasTask" {
				t.Fatalf("modal d When = %q, want hasTask", k.When)
			}
		}
	}
	if !foundD {
		t.Fatal("today modal missing d key")
	}
	if eff := do(modal, s, "delete"); !reflect.DeepEqual(eff, []page.Effect{page.Bound{Action: "record.delete"}}) {
		t.Fatalf("modal delete gave %+v", eff)
	}
	if modal.Facts(s).Extra["hasTask"] != "true" {
		t.Fatalf("expected hasTask=true, got %+v", modal.Facts(s).Extra)
	}

	// Viewport tracks scrolled window on long task list
	var many []domain.Record
	for i := range 20 {
		many = append(many, task(fmt.Sprintf("t-%02d", i), "2026-12-23"))
	}
	big := data{records: many}
	full, _ := views()
	full.Do(page.Settle{W: 100, H: 14}, big)
	c := full.Facts(big).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom >= 19 {
		t.Fatalf("today initial viewport = [%d,%d] has=%v", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	full.Do(page.Select{Index: 19}, big)
	c = full.Facts(big).Cursor
	if c.ViewTop == 0 || c.ViewBottom != 19 {
		t.Fatalf("today scrolled viewport = [%d,%d], want top>0 bottom=19", c.ViewTop, c.ViewBottom)
	}
}

func TestClickRowInFullAndModalViews(t *testing.T) {
	s := sample()
	full, modal := views()
	pal := render.DefaultPalette()

	for _, tc := range []struct {
		name  string
		p     page.Page
		scope string
	}{
		{"full", full, "page"},
		{"modal", modal, "modal"},
	} {
		sc := render.NewScreen(100, 24)
		tc.p.Do(page.Settle{W: 100, H: 24}, s)
		sc.BeginFrame(pal.Bg)
		tc.p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, s)

		var hit render.HitZone
		for y := range 24 {
			if hz, ok := sc.HitAt(10, y); ok && hz.Scope == tc.scope && hz.Kind == "row" && hz.Index == 2 {
				hit = hz
				break
			}
		}
		if hit.Kind != "row" {
			t.Fatalf("%s: missing row 2 hit zone (scope=%s)", tc.name, tc.scope)
		}
		tc.p.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index}, s)
		if f := tc.p.Facts(s); f.Cursor.At != 2 || f.Focused.ID != "c" {
			t.Fatalf("%s: after clicking row 2 got at=%d id=%q, want 2/c", tc.name, f.Cursor.At, f.Focused.ID)
		}
	}
}

func TestDotsLeaveTheSelectedTextWhole(t *testing.T) {
	s := sample()
	s.records[0].Props["title"] = strings.Repeat("abcdefghi ", 14) + "end"
	s.dots = []domain.DotSpec{{Kind: "page", Glyph: "▤"}, {Kind: "pr", Glyph: "⌥"}}
	full, modal := views()
	for name, p := range map[string]page.Page{"page": full, "modal": modal} {
		screen := render.NewScreen(100, 40)
		p.Do(page.Settle{W: 100, H: 40}, s)
		p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 100, H: 40}, Palette: render.DefaultPalette(), Live: true}, s)
		listW := 100
		if name == "page" {
			listW = 42 // the list, without the detail panel
		}
		var list, all strings.Builder
		for y := range 40 {
			for x := range 100 {
				r := screen.CellAt(x, y).Rune
				all.WriteRune(r)
				if x < listW {
					list.WriteRune(r)
				}
			}
		}
		if got := strings.Count(list.String(), "abcdefghi"); got != 14 {
			t.Errorf("%s: %d of 14 words of the selected task are shown", name, got)
		}
		if got := strings.Count(all.String(), "▤"); got != 3 {
			t.Errorf("%s: dots of %d of the 3 tasks are shown", name, got)
		}
	}
}

func TestDetailPanelMakesRoomForTheWholeTaskAndItsDots(t *testing.T) {
	s := sample()
	s.records[0].Props["body"] = "first line\nsecond line\nthird line"
	s.dots = []domain.DotSpec{{Kind: "page", Glyph: "▤", Label: "A page"}}
	const rightX = 2 + 40 + 2 // 42% of 96 cells, the line between, and the margin
	panel := func(h int) (lines []string) {
		full, _ := views()
		screen := render.NewScreen(100, h)
		full.Do(page.Settle{W: 100, H: h}, s)
		full.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 100, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
		for _, line := range strings.Split(screenPlain(screen), "\n")[:h] {
			lines = append(lines, strings.TrimSpace(string([]rune(line)[rightX:])))
		}
		return lines
	}
	for onDot, dotRows := range map[bool]int{false: 1, true: 2} {
		s.onDot = onDot
		lines := panel(30)
		for i, want := range []string{"◆ first line", "second line", "third line"} {
			if lines[2+i] != want {
				t.Errorf("focused dot %v: line %d of the task is %q, want %q", onDot, i, lines[2+i], want)
			}
		}
		at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "WHAT YOU CAN DO") })
		if want := 2 + 3 + 2 + dotRows + 1; at != want { // the task, status and day, dots, an empty line
			t.Errorf("focused dot %v: what you can do begins on line %d, want %d:\n%s", onDot, at, want, strings.Join(lines, "\n"))
		}
	}
	s.records[0].Props["body"] = strings.Repeat("line\n", 40)
	if lines := panel(20); lines[19] != "" || !slices.ContainsFunc(lines, func(l string) bool {
		return strings.Contains(l, "NEEDS_YOU") || strings.Contains(l, "ACTIVE") || strings.Contains(l, "GOOD")
	}) {
		t.Errorf("a long task must leave room for its status and stay above the last line:\n%s", strings.Join(lines, "\n"))
	}
}

func TestFoldingFromASubtaskGoesToItsParent(t *testing.T) {
	s := sample()
	s.records[0].Props["dispatchedAt"] = "2026-12-23T10:00:00Z"
	s.records[1].Props["parentId"] = "a"
	p, _ := views()
	p.Facts(s)
	p.Do(Fold("expand", "a"), s)
	p.Facts(s)
	do(p, s, "next")
	if got := at(p, s); got != "2026-12-23 b" {
		t.Fatalf("the focus is on %s, not on the subtask", got)
	}
	p.Do(Fold("collapse", ""), s)
	if got := at(p, s); got != "2026-12-23 a" {
		t.Errorf("after folding the focus is on %s", got)
	}
}
