package view

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// fake is a Source with a few stored views, tasks, lanes and links.
type fake struct {
	views, tasks, lanes []domain.Record
	schemas             []domain.NounSchema
	links               []Link
	graph               page.Graph
	viewReads           *int
}

func (f fake) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "view":
		if f.viewReads != nil {
			*f.viewReads++
		}
		return slices.Values(f.views)
	case "lane":
		return slices.Values(f.lanes)
	}
	return slices.Values([]domain.Record(nil))
}
func (f fake) Find(kind, _ string) []domain.Record {
	if kind == "task" {
		return f.tasks
	}
	return nil
}
func (f fake) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (f fake) Schemas() []domain.NounSchema            { return f.schemas }
func (f fake) Style(string) (string, string)           { return "◆", "cyan" }
func (f fake) Label(ref domain.Ref) string             { return ref.ID }
func (f fake) Projects(domain.Ref) []domain.Record     { return nil }
func (f fake) Graph(domain.Ref, int) page.Graph        { return f.graph }
func (f fake) Flag(_ string, fallback bool) bool       { return fallback }
func (f fake) Links(domain.Record) []Link              { return f.links }

func stored(id string, layout any) domain.Record {
	return domain.Record{Kind: "view", ID: id, Props: map[string]any{"layout": layout}}
}

func section(parts ...any) map[string]any {
	return map[string]any{"show": "section", "text": "ROWS", "parts": parts}
}

// when uses the key bindings' evaluator over the record's own properties, the item's
// @names and focused; each repeats a node for the records a query finds.
func TestWhenAndEach(t *testing.T) {
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root", "status": "blocked"}}
	src := fake{tasks: []domain.Record{
		{Kind: "task", ID: "t2", Props: map[string]any{"title": "Mine", "parentId": "t1", "status": "done"}},
		{Kind: "task", ID: "t3", Props: map[string]any{"title": "Mine too", "parentId": "t1"}},
		{Kind: "task", ID: "t4", Props: map[string]any{"title": "Someone else's", "parentId": "t9"}},
	}}
	text := func(name, when string) any {
		return map[string]any{"show": "text", "text": name, "when": when}
	}
	v, err := Parse(stored("mine", section(
		text("shown: status", "status==blocked"),
		text("hidden: status", "status!=blocked"),
		text("shown: no such property", "!nothing"),
		text("shown: focused", "focused && page==show"),
		text("hidden: two clauses", "status==blocked && nothing"),
		map[string]any{"show": "text", "value": "title", "each": map[string]any{"kind": "task", "filters": map[string]any{"parentId": "$id"}}, "when": "!status"},
	)))
	if err != nil {
		t.Fatal(err)
	}
	facts := domain.Facts{Page: "show", FocusedKind: "task", FocusedID: "t1", HasFocus: true}
	b, err := v.Bind(root, src, facts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, sp := range b.Spots() {
		got = append(got, sp.Record().ID)
	}
	// Three rows of the root that hold, then the one child without a status.
	if want := []string{"t1", "t1", "t1", "t3"}; !slices.Equal(got, want) {
		t.Fatalf("spots are of %v, want %v", got, want)
	}
	if to := b.Spots()[3].Opens(); to.ID != "t3" {
		t.Fatalf("enter on a found record opens %v, want t3", to)
	}

	// A sorted query compares numbers as numbers (20 before 100), puts records without the
	// value last, and breaks ties by creation time, then ID.
	at := func(sec int) time.Time { return time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC) }
	kid := func(id string, order any, made int) domain.Record {
		return domain.Record{Kind: "task", ID: id, CreatedAt: at(made), Props: map[string]any{"parentId": "t1", "order": order}}
	}
	src = fake{tasks: []domain.Record{kid("none", nil, 1), kid("hundred", 100, 2), kid("tieB", 30, 5), kid("zero", 0, 0), kid("tieA", 30, 5), kid("twenty", 20, 9), kid("early", 30, 4)}}
	v, err = Parse(stored("sorted", section(map[string]any{"show": "text", "value": "id", "each": map[string]any{
		"kind": "task", "filters": map[string]any{"parentId": "$id"}, "sortBy": "order",
	}})))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = v.Bind(root, src, facts)
	got = nil
	for _, sp := range b.Spots() {
		got = append(got, sp.Record().ID)
	}
	if want := []string{"twenty", "early", "tieA", "tieB", "hundred", "zero", "none"}; !slices.Equal(got, want) {
		t.Fatalf("sorted by order: %v, want %v", got, want)
	}
}

