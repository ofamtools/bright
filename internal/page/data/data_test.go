package data

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// world has two nouns with n records each. Find matches a record's whole ID.
type world struct {
	page.Snapshot // unused methods
	n             int
}

var testSnapVer atomic.Int64

func (world) Version() int64 { return testSnapVer.Add(1) }
func (world) Epoch() int64   { return 0 }
func (world) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (world) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w world) Schemas() []domain.NounSchema {
	return []domain.NounSchema{{Kind: "task"}, {Kind: "link"}}
}

func (w world) Find(kind, search string) []domain.Record {
	var out []domain.Record
	for i := range w.n {
		if id := fmt.Sprintf("%s-%d", kind, i); strings.Contains(id, search) {
			out = append(out, domain.Record{Kind: kind, ID: id})
		}
	}
	return out
}

func (w world) Count(string) int                           { return w.n }
func (w world) Starred(domain.Record) bool                 { return false }
func (w world) Flag(_ string, fallback bool) bool          { return fallback }
func (w world) Record(domain.Ref) (domain.Record, bool)    { return domain.Record{}, false }
func (w world) Records(string) iter.Seq[domain.Record]     { return slices.Values([]domain.Record(nil)) }
func (w world) Text(rec domain.Record, prop string) string { return rec.ID }

func focused(p page.Page, s page.Snapshot) string { return p.Facts(s).Focused.ID }

func TestNounsAndTableKeepTheirOwnCursors(t *testing.T) {
	s, p := world{n: 5}, Spec().New()
	if f := p.Facts(s); f.Extra["focus"] != "nouns" || f.Cursor.Size != 2 || f.NewKind != "task" {
		t.Fatalf("the page must open on its nouns, got %+v", f)
	}
	p.Do(page.Column{Step: 1}, s)
	p.Do(page.Select{Index: 3}, s)
	p.Do(page.Column{Step: -1}, s)
	if got := focused(p, s); got != "task-3" {
		t.Fatalf("switching sides moved the row to %s", got)
	}
	p.Do(page.Select{Index: 1}, s)
	if got := focused(p, s); got != "link-0" {
		t.Fatalf("another noun must start at its first row, got %s", got)
	}
	p.Do(Noun(0), s)
	if f := p.Facts(s); f.Extra["focus"] != "table" || f.Focused.ID != "task-0" {
		t.Fatalf("Noun must show that noun's table, got %+v", f)
	}
}

func TestOpenAsksForTheFocusedRecord(t *testing.T) {
	s, p := world{n: 3}, Spec().New()
	p.Do(Table(), s)
	p.Do(page.Select{Index: 2}, s)
	open := page.Command{Name: "open"}
	got := p.Do(open, s)
	if want := []page.Effect{page.Open{Ref: domain.Ref{Kind: "task", ID: "task-2"}}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("open asked for %v, want %v", got, want)
	}
	if got := p.Do(open, world{}); got != nil {
		t.Fatalf("an empty table has nothing to open, got %v", got)
	}
}

func TestSearchNarrowsTheTable(t *testing.T) {
	s, p := world{n: 20}, Spec().New()
	p.Do(Table(), s)
	p.Do(page.Select{Index: 5}, s)
	p.Do(page.Search{Rune: '7'}, s)
	f := p.Facts(s)
	if f.Cursor.At != 0 || f.Cursor.Size != 2 || f.Focused.ID != "task-7" || f.Search.Text != "7" || f.Search.Caret != 1 {
		t.Fatalf("typing must narrow the table and go to its first row, got %+v", f)
	}
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Search{Op: "clear"}, s)
	if f := p.Facts(s); f.Cursor.At != 1 || f.Cursor.Size != 20 || f.Search.Text != "" {
		t.Fatalf("clearing must restore the rows and leave the cursor, got %+v", f)
	}
}

// The shell sends Settle before Draw, and Draw then shows the cursor's row.
func TestTableScrollsToTheCursor(t *testing.T) {
	const w, h = 80, 20
	s, p, sc := world{n: 50}, Spec().New(), render.NewScreen(w, h)
	p.Do(Table(), s)
	p.Do(page.Select{Index: 49}, s)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	if last := sc.CellAt(26, h-2).Rune; last != '▌' {
		t.Fatalf("the last line must be the focused last row, got %q", last)
	}
}

