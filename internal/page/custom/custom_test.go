package custom

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

type data struct {
	page.Snapshot
	pages  map[string]domain.Record
	tasks  []domain.Record
	runs   []domain.Record
	off    bool // the setting for the keys
	search string
}

func (d data) Search() string                        { return d.search }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := d.pages[ref.ID]
	return rec, ok && ref.Kind == rec.Kind
}
func (d data) Latest(kind string, limit int) []domain.Record {
	return d.tasks[:min(limit, len(d.tasks))]
}
func (d data) TaskTitle(id string) string { return id }
func (d data) Flag(string, bool) bool     { return !d.off }

func (d data) Records(string) iter.Seq[domain.Record] { return slices.Values(d.runs) }
func (d data) Schemas() []domain.NounSchema           { return nil }
func (d data) Now() time.Time                         { return time.Time{} }
func (d data) Steps(domain.Record) []page.Step {
	return []page.Step{{Name: "Wash"}, {Name: "Dry"}}
}
func (d data) Run(r domain.Record) page.RunInfo {
	return page.RunInfo{Results: []page.StepResult{{ID: "w", Name: "Wash", Status: "passed", Output: r.ID + " is clean", DurationMs: 61000}}}
}

func doc(id string, props map[string]any) domain.Record {
	props["title"] = "Page " + id
	return domain.Record{Kind: "page", ID: id, Props: props}
}

func TestScrollStaysInTheTextAndResetsForAnotherPage(t *testing.T) {
	long, short := doc("long", map[string]any{"body": strings.Repeat("word\n", 49) + "end"}), doc("short", map[string]any{"body": "one"})
	s := data{off: true, pages: map[string]domain.Record{"long": long, "short": short}}
	p := newPage()
	if f := p.Facts(s); f.HasFocused || f.Cursor.RowHeight != 0 {
		t.Fatalf("nothing is open, got %+v", f)
	}
	p.Do(page.Show{Record: long}, s)
	p.Do(page.Settle{W: 80, H: 14}, s)
	if f := p.Facts(s); f.Focused.ID != "long" || f.Cursor.Size != 50 || f.Cursor.At != 0 {
		t.Fatalf("facts = %+v, want 50 lines from the top", f.Cursor)
	}
	p.Do(page.Select{Index: 49}, s)
	p.Do(page.Settle{W: 80, H: 14}, s)
	if at := p.Facts(s).Cursor.At; at != 40 { // 50 lines, 10 visible
		t.Fatalf("the last page starts at line %d, want 40", at)
	}

	before := fmt.Sprintf("%#v", *p)
	screen := render.NewScreen(80, 14)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 80, H: 14}}, s)
	if fmt.Sprintf("%#v", *p) != before {
		t.Fatal("Draw changed the page")
	}
	if got := string([]rune{screen.CellAt(2, 12).Rune, screen.CellAt(3, 12).Rune, screen.CellAt(4, 12).Rune}); got != "end" {
		t.Fatalf("last visible line = %q, want end", got)
	}

	p.Do(page.Show{Record: short}, s)
	if at := p.Facts(s).Cursor.At; at != 0 {
		t.Fatalf("another page opens at line %d, want 0", at)
	}
}

func TestBlocksPageListsLatestRecords(t *testing.T) {
	s := data{tasks: []domain.Record{
		{Kind: "task", ID: "1", Props: map[string]any{"title": "First", "status": "open"}},
		{Kind: "task", ID: "2", Props: map[string]any{"title": "Second"}},
	}}
	rec := doc("b", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "checklist", "items": []any{map[string]any{"label": "Signed", "done": "on"}}},
		map[string]any{"type": "records", "kind": "task", "limit": 1.0},
	}})
	var text []string
	for _, l := range pageLines(rec, 60, s, folds{}) {
		text = append(text, strings.TrimSpace(l.text))
	}
	if want := []string{"✓ Signed", "", "Live task records", "open         First", ""}; !slices.Equal(text, want) {
		t.Fatalf("lines = %q, want %q", text, want)
	}
}

