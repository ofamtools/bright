package reading

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

func titles(entries []entry) (out []string) {
	for _, e := range entries {
		out = append(out, e.branch.Lead+e.rec.ID)
	}
	return out
}

func TestTasksAreFoldedUntilTheyAreOpened(t *testing.T) {
	task := func(id, parent string) domain.Record {
		return domain.Record{Kind: "task", ID: id, Props: map[string]any{"title": id, "parentId": parent}}
	}
	x := &reader{tree: domain.BuildTaskTree([]domain.Record{task("a", ""), task("a1", "a"), task("a2", "a"), task("a11", "a1"), task("b", "")}, nil)}
	all := map[string]entry{}
	var shown []entry
	for _, rec := range x.tree.Records() {
		all[rec.ID] = x.taskEntry(rec)
		shown = append(shown, all[rec.ID])
	}
	deep := []entry{all["a11"]}
	for name, c := range map[string]struct {
		q     board.Query
		shown []entry
		find  bool
		want  []string
	}{
		"folded":             {board.Query{}, shown, false, []string{"a", "b"}},
		"all below one":      {board.Query{Open: map[string]bool{"a": true}}, shown, false, []string{"a", "├─ a1", "│  └─ a11", "└─ a2", "b"}},
		"but not one branch": {board.Query{Open: map[string]bool{"a": true, "a1": false}}, shown, false, []string{"a", "├─ a1", "└─ a2", "b"}},
		"everything":         {board.Query{Open: map[string]bool{"": true}}, shown, false, []string{"a", "├─ a1", "│  └─ a11", "└─ a2", "b"}},
		"what is looked for": {board.Query{}, deep, true, []string{"a", "└─ a1", "   └─ a11"}},
		"what is to show":    {board.Query{Show: domain.Ref{Kind: "task", ID: "a11"}, Open: map[string]bool{"a": false}}, deep, false, []string{"a", "└─ a1", "   └─ a11"}},
	} {
		if got := titles(x.grow(all, c.shown, c.q, c.find)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Only a task with others below it says how far it is.
func TestATaskSaysHowFarThoseBelowItAre(t *testing.T) {
	task := func(id, parent, status string) domain.Record {
		return domain.Record{Kind: "task", ID: id, Props: map[string]any{"title": id, "parentId": parent, "status": status}}
	}
	x := &reader{tree: domain.BuildTaskTree([]domain.Record{task("a", "", "todo"), task("a1", "a", "done"), task("a2", "a", "todo")}, nil)}
	for _, rec := range x.tree.Records() {
		share, count := -1, ""
		if rec.ID == "a" {
			share, count = 50, "1/2"
		}
		if row := x.taskRow(x.taskEntry(rec)); row.Share != share || row.Count != count {
			t.Errorf("%s: %d%% %q, want %d%% %q", rec.ID, row.Share, row.Count, share, count)
		}
	}
}

// A page has so many tasks at the top, and what is below them comes on top of that.
func TestAPageGrowsWithWhatIsUnfolded(t *testing.T) {
	var rows []entry
	for _, depth := range []int{0, 1, 1, 1, 0, 0} {
		rows = append(rows, entry{branch: board.Branch{Depth: depth}})
	}
	for _, c := range []struct {
		size, most int
		want       []int
	}{{2, 40, []int{5, 1}}, {2, 3, []int{3, 3}}, {6, 1, []int{6}}} {
		var got []int
		for _, page := range cut(rows, c.size, c.most) {
			got = append(got, len(page))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%d tasks and at most %d rows: %v, want %v", c.size, c.most, got, c.want)
		}
	}
	if pages := cut(nil, 6, 40); len(pages) != 1 || len(pages[0]) != 0 {
		t.Errorf("no rows make %v", pages)
	}
}