// A layout that cannot be drawn never leaves the place blank: the generic view is drawn,
// and the problem names the node.
func TestBrokenViewsFallBackAndSayWhy(t *testing.T) {
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root"}}
	use := func(id string) map[string]any {
		return map[string]any{"show": "stack", "parts": []any{map[string]any{"use": id}}}
	}
	for name, tc := range map[string]struct {
		views []domain.Record
		want  string
	}{
		"a view that uses itself through another": {
			[]domain.Record{stored("a", use("b")), stored("b", use("a"))}, `view "a" uses itself (a > b > a)`,
		},
		"a use of a view that does not exist": {
			[]domain.Record{stored("a", use("gone"))}, `layout.parts[0]: there is no view "gone" to use`,
		},
		"a layout that is not JSON": {
			[]domain.Record{stored("a", `{"show": "stack", `)}, "view a: layout: bad JSON",
		},
		"a component that is not built yet": {
			[]domain.Record{stored("a", map[string]any{"show": "tabs"})}, `view a: layout: "tabs" is not built yet`,
		},
		"a missing view": {nil, `there is no view "a"`},
	} {
		b := For(fake{views: tc.views}, root, "show", "a", domain.Facts{})
		if !strings.Contains(b.Problem(), tc.want) {
			t.Errorf("%s: problem %q, want it to say %q", name, b.Problem(), tc.want)
		}
		if b.View() != Generic || b.Len() == 0 {
			t.Errorf("%s: drew %q with %d spots, want the generic view", name, b.View(), b.Len())
		}
	}
}

// Every built-in view parses, and binds for a record of a noun it was not made for.
func TestBuiltinsDrawAnyRecord(t *testing.T) {
	rec := domain.Record{Kind: "widget", ID: "w1", Props: map[string]any{"name": "A widget"}}
	for _, id := range []string{"record.show", "record.hero", "record.details", "task.show", "record.dots", "task.dots", "task.lanes"} {
		if b := For(fake{}, rec, "show", id, domain.Facts{}); b.Problem() != "" || b.View() != id {
			t.Errorf("%s: drew %q, problem %q", id, b.View(), b.Problem())
		}
	}
}

func TestChooseFallbackDotsAndLanes(t *testing.T) {
	// Choose falls back to record.<shape> when that view exists, without any noun switch.
	src := fake{schemas: []domain.NounSchema{{Kind: "task", Views: map[string]string{"dots": "task.dots"}}}}
	if got := Choose(src, "widget", "dots", ""); got != "record.dots" {
		t.Fatalf("Choose(widget, dots) = %q, want record.dots", got)
	}
	if got := Choose(src, "task", "dots", ""); got != "task.dots" {
		t.Fatalf("Choose(task, dots) = %q, want task.dots", got)
	}
	if got := Choose(src, "widget", "unknown", ""); got != Generic {
		t.Fatalf("Choose(widget, unknown) = %q, want %s", got, Generic)
	}

	// record.dots keeps what the noun of a link says in showInDotBar: no harnesses and turns, and panes that run;
	// task.dots also drops the task's own subtasks while keeping its parent task.
	owner := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Owner", "parentId": "t0"}}
	mkLink := func(kind, id string, live bool, props map[string]any) Link {
		r := domain.Record{Kind: kind, ID: id, Props: props}
		return Link{Spec: domain.DotSpec{Ref: r.Ref(), Kind: kind, Label: id}, Record: r, Live: live}
	}
	reads := 0
	src = fake{
		schemas: []domain.NounSchema{
			{Kind: "task", Views: map[string]string{"dots": "task.dots"}},
			{Kind: "harness", ShowInDotBar: domain.DotBarNever},
			{Kind: "turn", ShowInDotBar: domain.DotBarNever},
			{Kind: "pane", ShowInDotBar: domain.DotBarLive},
		},
		viewReads: &reads,
		links: []Link{
			mkLink("pr", "pr-1", false, nil),
			mkLink("harness", "claude", false, nil),
			mkLink("turn", "turn-1", false, nil),
			mkLink("pane", "pane-dead", false, map[string]any{"alive": false}),
			mkLink("pane", "pane-live", true, map[string]any{"alive": true}),
			mkLink("task", "t-sub", false, map[string]any{"parentId": "t1"}),
			mkLink("task", "t0", false, nil),
		},
	}
	ids := func(dots []domain.DotSpec) []string {
		out := make([]string, len(dots))
		for i, d := range dots {
			out[i] = d.Ref.ID
		}
		return out
	}
	if got := ids(For(src, owner, "dots", "record.dots", domain.Facts{}).Dots()); !slices.Equal(got, []string{"pr-1", "pane-live", "t-sub", "t0"}) {
		t.Fatalf("record.dots kept %v, want [pr-1 pane-live t-sub t0]", got)
	}
	if got := ids(For(src, owner, "dots", "", domain.Facts{}).Dots()); !slices.Equal(got, []string{"pr-1", "pane-live", "t0"}) {
		t.Fatalf("task.dots kept %v, want [pr-1 pane-live t0]", got)
	}

	// Cache reads views only once per epoch across repeated binds.
	var cache Cache
	reads = 0
	for range 5 {
		if got := ids(cache.For(1, src, owner, "dots", "", domain.Facts{}).Dots()); len(got) != 3 {
			t.Fatalf("cached bind kept %v, want 3 dots", got)
		}
	}
	if reads != 1 {
		t.Fatalf("Cache read views %d times in one epoch, want 1", reads)
	}

	// task.lanes draws own lanes in spot colours, other lanes in border, and omits depth >= 2.
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	lane := func(id string, sec int, props map[string]any) domain.Record {
		return domain.Record{Kind: "lane", ID: id, CreatedAt: t0.Add(time.Duration(sec) * time.Second), Props: props}
	}
	laneSrc := fake{lanes: []domain.Record{
		lane("l-root", 0, map[string]any{"laneStatus": "running", "taskId": "other"}),
		lane("l-sub", 1, map[string]any{"laneStatus": "done", "parentId": "l-root", "taskId": "t1"}),
		lane("l-plan", 2, map[string]any{"laneStatus": "planned", "parentId": "l-root"}),
		lane("l-grand", 3, map[string]any{"laneStatus": "review", "parentId": "l-sub", "taskId": "t1"}),
	}}
	b := For(laneSrc, owner, "lanes", "task.lanes", domain.Facts{})
	if b.Empty() || b.Problem() != "" {
		t.Fatalf("task.lanes bound empty=%v problem=%q", b.Empty(), b.Problem())
	}
	pal := render.DefaultPalette()
	scr := render.NewScreen(10, 1)
	scr.BeginFrame(pal.Bg)
	b.DrawInline(scr, 0, 0, 10, pal, pal.Bg)
	wantCols := []vt.Color{pal.Border, pal.Emerald, pal.Border}
	for i, want := range wantCols {
		c := scr.CellAt(i, 0)
		if c.Rune != '▪' || c.FG != want {
			t.Errorf("spot %d = (%q, %x), want ('▪', %x)", i, c.Rune, uint32(c.FG), uint32(want))
		}
	}
	if c := scr.CellAt(3, 0); c.Rune == '▪' || c.Rune == '▫' {
		t.Errorf("depth-2 lane should be omitted, got cell 3 = %q", c.Rune)
	}
}

