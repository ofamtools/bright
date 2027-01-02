package whatsnew

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot
	recs []domain.Record
}

func (d data) Find(kind, search string) []domain.Record { return d.recs }
func (d data) Search() string                           { return "" }
func (d data) Flag(string, bool) bool                   { return true }
func (d data) Starred(domain.Record) bool               { return false }
func (d data) TaskTitle(id string) string               { return "Fix the swap" }

func change(id, version, state, title, steps string) domain.Record {
	return domain.Record{Kind: "change", ID: id, Props: map[string]any{
		"title": title, "version": version, "releasedAt": "2026-12-25", "state": state, "changed": title + " with [[Key Term]] and `a.setting`",
		"where": "`g 4` for [4] Tasks", "open": "tasks", "steps": steps, "look": "The drawer at the right", "expect": "It closes again",
		"setting": "ui.tasks_layout", "feature": "Tasks", "release": "The summary",
	}}
}

func frame(p *Page, s data, w, h int) []string {
	p.Do(page.Settle{W: w, H: h}, s)
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	lines := make([]string, h)
	for y := range lines {
		var b strings.Builder
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// lastColumn is where the last text of the line that holds mark starts.
func lastColumn(t *testing.T, lines []string, mark, text string) int {
	t.Helper()
	for _, line := range lines {
		if i := strings.LastIndex(line, text); i >= 0 && strings.Contains(line, mark) {
			return len([]rune(line[:i]))
		}
	}
	t.Fatalf("no line with %q and %q in\n%s", mark, text, strings.Join(lines, "\n"))
	return 0
}

func TestListIsNewestFirstWithSharedColumnsAtEveryWidth(t *testing.T) {
	s := data{recs: []domain.Record{
		change("v0.3.9-1", "v0.3.9", domain.ChangeSeen, "Old change", ""),
		change("v0.3.10-2", "v0.3.10", domain.ChangeNew, "Second new change with a much longer title than the others have", "enter => opens it"),
		change("v0.3.10-1", "v0.3.10", domain.ChangeNew, "First new change", "enter => opens it\n => type a name"),
	}}
	for _, w := range []int{60, 100, 160} {
		p := &Page{}
		lines := frame(p, s, w, 24)
		text := strings.Join(lines, "\n")
		if strings.Index(text, "v0.3.10") > strings.Index(text, "v0.3.9 ") || strings.Index(text, "First new") > strings.Index(text, "Second new") {
			t.Fatalf("width %d: not newest first, in changelog order:\n%s", w, text)
		}
		if !strings.Contains(text, "2 new") || strings.Contains(text, "[[") {
			t.Fatalf("width %d: the version heading counts what is new, and no markup shows:\n%s", w, text)
		}
		for _, word := range []string{"approve", "reject"} {
			if strings.Contains(strings.ToLower(text), word) {
				t.Fatalf("width %d: the page must not say %q", w, word)
			}
		}
		head := lastColumn(t, lines, "CHANGE", "STATE")
		for _, row := range []struct{ mark, state string }{{"First new", "new"}, {"Second new", "new"}, {"Old change", "seen"}} {
			if got := lastColumn(t, lines, row.mark, row.state); got != head {
				t.Fatalf("width %d: state of %q starts at %d, the heading at %d:\n%s", w, row.mark, got, head, text)
			}
		}
	}
}

func TestOpeningAnEntryMakesItSeenAndKeysDoTheirWork(t *testing.T) {
	s := data{recs: []domain.Record{
		change("v0.3.10-1", "v0.3.10", domain.ChangeNew, "First new change", "enter => opens the drawer\n => type a name"),
		change("v0.3.9-1", "v0.3.9", domain.ChangeSeen, "Old change", ""),
	}}
	p := &Page{}
	frame(p, s, 120, 30)
	ref := domain.Ref{Kind: "change", ID: "v0.3.10-1"}
	if f := p.Facts(s); f.Extra["drawer"] == "open" {
		t.Fatal("no entry is open at the start")
	}
	got := p.Do(page.Command{Name: "open"}, s)
	want := []page.Effect{page.Patch{Ref: ref, Props: map[string]any{"state": domain.ChangeSeen}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("opening a new entry: got %#v", got)
	}
	if f := p.Facts(s); f.Extra["drawer"] != "open" {
		t.Fatal("an open entry must tell the shell, so that esc closes it")
	}
	text := strings.Join(frame(p, s, 120, 30), "\n")
	for _, part := range []string{"CHANGED", "GET THERE", "STEPS 2", "opens the drawer", "LOOK FOR", "EXPECT", "TURN OFF", "ui.tasks_layout", "take me there"} {
		if !strings.Contains(text, part) {
			t.Fatalf("the open entry lacks %q:\n%s", part, text)
		}
	}
	if got := p.Do(page.Command{Name: "open"}, s); !reflect.DeepEqual(got, []page.Effect{page.Run{Action: "ui.change.try", Args: map[string]any{"id": ref.ID}}}) {
		t.Fatalf("enter on an open entry takes you there: got %#v", got)
	}
	if got := p.Do(page.Command{Name: "works"}, s); !reflect.DeepEqual(got, []page.Effect{page.Run{Action: "change.mark", Args: map[string]any{"id": ref.ID, "state": domain.ChangeWorks}}}) {
		t.Fatalf("w: got %#v", got)
	}
	if got := p.Do(page.Command{Name: "broken"}, s); !reflect.DeepEqual(got, []page.Effect{page.Ask{Action: "change.mark", Args: map[string]any{"id": ref.ID, "state": domain.ChangeBroken}}}) {
		t.Fatalf("b asks for the note: got %#v", got)
	}
	if got := p.Do(page.Command{Name: "setting"}, s); !reflect.DeepEqual(got, []page.Effect{page.Open{Ref: domain.Ref{Kind: "setting", ID: "ui.tasks_layout"}}}) {
		t.Fatalf("S: got %#v", got)
	}
	p.Do(page.Command{Name: "esc"}, s)
	if f := p.Facts(s); f.Extra["drawer"] == "open" {
		t.Fatal("esc closes the entry")
	}
	p.Do(page.Command{Name: "filter"}, s)
	if text := strings.Join(frame(p, s, 120, 30), "\n"); strings.Contains(text, "Old change") || !strings.Contains(text, "First new change") {
		t.Fatalf("tab keeps only new and broken entries:\n%s", text)
	}
}

func TestWrapKeepsKeyTermsAndCodeWhole(t *testing.T) {
	got := wrapRich("Press `g O` for [[Custom Lists]] (`S`/`space`) now", 14)
	want := []string{"Press `g O` for", "[[Custom Lists]]", "(`S`/`space`) now"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func newChanges() data {
	return data{recs: []domain.Record{
		change("v0.3.10-1", "v0.3.10", domain.ChangeNew, "One", ""),
		change("v0.3.10-2", "v0.3.10", domain.ChangeNew, "Two", ""),
		change("v0.3.9-1", "v0.3.9", domain.ChangeNew, "Three", ""),
	}}
}

func TestMovingWithAnOpenEntryMarksTheNextOneSeen(t *testing.T) {
	s, p := newChanges(), &Page{}
	frame(p, s, 120, 30)
	if got := p.Do(page.Select{Index: 1}, s); len(got) != 0 {
		t.Fatalf("nothing is open: %#v", got)
	}
	p.Do(page.Command{Name: "open"}, s)
	for _, step := range []struct {
		in page.Intent
		id string
	}{{page.Select{Index: 0}, "v0.3.10-1"}, {page.JumpRoot{Delta: 1}, "v0.3.9-1"}} {
		p.scroll = 2
		want := []page.Effect{page.Patch{Ref: domain.Ref{Kind: "change", ID: step.id}, Props: map[string]any{"state": domain.ChangeSeen}}}
		if got := p.Do(step.in, s); !reflect.DeepEqual(got, want) || p.scroll != 0 {
			t.Errorf("%#v: got %#v and scroll %d", step.in, got, p.scroll)
		}
	}
}

func TestAClickInsideAboutBelongsToTheModal(t *testing.T) {
	for _, c := range []struct {
		p     *Page
		scope string
	}{{Inside(), "modal"}, {&Page{}, "page"}} {
		s := newChanges()
		c.p.Do(page.Settle{W: 120, H: 30}, s)
		c.p.Do(page.Command{Name: "open"}, s)
		screen := render.NewScreen(120, 30)
		c.p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 120, H: 30}, Palette: render.DefaultPalette(), Live: true}, s)
		kinds := map[string]bool{}
		for y := range 30 {
			for x := range 120 {
				for _, z := range screen.HitsAt(x, y) {
					if kinds[z.Kind] = true; z.Scope != c.scope {
						t.Fatalf("%s has the scope %q, want %q", z.Kind, z.Scope, c.scope)
					}
				}
			}
		}
		for _, kind := range []string{"region", "version", "row", "entry"} {
			if !kinds[kind] {
				t.Errorf("%s: nothing to click for %s", c.scope, kind)
			}
		}
	}
}

func TestAnOpenEntryComesBackOnlyWhenItIsStillThere(t *testing.T) {
	s, p := newChanges(), &Page{}
	frame(p, s, 120, 30)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "open"}, s)
	p.scroll = 2
	raw, err := json.Marshal(p.Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	same, gone := &Page{}, &Page{}
	same.Resume(raw, s)
	if rec, _ := same.focused(); !same.open || same.scroll != 2 || rec.ID != "v0.3.10-2" {
		t.Errorf("open %v, scroll %d, on %q", same.open, same.scroll, rec.ID)
	}
	gone.Resume(raw, data{recs: []domain.Record{s.recs[0], s.recs[2]}})
	if gone.open || gone.scroll != 0 {
		t.Errorf("the entry is gone: open %v, scroll %d", gone.open, gone.scroll)
	}
}

// releases has a page for each release.
type releases struct{ data }

func (releases) Release(string) (domain.Release, bool)     { return domain.Release{}, false }
func (releases) Default(domain.Ref) (domain.Builtin, bool) { return domain.Builtin{}, false }
func (releases) Members(string) []page.Choice              { return nil }

// coldReleases counts the changes before it can list them, as a window does at first.
type coldReleases struct {
	releases
	there int
}

func (c coldReleases) Count(string) int { return c.there }

func TestAReleaseAskedForBeforeItsChangesAreReadOpensWithThem(t *testing.T) {
	warm := coldReleases{releases{newChanges()}, len(newChanges().recs)}
	cold := coldReleases{there: warm.there}
	canvas := page.Canvas{Screen: render.NewScreen(120, 30), Area: render.Rect{W: 120, H: 30}, Palette: render.DefaultPalette(), Live: true}
	for _, tc := range []struct {
		name, ask, want string
		then            page.Intent
	}{
		{"one release", "v0.3.9", "v0.3.9", page.Settle{W: 120, H: 30}},
		{"one that is not there", "v0.9.9", "", page.Settle{W: 120, H: 30}},
		{"esc before it is read", "v0.3.9", "", page.Command{Name: "esc"}},
	} {
		p := &Page{}
		p.Do(page.Settle{W: 120, H: 30}, cold)
		p.Do(page.Command{Name: "release", Arg: tc.ask}, cold)
		p.Do(tc.then, cold)
		if p.Draw(canvas, cold); p.relVersion != "" {
			t.Errorf("%s: %q is open and not read", tc.name, p.relVersion)
		}
		if p.Draw(canvas, warm); p.relVersion != tc.want {
			t.Errorf("%s: %q is open, want %q", tc.name, p.relVersion, tc.want)
		}
	}
}

func TestAnEntryOfAReleaseScrollsAfterAnUpdate(t *testing.T) {
	s := releases{newChanges()}
	s.recs[0].Props["steps"] = strings.Repeat("enter => does it\n", 40)
	p := &Page{}
	p.Do(page.Settle{W: 120, H: 30}, s)
	p.Do(page.Command{Name: "release", Arg: "v0.3.10"}, s)
	raw, err := json.Marshal(p.Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	p = &Page{}
	p.Resume(raw, s)
	p.Do(page.Settle{W: 120, H: 30}, s)
	p.Do(page.Command{Name: "open"}, s)
	p.Do(page.Wheel{Delta: 1000}, s)
	_, textW, bodyH := entrySize(120, 30)
	if want := len(entryLines(s, s.recs[0], textW)) - bodyH; p.relVersion == "" || want <= 0 || p.scroll != want {
		t.Errorf("release %q: scroll %d, want %d", p.relVersion, p.scroll, want)
	}
}
