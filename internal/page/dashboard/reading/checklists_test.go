package reading

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

type listSnapshot struct {
	paneSnapshot
	records []domain.Record
}

func (s listSnapshot) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, rec := range s.records {
			if rec.Kind == kind && !yield(rec) {
				return
			}
		}
	}
}

func listReader() *reader {
	rec := func(kind, id string, props map[string]any) domain.Record {
		props["title"] = id
		return domain.Record{Kind: kind, ID: id, Props: props}
	}
	tasks := []domain.Record{
		rec("task", "loose", map[string]any{"status": "todo"}),
		rec("task", "in-ux", map[string]any{"status": "done", "checklistId": "ux"}),
	}
	x := &reader{taskNews: map[string]int{"in-ux": 2}, tree: domain.BuildTaskTree(tasks, nil), snap: listSnapshot{records: []domain.Record{
		rec("checklist", "ux", map[string]any{}),
		rec("checklist", "all-done", map[string]any{"states": []string{"open", "shipped", "done"}}),
		rec("checklist", "old", map[string]any{"archived": true}),
		rec("checklist_item", "second", map[string]any{"checklistId": "ux", "order": 20}),
		rec("checklist_item", "first", map[string]any{"checklistId": "ux", "order": 10}),
		rec("checklist_item", "below", map[string]any{"checklistId": "ux", "order": 5, "parentId": "first", "state": "done"}),
		rec("checklist_item", "ready", map[string]any{"checklistId": "all-done", "state": "done"}),
	}}}
	x.readChecklists()
	return x
}

func TestChecklistsSayHowFarTheyAre(t *testing.T) {
	q := board.Query{Checklists: true, Sizes: board.Sizes{List: 10}}
	got := map[string]string{}
	x := listReader()
	sec := x.section(x.checklists(), q)
	for _, row := range sec.Rows {
		got[row.Record.ID] = row.Count
		if row.Unread != (row.Record.ID == "ux") {
			t.Errorf("%s: unread %v", row.Record.ID, row.Unread)
		}
	}
	// The tasks without a checklist are in the default one, though no record of it is there.
	if len(got) != 3 || got["ux"] != "2/4" || got["all-done"] != "1/1" || got[domain.DefaultTasksChecklistID] != "0/1" {
		t.Errorf("checklists = %v", got)
	}
	for _, f := range sec.Filters {
		if want := map[string]int{board.All: 3, board.Open: 2, board.Done: 1, board.Unread: 1}[f.ID]; f.Count != want {
			t.Errorf("filter %s has %d, want %d", f.ID, f.Count, want)
		}
	}
}

func TestAnOpenChecklistShowsItsTasksAndItems(t *testing.T) {
	x := listReader()
	q := board.Query{Checklist: "ux", Open: map[string]bool{"first": true}, Sizes: board.Sizes{List: 10, Tree: 40}}
	if got := x.opened(board.Query{Checklist: "ux", Show: domain.Ref{Kind: "task", ID: "loose"}}); got != domain.DefaultTasksChecklistID {
		t.Errorf("turning to a loose task opens %q", got)
	}
	if got := x.opened(board.Query{Checklist: "old"}); got != "" {
		t.Errorf("an archived checklist opens as %q", got)
	}
	x.inside(x.opened(q))
	sec := x.section(x.tasks(q), q)
	var got []string
	for _, row := range sec.Rows {
		got = append(got, row.Branch.Lead+row.Record.ID)
	}
	if want := []string{"first", "└─ below", "second", "in-ux"}; !slices.Equal(got, want) || sec.Title != "ux" || sec.Back == "" {
		t.Errorf("%q with the way back %q has %q, want %q", sec.Title, sec.Back, got, want)
	}
}