func TestLinkedSortsPinnedThenStarredPreservingRecency(t *testing.T) {
	root := domain.Record{Kind: "project", ID: "proj-1", Props: map[string]any{"title": "Project"}}
	mkRec := func(kind, id string, pinned, starred bool) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{
			"title":   id,
			"pinned":  pinned,
			"starred": starred,
		}}
	}
	// Graph direct neighbors arrive in recency order (newest first) within each kind.
	src := fake{
		schemas: []domain.NounSchema{
			{Kind: "document", Plural: "documents"},
			{Kind: "link", Plural: "links"},
		},
		graph: page.Graph{
			Root: root,
			Direct: []page.Neighbor{
				{Record: mkRec("document", "d-plain-new", false, false), Direction: "in", Edge: "in_project"},
				{Record: mkRec("document", "d-star-new", false, true), Direction: "in", Edge: "in_project"},
				{Record: mkRec("document", "d-pin-new", true, true), Direction: "in", Edge: "in_project"},
				{Record: mkRec("document", "d-plain-old", false, false), Direction: "in", Edge: "in_project"},
				{Record: mkRec("document", "d-star-old", false, true), Direction: "in", Edge: "in_project"},
				{Record: mkRec("document", "d-pin-old", true, false), Direction: "in", Edge: "in_project"},
				{Record: mkRec("link", "l-plain", false, false), Direction: "in", Edge: "in_project"},
				{Record: mkRec("link", "l-pin", true, true), Direction: "in", Edge: "in_project"},
			},
		},
	}

	b := For(src, root, "show", "record.details", domain.Facts{})
	if b.Problem() != "" {
		t.Fatalf("record.details problem: %s", b.Problem())
	}
	var docIDs, linkIDs []string
	for _, sp := range b.Spots() {
		switch sp.Opens().Kind {
		case "document":
			docIDs = append(docIDs, sp.Opens().ID)
		case "link":
			linkIDs = append(linkIDs, sp.Opens().ID)
		}
	}
	wantDocs := []string{"d-pin-new", "d-pin-old", "d-star-new", "d-star-old", "d-plain-new", "d-plain-old"}
	if !slices.Equal(docIDs, wantDocs) {
		t.Fatalf("linked documents = %v, want %v", docIDs, wantDocs)
	}
	wantLinks := []string{"l-pin", "l-plain"}
	if !slices.Equal(linkIDs, wantLinks) {
		t.Fatalf("linked links = %v, want %v", linkIDs, wantLinks)
	}
}

