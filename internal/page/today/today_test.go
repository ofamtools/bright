package today

import (
	"iter"
	"reflect"
	"slices"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	records       []domain.Record
	live          []domain.Record
}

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
		domain.Record{Kind: "question", ID: "q", Props: map[string]any{"title": "Which?", "status": "open", "paneId": "p-live"}})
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