func TestAPageShowsTheLastRunAndThePipelineOfIt(t *testing.T) {
	run := func(id, pipe string, at int64) domain.Record {
		return domain.Record{Kind: "run", ID: id, CreatedAt: time.Unix(at, 0), Props: map[string]any{"title": "Run " + id, "pipelineId": pipe}}
	}
	key := domain.Record{Kind: "binding", ID: "k", Props: map[string]any{"key": "L", "mode": "normal", "action": "pipeline.run", "label": "wash it", "args": map[string]any{"id": "laundry"}}}
	s := data{runs: []domain.Record{run("old", "laundry", 1), run("new", "laundry", 2), run("other", "garden", 3), key},
		pages: map[string]domain.Record{"laundry": {Kind: "pipeline", ID: "laundry", Props: map[string]any{"title": "Laundry"}}}}
	rec := doc("wash", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "run", "pipelineId": "laundry"}, map[string]any{"type": "run", "pipelineId": "never"}, map[string]any{"type": "pipeline", "id": "laundry"},
	}})
	var got []string
	for _, l := range pageLines(rec, 60, s, folds{}) {
		if l.text != "" {
			got = append(got, strings.Join(strings.Fields(l.text), " "))
		}
	}
	want := []string{"Run new", "1 ✓ Wash new is clean 1m 01s", "Run", "(it has not run yet)", "Laundry", "L wash it", "1 Wash", "2 Dry"}
	if !slices.Equal(got, want) {
		t.Errorf("the page has %q, want %q", got, want)
	}
}

func press(t *testing.T, p *Page, s data, commands ...string) []page.Effect {
	t.Helper()
	var out []page.Effect
	for _, name := range commands {
		out = p.Do(page.Command{Name: name}, s)
	}
	p.Do(page.Settle{W: 80, H: 40}, s)
	return out
}

func shown(p *Page, s data) string {
	screen := render.NewScreen(80, 40)
	before := fmt.Sprintf("%#v", *p)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 80, H: 40}, Palette: render.DefaultPalette()}, s)
	if fmt.Sprintf("%#v", *p) != before {
		panic("Draw changed the page")
	}
	var b strings.Builder
	for y := range 40 {
		for x := range 80 {
			b.WriteRune(max(' ', screen.CellAt(x, y).Rune))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func box(label string, done bool) map[string]any {
	return map[string]any{"type": "checklist", "items": []any{map[string]any{"label": label, "done": done}}}
}

// laundry has a section with a checkbox, two tabs, and an action.
func laundry() (*Page, data) {
	rec := doc("laundry", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "section", "title": "Sorting", "blocks": []any{box("Socks", false)}},
		map[string]any{"type": "tabs", "tabs": []any{
			map[string]any{"label": "White", "blocks": []any{map[string]any{"type": "text", "text": "Bleach helps"}}},
			map[string]any{"label": "Dark", "blocks": []any{map[string]any{"type": "text", "text": "Never bleach"}}},
		}},
		map[string]any{"type": "actions", "items": []any{map[string]any{"label": "Start", "action": "pane.run_shell", "args": map[string]any{"command": "wash"}}}},
	}})
	s := data{pages: map[string]domain.Record{"laundry": rec}}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 40}, s)
	return p, s
}

func TestSectionsFoldAndTabsSwitchAndStaySoWhenThePageChanges(t *testing.T) {
	p, s := laundry()
	wants := func(when string, yes, no []string) {
		t.Helper()
		got := shown(p, s)
		for _, text := range yes {
			if !strings.Contains(got, text) {
				t.Fatalf("%s: no %q in\n%s", when, text, got)
			}
		}
		for _, text := range no {
			if strings.Contains(got, text) {
				t.Fatalf("%s: %q is there in\n%s", when, text, got)
			}
		}
	}
	wants("at first", []string{"▾ Sorting", "Socks", "Bleach helps"}, []string{"Never bleach"})
	p.Do(page.Column{Step: -1}, s)
	press(t, p, s, "next_tab")
	wants("after h and tab", []string{"▸ Sorting", "Never bleach"}, []string{"Socks", "Bleach helps"})

	// An agent puts a block on top and another section with the same name.
	rec := s.pages["laundry"]
	rec.Props["blocks"] = append([]any{map[string]any{"type": "heading", "text": "News"}}, rec.Props["blocks"].([]any)...)
	p.Do(page.Settle{W: 80, H: 40}, s)
	wants("after a change", []string{"News", "▸ Sorting", "Never bleach"}, []string{"Socks", "Bleach helps"})
	if e := press(t, p, s, "open"); len(e) != 0 {
		t.Fatalf("enter gave %v", e)
	}
	wants("enter is still on the section", []string{"▾ Sorting", "Socks"}, nil)

	s.off = true
	wants("without keys all is there", []string{"Socks", "Bleach helps", "Never bleach"}, nil)
}