func TestItalicMarksAreDrawnAndSumsKept(t *testing.T) {
	spans := inlineSpans("a *new day* and 2*3*4, *.go or *.ts")
	if len(spans) != 3 || spans[1] != (inlineSpan{text: "new day", look: "italic"}) || spans[2].text != " and 2*3*4, *.go or *.ts" {
		t.Fatalf("got %+v", spans)
	}
}

// Bold and code that wrap to the next line lose their marks and keep their look on both lines.
func TestMarkdownKeepsBoldAndCodeAcrossWrappedLines(t *testing.T) {
	pal := render.DefaultPalette()
	lines := Markdown("Then **delete the old flow** with `make clean now` please", 16, pal, pal.Text, WithComponents)
	scr := render.NewScreen(16, len(lines))
	var text []string
	for y, l := range lines {
		text = append(text, l.Text)
		l.Draw(scr, 0, y, 16, pal.Bg, pal)
	}
	if got := strings.Join(text, "|"); got != "Then delete the|old flow with|make clean now|please" {
		t.Fatalf("lines: %s", got)
	}
	bold := func(x, y int) bool { return scr.CellAt(x, y).Attrs&vt.AttrBold != 0 }
	if bold(0, 0) || !bold(5, 0) || !bold(0, 1) || !bold(7, 1) || bold(9, 1) {
		t.Error("only \"delete the old flow\" is bold, on both of its lines")
	}
	if code := pal.SemanticColor("emerald"); scr.CellAt(0, 2).FG != code || scr.CellAt(13, 2).FG != code || scr.CellAt(0, 3).FG == code {
		t.Error("only \"make clean now\" has the colour of code")
	}
}

// A strip that is taller than the room below it gets shorter, and keeps the line about its focused dot.
func TestDotsStayAboveTheBottom(t *testing.T) {
	pal := render.DefaultPalette()
	var dots []domain.DotSpec
	for _, kind := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"} {
		dots = append(dots, domain.DotSpec{Kind: kind, Glyph: "◆", Color: "cyan", Label: "about " + kind})
	}
	for _, focus := range []int{-1, 4} {
		for bottom := 0; bottom <= 8; bottom++ {
			scr := render.NewScreen(60, 10)
			scr.BeginFrame(pal.Bg)
			f := Frame{Screen: scr, Palette: pal, Dots: dots, DotBar: focus < 0,
				DotOptions: render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, FocusIdx: focus}}
			if focus >= 0 {
				f.FocusedDot = &dots[focus]
			}
			got := row{kind: "dots"}.draw(f, 1, 0, 60, bottom, pal.Bg)
			if want := min(bottom, DotRows(dots, f.DotOptions)); got != want {
				t.Errorf("focus %d, %d rows of room: took %d, want %d", focus, bottom, got, want)
			}
			detail := false
			for y := range 10 {
				for x := range 60 {
					c := scr.CellAt(x, y)
					if y >= bottom && (c.Rune != ' ' && c.Rune != 0 || c.BG != pal.Bg) {
						t.Fatalf("focus %d: painted %q at row %d, below the bottom %d", focus, c.Rune, y, bottom)
					}
					detail = detail || c.Rune == '↳'
				}
			}
			if want := focus >= 0 && bottom >= 2; detail != want {
				t.Errorf("focus %d, %d rows of room: detail line %v, want %v", focus, bottom, detail, want)
			}
		}
	}
}

func TestMarkdownStarStylesAndLiterals(t *testing.T) {
	pal := render.DefaultPalette()
	for _, style := range []MarkdownStyle{WithComponents, Minimal} {
		lines := Markdown(`*a* **b** ***c*** \*d\* **e* *f`, 40, pal, pal.Text, style)
		if len(lines) != 1 || lines[0].Text != `a b c *d* **e* *f` {
			t.Fatalf("style %d: %+v", style, lines)
		}
		scr := render.NewScreen(40, 1)
		lines[0].Draw(scr, 0, 0, 40, pal.Bg, pal)
		want := map[int]vt.Attr{0: vt.AttrItalic, 2: vt.AttrBold, 4: vt.AttrBold | vt.AttrItalic}
		for x := range lines[0].Text {
			if got := scr.CellAt(x, 0).Attrs & (vt.AttrBold | vt.AttrItalic); got != want[x] {
				t.Errorf("style %d cell %d: got %v want %v", style, x, got, want[x])
			}
		}
	}
}
