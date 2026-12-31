package diff

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot
	records map[domain.Ref]domain.Record
	search  string
}

func (d data) Search() string                        { return d.search }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := d.records[ref]
	return rec, ok
}

func (d data) Flag(_ string, fallback bool) bool { return fallback }

func task(title string, archived bool) domain.Record {
	return domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": title, "archived": archived}}
}

func opened(s page.Snapshot) *Page {
	p := &Page{}
	p.Do(page.ShowChange{Change: domain.ChangeSet{
		Seq: 7, Ref: domain.Ref{Kind: "task", ID: "t1"}, Before: task("Old", false), After: task("New", false),
		Changes: []domain.FieldChange{{Field: "title", Before: "Old", After: "New"}, {Field: "due", Before: nil, After: "a\nb", Added: true}},
	}}, s)
	return p
}

func only(t *testing.T, effects []page.Effect) page.Effect {
	t.Helper()
	if len(effects) != 1 {
		t.Fatalf("want one effect, got %+v", effects)
	}
	return effects[0]
}

func TestUndoAsksForTheFieldAndReportsTheResult(t *testing.T) {
	s := data{}
	p := opened(s)
	do := func(name string) page.Effect { t.Helper(); return only(t, p.Do(page.Command{Name: name}, s)) }

	p.Do(page.Command{Name: "next"}, s)
	p.Do(page.Command{Name: "next"}, s) // stays on the last field
	undo := page.Undo{Ref: domain.Ref{Kind: "task", ID: "t1"}, Seq: 7, Field: "due"}
	if got := do("undo"); got != undo {
		t.Fatalf("undo = %+v, want %+v", got, undo)
	}
	if got := only(t, p.Do(page.Undone{Undo: undo, Record: task("New", false)}, s)); got != (page.Status{Text: "Undid due on task:t1 -> (none)"}) {
		t.Fatalf("status after undo = %+v", got)
	}
	if got := only(t, p.Do(page.Undone{Undo: undo, Err: errors.New("no such field")}, s)); got != (page.Status{Text: "no such field", IsErr: true}) {
		t.Fatalf("status after a failed undo = %+v", got)
	}

	all := page.Undo{Ref: undo.Ref, Seq: 7, All: true}
	if got := do("undo all"); got != all {
		t.Fatalf("undo all = %+v, want %+v", got, all)
	}
	if got := only(t, p.Do(page.Undone{Undo: all}, s)); got != (page.Status{Text: "Undid change set #7 (2 field(s)) on task:t1"}) {
		t.Fatalf("status after undo all = %+v", got)
	}
}

func TestEditOffersTheOldValues(t *testing.T) {
	s := data{}
	p := opened(s)
	for name, want := range map[string]map[string]any{"edit": {"title": "Old"}, "edit all": {"title": "Old", "due": nil}} {
		got, ok := only(t, p.Do(page.Command{Name: name}, s)).(page.Reapply)
		if !ok || got.Focus != "title" || !reflect.DeepEqual(got.Values, want) {
			t.Errorf("%s = %+v, want values %v on title", name, got, want)
		}
	}
	empty := &Page{}
	for _, name := range []string{"undo", "edit", "edit all"} {
		if got, ok := only(t, empty.Do(page.Command{Name: name}, s)).(page.Status); !ok || !got.IsErr {
			t.Errorf("%s without changes = %+v, want an error", name, got)
		}
	}
}

func TestFocusedRecordIsCurrentUnlessArchived(t *testing.T) {
	ref := domain.Ref{Kind: "task", ID: "t1"}
	for _, tc := range []struct {
		now  map[domain.Ref]domain.Record
		want string
	}{
		{map[domain.Ref]domain.Record{ref: task("Now", false)}, "Now"},
		{map[domain.Ref]domain.Record{ref: task("Now", true)}, "New"},
		{nil, "New"},
	} {
		s := data{records: tc.now}
		if f := opened(s).Facts(s); !f.HasFocused || f.Focused.Title() != tc.want || f.Badge.Text != "↺ DIFF #7" {
			t.Errorf("facts = %+v, want %s", f, tc.want)
		}
	}
}

func TestDrawChangesNothing(t *testing.T) {
	s := data{}
	p := opened(s)
	p.Do(page.Select{Index: 1}, s)
	before := *p
	screen := render.NewScreen(80, 14)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 80, H: 14}, Live: true}, s)
	if !reflect.DeepEqual(before, *p) {
		t.Fatal("Draw changed the page")
	}
	var text strings.Builder
	for y := range 14 {
		for x := range 80 {
			text.WriteRune(max(' ', screen.CellAt(x, y).Rune))
		}
	}
	for _, want := range []string{"Change Set #7", "ADDED", "- old: (none)", "+ new: a ↵ b"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("frame lacks %q", want)
		}
	}
	// Clicking crumb back emits Back effect.
	if got := only(t, p.Do(page.Click{Kind: "crumb", ID: "back"}, s)); got != (page.Back{Else: domain.Ref{Kind: "task", ID: "t1"}}) {
		t.Errorf("crumb click = %+v, want back", got)
	}
}

func TestMotionsAndEscReachThePage(t *testing.T) {
	s := data{}
	p := opened(s)
	p.Do(page.Select{Index: 1}, s)
	f := p.Facts(s)
	if f.Cursor.At != 1 || f.Cursor.Size != 2 || f.Cursor.RowHeight == 0 {
		t.Errorf("cursor = %+v, want row 1 of 2", f.Cursor)
	}
	if f.Extra["nestedNav"] != "true" {
		t.Error("without nestedNav the shell keeps esc for itself")
	}
	if got := only(t, p.Do(page.Command{Name: "esc"}, s)); got != (page.Back{Else: domain.Ref{Kind: "task", ID: "t1"}}) {
		t.Errorf("esc = %+v, want back", got)
	}
}

func TestReadlineCommandsMoveCursor(t *testing.T) {
	s := data{}
	p := opened(s)
	p.Do(page.Command{Name: "next"}, s)
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Fatalf("next command moved cursor to %d, want 1", got)
	}
	p.Do(page.Command{Name: "previous"}, s)
	if got := p.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("previous command moved cursor to %d, want 0", got)
	}
}

func TestDiffLiveSearchFiltersFieldChanges(t *testing.T) {
	s := data{}
	p := opened(s)
	if f := p.Facts(s); f.ModeFor != "*" || f.Cursor.Size != 2 {
		t.Fatalf("initial diff facts: modeFor=%q size=%d", f.ModeFor, f.Cursor.Size)
	}
	s.search = "due"
	if f := p.Facts(s); f.Cursor.Size != 1 {
		t.Fatalf("filtered diff size = %d, want 1", f.Cursor.Size)
	}
	eff := only(t, p.Do(page.Command{Name: "undo"}, s))
	if u, ok := eff.(page.Undo); !ok || u.Field != "due" {
		t.Fatalf("undo on filtered diff = %#v, want Undo{Field: due}", eff)
	}
}
