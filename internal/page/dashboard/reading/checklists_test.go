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
	// Default Checklists-page tree parity mode: expanded by default, clean depth indentation,
	// Done (N) divider, no ASCII connectors.
	x := listReader()
	q := board.Query{Checklist: "ux", Sizes: board.Sizes{List: 10, Tree: 40}}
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
		got = append(got, row.Record.ID)
	}
	if want := []string{"first", "below", "second", "in-ux"}; !slices.Equal(got, want) || sec.Title != "ux" || sec.Back == "" || !sec.ChecklistTree {
		t.Errorf("%q with the way back %q (parity=%v) has %q, want %q", sec.Title, sec.Back, sec.ChecklistTree, got, want)
	}
	if !sec.Rows[0].Branch.Open || !sec.Rows[0].Branch.Folds || sec.Rows[1].Branch.Depth != 1 || sec.Rows[1].Branch.Lead != "" {
		t.Errorf("expected expanded-by-default clean indent tree, got row0=%+v row1=%+v", sec.Rows[0].Branch, sec.Rows[1].Branch)
	}
	if sec.Rows[3].Branch.Divider != "Done (1)" {
		t.Errorf("expected Done (1) divider on completed root, got %q", sec.Rows[3].Branch.Divider)
	}

	// Collapsing "first" hides "below" and reports Hidden=1 for (+1) badge.
	qFold := board.Query{Checklist: "ux", Open: map[string]bool{"first": false}, Sizes: board.Sizes{List: 10, Tree: 40}}
	secFold := x.section(x.tasks(qFold), qFold)
	if len(secFold.Rows) != 3 || secFold.Rows[0].Branch.Open || secFold.Rows[0].Branch.Hidden != 1 {
		t.Errorf("collapsed parity tree = %+v", secFold.Rows)
	}

	// Opt-out (ui.dashboard_checklist_tree_parity=false) keeps legacy collapsed ASCII connectors.
	xLegacy := listReader()
	ls := xLegacy.snap.(listSnapshot)
	ls.flags = map[string]bool{domain.DashboardChecklistTreeParitySetting: false}
	xLegacy.snap = ls
	qLegacy := board.Query{Checklist: "ux", Open: map[string]bool{"first": true}, Sizes: board.Sizes{List: 10, Tree: 40}}
	xLegacy.inside(xLegacy.opened(qLegacy))
	secLegacy := xLegacy.section(xLegacy.tasks(qLegacy), qLegacy)
	var gotLegacy []string
	for _, row := range secLegacy.Rows {
		gotLegacy = append(gotLegacy, row.Branch.Lead+row.Record.ID)
	}
	if want := []string{"first", "└─ below", "second", "in-ux"}; !slices.Equal(gotLegacy, want) || secLegacy.ChecklistTree {
		t.Errorf("legacy opt-out = %q (parity=%v), want %q", gotLegacy, secLegacy.ChecklistTree, want)
	}
}

func TestChecklistSpacersPreservedAndExcludedFromProgress(t *testing.T) {
	rec := func(kind, id string, props map[string]any) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: props}
	}
	x := &reader{taskNews: map[string]int{}, snap: listSnapshot{records: []domain.Record{
		rec("checklist", "cl", map[string]any{"title": "Custom", "states": []string{"todo", "doing", "done"}}),
		rec("checklist_item", "a", map[string]any{"checklistId": "cl", "title": "First", "state": "doing", "order": 1}),
		rec("checklist_item", "sp", map[string]any{"checklistId": "cl", "title": "", "body": "", "order": 2}),
		rec("checklist_item", "b", map[string]any{"checklistId": "cl", "title": "Done item", "state": "done", "order": 3}),
	}}}
	x.readChecklists()
	rootSec := x.section(x.checklists(), board.Query{Checklists: true, Sizes: board.Sizes{List: 10}})
	if len(rootSec.Rows) != 1 || rootSec.Rows[0].Count != "1/2" {
		t.Fatalf("root progress should exclude spacer: got %+v", rootSec.Rows)
	}
	x.inside("cl")
	openSec := x.section(x.tasks(board.Query{Checklist: "cl", Sizes: board.Sizes{List: 10, Tree: 40}}), board.Query{Checklist: "cl", Sizes: board.Sizes{List: 10, Tree: 40}})
	if len(openSec.Rows) != 3 {
		t.Fatalf("expected 3 rows (open, spacer, done), got %d", len(openSec.Rows))
	}
	if openSec.Rows[0].StatePill.Text != "[doing]" || openSec.Rows[0].GutterBar != "▎" {
		t.Errorf("first row missing parity pill/gutter: %+v", openSec.Rows[0])
	}
	if !openSec.Rows[1].Blank {
		t.Errorf("second row should be blank spacer: %+v", openSec.Rows[1])
	}
	if openSec.Rows[2].Branch.Divider != "Done (1)" {
		t.Errorf("third row should carry Done (1) divider: %+v", openSec.Rows[2].Branch)
	}
}