func TestInsetGoesBelowTheCursorAndScrollsBack(t *testing.T) {
	s, p := world{n: 30}, Spec().New()
	p.Do(Table(), s)
	p.Do(page.Show{Record: domain.Record{Kind: "task", ID: "task-29"}}, s)
	p.Do(page.Settle{W: 80, H: 20}, s)

	var at render.Rect
	c := page.Canvas{Screen: render.NewScreen(80, 20), Area: render.Rect{W: 80, H: 20}, Live: true}
	c.Inset = page.NewInset(domain.Ref{Kind: "task", ID: "task-29"},
		func(w, room int) (int, int) { return 6, 6 }, func(r render.Rect) { at = r })
	p.Draw(c, s)
	if at.Y != 13 || at.H != 6 {
		t.Errorf("inset at %+v, want the last 6 lines of the table", at)
	}
	if row := c.Screen.CellAt(at.X, at.Y-1).Rune; row != '▌' {
		t.Errorf("above the inset is %q, want the cursor's row", row)
	}

	top := p.(*Page).rows.Top()
	c.Inset = page.Inset{}
	p.Do(page.Settle{W: 80, H: 20}, s)
	if p.Draw(c, s); p.(*Page).rows.Top() != top || top != 16 {
		t.Errorf("top = %d, want the table where it was", top)
	}
}

type treeWorld struct {
	page.Snapshot
	schemas []domain.NounSchema
	recs    map[string][]domain.Record
	treeDef bool
}

func (treeWorld) Version() int64 { return testSnapVer.Add(1) }
func (treeWorld) Epoch() int64   { return 0 }
func (treeWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (treeWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w treeWorld) Schemas() []domain.NounSchema            { return w.schemas }
func (w treeWorld) Find(kind, _ string) []domain.Record     { return w.recs[kind] }
func (w treeWorld) Count(kind string) int                   { return len(w.recs[kind]) }
func (w treeWorld) Starred(domain.Record) bool              { return false }
func (w treeWorld) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (w treeWorld) Records(string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}
func (w treeWorld) Flag(k string, fallback bool) bool {
	if k == "ui.data_tree_default" {
		return w.treeDef
	}
	return fallback
}
func (w treeWorld) Text(rec domain.Record, prop string) string {
	if v := rec.StringProp(prop); v != "" {
		return v
	}
	return rec.ID
}

func TestHierarchicalNounAutoTreeViewFoldAndCycle(t *testing.T) {
	s := treeWorld{
		treeDef: true,
		schemas: []domain.NounSchema{
			{Kind: "lane", ParentProp: "parentId", LabelProp: "title", Columns: []string{"title", "laneStatus"}},
			{Kind: "link", LabelProp: "title", Columns: []string{"title"}},
		},
		recs: map[string][]domain.Record{
			"lane": {
				{Kind: "lane", ID: "sub-2", Props: map[string]any{"title": "Child Two", "parentId": "root-1", "order": 20}},
				{Kind: "lane", ID: "root-2", Props: map[string]any{"title": "Second Root", "order": 20}},
				{Kind: "lane", ID: "root-1", Props: map[string]any{"title": "First Root", "order": 10}},
				{Kind: "lane", ID: "sub-1", Props: map[string]any{"title": "Child One", "parentId": "root-1", "order": 10}},
			},
			"link": {
				{Kind: "link", ID: "l1", Props: map[string]any{"title": "Example"}},
			},
		},
	}

	p := Spec().New()
	p.Do(Table(), s)
	f := p.Facts(s)
	if f.Extra["hasTree"] != "true" || f.Extra["view"] != "tree" {
		t.Fatalf("lane must default to tree view with hasTree=true, got %+v", f.Extra)
	}
	// Tree order: root-1, sub-1, sub-2, root-2.
	if f.Focused.ID != "root-1" || f.Cursor.Size != 4 {
		t.Fatalf("expected root-1 first in tree, got focused=%s size=%d", f.Focused.ID, f.Cursor.Size)
	}

	// Fold root-1 via space -> hides sub-1 and sub-2, leaving 2 visible rows.
	p.Do(page.Command{Name: "toggle_fold"}, s)
	if f = p.Facts(s); f.Cursor.Size != 2 {
		t.Fatalf("folding root-1 must leave 2 rows, got %d", f.Cursor.Size)
	}
	// Unfold back to 4 rows and focus sub-1.
	p.Do(page.Command{Name: "toggle_fold"}, s)
	p.Do(page.Select{Index: 1}, s)
	if f = p.Facts(s); f.Focused.ID != "sub-1" {
		t.Fatalf("expected sub-1 at row 1, got %s", f.Focused.ID)
	}

	// Cycle view with `f` -> switches to Table and keeps focus on sub-1!
	p.Do(page.Command{Name: "cycle_view"}, s)
	if f = p.Facts(s); f.Extra["view"] != "table" || f.Focused.ID != "sub-1" {
		t.Fatalf("f must switch to table keeping sub-1 focused, got view=%s focused=%s", f.Extra["view"], f.Focused.ID)
	}

	// Draw both views cleanly without panic.
	sc := render.NewScreen(100, 20)
	p.Do(page.Command{Name: "cycle_view"}, s) // back to tree
	p.Do(page.Settle{W: 100, H: 20}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 20}, Palette: render.DefaultPalette(), Live: true}, s)

	// Switch to flat noun ("link") -> hasTree must be absent and view must be "table".
	p.Do(Noun(1), s)
	if f = p.Facts(s); f.Extra["hasTree"] != "" || f.Extra["view"] != "table" {
		t.Fatalf("flat noun link must stay table-only, got %+v", f.Extra)
	}
}