func TestATickKeepsWhatOthersWroteAndNeverGoesToAnotherLine(t *testing.T) {
	p, s := laundry()
	change := press(t, p, s, "next_place", "tick")[0].(page.Change)
	done := func(rec domain.Record) (out []string) {
		for _, c := range checksOf(rec) {
			if c.done {
				out = append(out, c.label)
			}
		}
		return out
	}
	// Meanwhile the box moved down, and there is a new one in its old place.
	now := doc("laundry", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "section", "title": "Sorting", "blocks": []any{box("Shirts", false), box("Socks", false)}},
		map[string]any{"type": "text", "text": "- [x] Hang up\n```\n- [ ] no box\n```"},
	}})
	props, err := change.Make(now)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := done(domain.Record{Props: props}), []string{"Socks", "Hang up"}; !slices.Equal(got, want) {
		t.Errorf("done are %q, want %q", got, want)
	}
	if got := done(now); !slices.Equal(got, []string{"Hang up"}) {
		t.Errorf("the record itself changed: %q", got)
	}
	if _, err := change.Make(doc("laundry", map[string]any{"body": "- [ ] Shirts"})); err == nil {
		t.Error("the box is gone, and another one got the tick")
	}
	s.pages["laundry"] = doc("laundry", map[string]any{"body": "- [ ] Shirts"})
	if e := p.Do(page.Command{Name: "tick"}, s); len(e) != 1 || !e[0].(page.Status).IsErr {
		t.Errorf("a key for a line that is gone gave %v", e)
	}
}

func TestAMarkdownTickChangesOneCharacter(t *testing.T) {
	text := "Intro\r\n  - [ ] One\r\n- [X] Two"
	all, props := checksIn(doc("m", map[string]any{"body": text}))
	all[0].set(true)
	all[1].set(false)
	if got, want := props()["body"], "Intro\r\n  - [x] One\r\n- [ ] Two"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEveryDrawnMarkdownBoxCanBeTicked(t *testing.T) {
	rec := doc("m", map[string]any{"body": "* [ ] Star\n~~~\n- [ ] in code\n```\n~~~\n  * [X] Deep\n- [ ] Dash"})
	for _, minimal := range []bool{false, true} {
		s := styled{data: data{pages: map[string]domain.Record{"m": rec}}, minimal: minimal}
		var drawn []string
		for _, l := range markdownLines(s, rec.StringProp("body"), 60, "") {
			if l.act.kind != actTick {
				continue
			}
			drawn = append(drawn, l.act.label)
			props, err := tick(rec, l.act).Make(rec)
			if err != nil {
				t.Fatalf("minimal %v: %s: %v", minimal, l.act.label, err)
			}
			for i, c := range checksOf(domain.Record{Props: props}) {
				if was := checksOf(rec)[i]; (c.done != was.done) != (c.at == l.act.id) {
					t.Errorf("minimal %v: a tick of %s left %q", minimal, l.act.label, props["body"])
				}
			}
		}
		if want := []string{"Star", "Deep", "Dash"}; !slices.Equal(drawn, want) || len(checksOf(rec)) != len(want) {
			t.Errorf("minimal %v: drawn %q, counted %d, want %q", minimal, drawn, len(checksOf(rec)), want)
		}
	}
}

// styled is data with the Markdown components switched off or on.
type styled struct {
	data
	minimal bool
}

func (s styled) Flag(name string, fallback bool) bool {
	if name == view.MarkdownComponentsSetting {
		return !s.minimal
	}
	return s.data.Flag(name, fallback)
}

func TestTheBodyOfABlocksPageWithoutBlocksCanBeTicked(t *testing.T) {
	for _, blocks := range []any{nil, []any{}, "[]"} {
		rec := doc("m", map[string]any{"pageKind": "blocks", "blocks": blocks, "body": "- [ ] One"})
		s := data{pages: map[string]domain.Record{"m": rec}}
		p := newPage()
		p.Do(page.Show{Record: rec}, s)
		p.Do(page.Settle{W: 80, H: 40}, s)
		props, err := press(t, p, s, "tick")[0].(page.Change).Make(rec)
		if err != nil || props["body"] != "- [x] One" {
			t.Errorf("blocks %#v: saves %v, %v", blocks, props, err)
		}
	}
}

func TestALinkLeavesTheAnswerToTheActionThatOpensIt(t *testing.T) {
	rec := doc("m", map[string]any{"body": "See https://example.com/a"})
	s := data{pages: map[string]domain.Record{"m": rec}}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 40}, s)
	e := press(t, p, s, "open")
	if run, ok := e[0].(page.Run); len(e) != 1 || !ok || run.Args["url"] != "https://example.com/a" {
		t.Errorf("enter on a link gave %v", e)
	}
}

