package schedules

import (
	"iter"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
)

type data struct {
	page.Snapshot // the methods that these tests do not reach
	records       []domain.Record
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

func TestListsOnlyWhatIsActive(t *testing.T) {
	rec := func(kind, id, prop, val string) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{prop: val}}
	}
	s := data{records: []domain.Record{
		rec("pomodoro", "p1", "state", "paused"), rec("pomodoro", "p2", "state", "stopped"),
		rec("run", "r1", "status", "done"), rec("run", "r2", "status", "needs_input"),
		rec("service", "s1", "status", "stopped"), rec("service", "s2", "status", "Running"),
		rec("schedule", "c1", "title", "off"),
	}}
	p := Spec().New()
	var got string
	for i := range p.Facts(s).Cursor.Size {
		p.Do(page.Select{Index: i}, s)
		got += p.Facts(s).Focused.ID + " "
	}
	if got != "c1 s2 r2 p1 " {
		t.Fatalf("rows are %q", got)
	}
	if e := p.Do(page.Command{Name: "edit"}, s); e[0].(page.Form).Record.ID != "p1" {
		t.Fatalf("enter must edit the focused row, got %v", e)
	}
}