func TestViewportRangeWhenScrolledPastPageOne(t *testing.T) {
	const w, h = 80, 14
	s, p := world{n: 50}, Spec().New()
	// Nouns list (default schemas has 2; test table scrolled past page 1).
	p.Do(Table(), s)
	p.Do(page.Select{Index: 40}, s)
	p.Do(page.Settle{W: w, H: h}, s)
	f := p.Facts(s)
	// avail = h - rowsTop - 1 = 14 - 5 - 1 = 8 -> top=33, bottom=40.
	if !f.Cursor.HasViewport || f.Cursor.ViewTop != 33 || f.Cursor.ViewBottom != 40 {
		t.Fatalf("table viewport = (%d..%d, has=%v), want (33..40, true)", f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.HasViewport)
	}
	// Moving to ViewTop (H) keeps viewport stationary after Settle.
	p.Do(page.Select{Index: f.Cursor.ViewTop}, s)
	p.Do(page.Settle{W: w, H: h}, s)
	if f2 := p.Facts(s); f2.Cursor.ViewTop != 33 || f2.Cursor.ViewBottom != 40 {
		t.Fatalf("H shifted table viewport to (%d..%d), want (33..40)", f2.Cursor.ViewTop, f2.Cursor.ViewBottom)
	}

	// Nouns pane viewport when scrolled past page 1 using default built-in nouns (17 schemas).
	emptySchemas := treeWorld{recs: map[string][]domain.Record{}}
	p2 := Spec().New()
	p2.Do(page.Select{Index: 14}, emptySchemas)
	p2.Do(page.Settle{W: 80, H: 10}, emptySchemas) // avail = 10 - 3 - 1 = 6 -> top=9, bottom=14
	if f3 := p2.Facts(emptySchemas); !f3.Cursor.HasViewport || f3.Cursor.ViewTop != 9 || f3.Cursor.ViewBottom != 14 {
		t.Fatalf("nouns viewport = (%d..%d, has=%v), want (9..14, true)", f3.Cursor.ViewTop, f3.Cursor.ViewBottom, f3.Cursor.HasViewport)
	}
}

func TestJumpRootInTreeMode(t *testing.T) {
	s := treeWorld{
		treeDef: true,
		schemas: []domain.NounSchema{
			{Kind: "lane", ParentProp: "parentId", LabelProp: "title", Columns: []string{"title"}},
		},
		recs: map[string][]domain.Record{
			"lane": {
				{Kind: "lane", ID: "r1", Props: map[string]any{"title": "Root 1", "order": 10}},
				{Kind: "lane", ID: "c1", Props: map[string]any{"title": "Child 1", "parentId": "r1", "order": 10}},
				{Kind: "lane", ID: "g1", Props: map[string]any{"title": "Grand 1", "parentId": "c1", "order": 10}},
				{Kind: "lane", ID: "r2", Props: map[string]any{"title": "Root 2", "order": 20}},
				{Kind: "lane", ID: "c2", Props: map[string]any{"title": "Child 2", "parentId": "r2", "order": 10}},
				{Kind: "lane", ID: "r3", Props: map[string]any{"title": "Root 3", "order": 30}},
			},
		},
	}
	p := Spec().New()
	p.Do(Table(), s)
	// Tree order: r1(0), c1(1), g1(2), r2(3), c2(4), r3(5).
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "r2" {
		t.Fatalf("} from r1 = %s, want r2", got)
	}
	p.Do(page.JumpRoot{Delta: 2}, s) // count > 1 clamps at last root r3
	if got := p.Facts(s).Focused.ID; got != "r3" {
		t.Fatalf("2} from r2 = %s, want r3", got)
	}
	p.Do(page.JumpRoot{Delta: -2}, s) // count > 1 back to r1
	if got := p.Facts(s).Focused.ID; got != "r1" {
		t.Fatalf("2{ from r3 = %s, want r1", got)
	}
	p.Do(page.JumpRoot{Delta: -1}, s) // clamp at first root
	if got := p.Facts(s).Focused.ID; got != "r1" {
		t.Fatalf("{ at r1 = %s, want r1", got)
	}
	// From nested grandchild g1(2): { jumps to r1, } jumps to r2.
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Focused.ID; got != "r1" {
		t.Fatalf("{ from g1 = %s, want r1", got)
	}
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "r2" {
		t.Fatalf("} from g1 = %s, want r2", got)
	}
	// Folded root r1 still jumps cleanly to r2 and back.
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "toggle_fold"}, s)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "r2" {
		t.Fatalf("} from folded r1 = %s, want r2", got)
	}
}