func TestAnActionOfAPageIsAskedForAndARecordOpensByItsTab(t *testing.T) {
	p, s := laundry()
	e := press(t, p, s, "next_place", "next_place", "next_place", "open")
	if ask, ok := e[0].(page.AskFirst); !ok || ask.Args["command"] != "wash" {
		t.Errorf("enter on an action gave %v", e)
	}
	p.Do(page.Reveal{Record: domain.Record{Kind: "note", ID: "note-7", Props: map[string]any{"title": "Never bleach"}}}, s)
	if got := shown(p, s); !strings.Contains(got, "Never bleach") || p.Facts(s).Extra["note"] != "note-7" {
		t.Errorf("a record on another tab is not in sight:\n%s", got)
	}
}

func TestTheTextInASectionIsIndented(t *testing.T) {
	rec := doc("notes", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "text", "text": "Outside"},
		map[string]any{"type": "section", "title": "More", "blocks": []any{map[string]any{"type": "text", "text": "Inside **bold**"}}},
	}})
	s := data{pages: map[string]domain.Record{"notes": rec}}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 40}, s)
	column := func(text string) int {
		for _, row := range strings.Split(shown(p, s), "\n") {
			if at := strings.Index(row, text); at >= 0 {
				return len([]rune(row[:at]))
			}
		}
		t.Fatalf("no %q in\n%s", text, shown(p, s))
		return 0
	}
	if in, out := column("Inside bold"), column("Outside"); in != out+2 {
		t.Errorf("the text in the section begins at %d, the one outside at %d", in, out)
	}
}

func TestMarkdownInteractiveLinksAndCheckboxesTabFocusAndClick(t *testing.T) {
	body := strings.Join([]string{
		"# Overview",
		"- [ ] Review [PR 42](https://example.com/pr/42)",
		"Read [Guide](docs/guide.md) and [Top](#overview)",
	}, "\n")
	rec := doc("md", map[string]any{"body": body})
	s := data{pages: map[string]domain.Record{"md": rec}}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 40}, s)

	// Tab advances across checkbox -> inline link on same line -> first link on next line -> anchor link.
	press(t, p, s, "next_tab") // checkbox on line 1
	e := press(t, p, s, "tick")
	if ch, ok := e[0].(page.Change); !ok {
		t.Fatalf("space on focused checkbox gave %v, want page.Change", e)
	} else if props, err := ch.Make(rec); err != nil || !strings.Contains(props["body"].(string), "- [x] Review [PR 42](https://example.com/pr/42)") {
		t.Fatalf("checkbox toggle saved %v, %v", props, err)
	}

	press(t, p, s, "next_tab") // link on the same checkbox line
	e = press(t, p, s, "open")
	if run, ok := e[0].(page.Run); len(e) != 1 || !ok || run.Action != "prs.open_link" || run.Args["url"] != "https://example.com/pr/42" {
		t.Fatalf("enter on tabbed link gave %v", e)
	}

	press(t, p, s, "next_tab") // local file link [Guide](docs/guide.md)
	e = press(t, p, s, "open")
	if run, ok := e[0].(page.Run); len(e) != 1 || !ok || run.Action != "file.open_mabuchii" || run.Args["path"] != "docs/guide.md" {
		t.Fatalf("enter on local file link gave %v", e)
	}

	press(t, p, s, "next_tab") // in-page anchor [Top](#overview)
	e = press(t, p, s, "open")
	if st, ok := e[0].(page.Status); !ok || !strings.Contains(st.Text, "Overview") {
		t.Fatalf("enter on heading anchor gave %v", e)
	}

	// Direct mouse click on checkbox toggles it; clicking the inline link on the same row opens it.
	scr := render.NewScreen(80, 40)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 80, H: 40}, Palette: render.DefaultPalette(), Live: true}, s)
	clickEff := p.Do(page.Click{Kind: "row", ID: "1", X: 4, Y: 4}, s)
	if len(clickEff) != 1 {
		t.Fatalf("click on checkbox row gave %v", clickEff)
	}
	if _, ok := clickEff[0].(page.Change); !ok {
		t.Fatalf("click on checkbox row gave %T, want page.Change", clickEff[0])
	}
	linkClickEff := p.Do(page.Click{Kind: "row", ID: "1", X: 14, Y: 4}, s)
	if run, ok := linkClickEff[0].(page.Run); len(linkClickEff) != 1 || !ok || run.Args["url"] != "https://example.com/pr/42" {
		t.Fatalf("click on inline link in checkbox row gave %v", linkClickEff)
	}
}

func TestFactsExposeEmbeddedRecordAndFallbackToPage(t *testing.T) {
	task := domain.Record{Kind: "task", ID: "tk-1", Props: map[string]any{"title": "Ship wave 3", "status": "in_progress"}}
	rec := doc("board", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "heading", "text": "Overview", "level": 1.0},
		map[string]any{"type": "records", "title": "Tasks", "kind": "task"},
	}})
	s := data{
		pages: map[string]domain.Record{"board": rec, "tk-1": task},
		tasks: []domain.Record{task},
	}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 40}, s)

	// Plain heading line falls back to the custom page record itself.
	if f := p.Facts(s); !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "page", ID: "board"}) || f.Extra["page"] != "board" {
		t.Fatalf("heading line focused = %v (has=%v) extra=%v, want page:board", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	// Jumping onto the embedded record row exposes that embedded task record in Facts.Focused.
	press(t, p, s, "next_place")
	if f := p.Facts(s); !f.HasFocused || f.Focused.Ref() != task.Ref() || f.Extra["page"] != "board" {
		t.Fatalf("embedded record row focused = %v (has=%v) extra=%v, want task:tk-1", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
}

func TestCustomPageLiveSearchAndNewKind(t *testing.T) {
	rec := domain.Record{Kind: "page", ID: "pg-1", Props: map[string]any{
		"title": "Notes",
		"body":  "Alpha launch checklist\nBeta metrics review\nGamma follow-up",
	}}
	s := data{pages: map[string]domain.Record{"pg-1": rec}}
	p := Spec().New().(*Page)
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 80, H: 20}, s)
	f := p.Facts(s)
	if f.ModeFor != "*" || f.NewKind != "page" || f.Cursor.Size < 3 {
		t.Fatalf("custom facts = modeFor:%q newKind:%q size:%d", f.ModeFor, f.NewKind, f.Cursor.Size)
	}
	s.search = "metrics"
	if f = p.Facts(s); f.Cursor.Size != 1 {
		t.Fatalf("filtered custom page lines = %d, want 1", f.Cursor.Size)
	}
}