func TestTheWheelScrollsTheTablePastItsEnd(t *testing.T) {
	s, p := world{n: 50}, Spec().New()
	settle := page.Settle{W: 80, H: 14, Scrolloff: 3}
	p.Do(Table(), s)
	p.Do(settle, s)
	p.Do(page.Select{Index: 49}, s)
	p.Do(settle, s)
	p.Do(page.Wheel{Delta: 60, Kind: "row"}, s)
	p.Do(settle, s)
	if c := p.Facts(s).Cursor; c.At != 49 || c.ViewTop != 46 {
		t.Fatalf("past the end: at %d, first %d, want 49 and 46", c.At, c.ViewTop)
	}
}

type nounWorld struct {
	world
	byRef  map[domain.Ref]domain.Record
	byList []domain.Record
}

func (w nounWorld) Record(ref domain.Ref) (domain.Record, bool) {
	if w.byRef == nil {
		return domain.Record{}, false
	}
	rec, ok := w.byRef[ref]
	return rec, ok
}

func (w nounWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "noun" {
		return slices.Values(w.byList)
	}
	return slices.Values([]domain.Record(nil))
}

func TestLeftRailFocusExposesNounRecord(t *testing.T) {
	taskNoun := domain.Record{
		Kind:  "noun",
		ID:    "task",
		Props: map[string]any{"title": "Tasks", "plural": "Tasks", "minorMode": "minor.task"},
	}
	linkNoun := domain.Record{
		Kind:  "noun",
		ID:    "link",
		Props: map[string]any{"title": "Links", "plural": "Links", "minorMode": "minor.link"},
	}
	s := nounWorld{
		world: world{n: 3},
		byRef: map[domain.Ref]domain.Record{
			taskNoun.Ref(): taskNoun,
			linkNoun.Ref(): linkNoun,
		},
	}

	p := Spec().New()
	// Opens on the left rail ("nouns"): Focused must be the selected noun record, not a table row.
	f := p.Facts(s)
	if f.Extra["focus"] != "nouns" || !f.HasFocused || f.Focused.Kind != "noun" || f.Focused.ID != "task" ||
		f.Focused.StringProp("minorMode") != "minor.task" {
		t.Fatalf("initial nouns focus = (%v, %+v) focus=%q", f.HasFocused, f.Focused, f.Extra["focus"])
	}

	// Selecting the second noun on the left rail updates Focused to noun:link.
	p.Do(page.Select{Index: 1}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "nouns" || !f.HasFocused || f.Focused.Kind != "noun" || f.Focused.ID != "link" {
		t.Fatalf("second noun focus = (%v, %s) focus=%q", f.HasFocused, f.Focused.Ref(), f.Extra["focus"])
	}

	// Moving right into the table focuses the table record (link:link-0).
	p.Do(page.Column{Step: 1}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "table" || !f.HasFocused || f.Focused.Kind != "link" || f.Focused.ID != "link-0" {
		t.Fatalf("table focus = (%v, %s) focus=%q", f.HasFocused, f.Focused.Ref(), f.Extra["focus"])
	}

	// Moving back left to the noun rail restores noun:link as Focused.
	p.Do(page.Column{Step: -1}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "nouns" || !f.HasFocused || f.Focused.Kind != "noun" || f.Focused.ID != "link" {
		t.Fatalf("back on nouns focus = (%v, %s) focus=%q", f.HasFocused, f.Focused.Ref(), f.Extra["focus"])
	}

	// Also resolves via Records("noun") when Record() does not have it, and on empty tables.
	listOnly := nounWorld{
		world:  world{n: 0},
		byList: []domain.Record{taskNoun, linkNoun},
	}
	p2 := Spec().New()
	if f2 := p2.Facts(listOnly); !f2.HasFocused || f2.Focused.Kind != "noun" || f2.Focused.ID != "task" {
		t.Fatalf("Records(noun) fallback on nouns = (%v, %s)", f2.HasFocused, f2.Focused.Ref())
	}
	p2.Do(Table(), listOnly)
	if f2 := p2.Facts(listOnly); f2.Extra["focus"] != "table" || !f2.HasFocused || f2.Focused.Kind != "noun" || f2.Focused.ID != "task" {
		t.Fatalf("empty table fallback = (%v, %s) focus=%q", f2.HasFocused, f2.Focused.Ref(), f2.Extra["focus"])
	}
}
