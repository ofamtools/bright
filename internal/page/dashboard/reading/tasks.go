package reading

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// taskTree are the tasks that the page can show, in the order that the app keeps them in.
func taskTree(s page.Snapshot) domain.TaskTreeIndex {
	ranks := map[string]int{}
	for i, rec := range s.TaskTree() {
		ranks[rec.ID] = i
	}
	var tasks []domain.Record
	for rec := range s.Records("task") {
		if !rec.BoolProp("archived") {
			tasks = append(tasks, rec)
		}
	}
	return domain.BuildTaskTree(tasks, ranks)
}

// above are the tasks over one, from the nearest up.
func (x *reader) above(ref domain.Ref) []string {
	var out []string
	if ref.Kind == "task" || ref.Kind == "checklist_item" {
		for id := x.tree.Parent(ref.ID); id != ""; id = x.tree.Parent(id) {
			out = append(out, id)
		}
	}
	return out
}

// tasks is a tree with the open ones first. A task is unread while an answer to it is.
func (x *reader) tasks(q board.Query) list {
	l := list{id: board.Tasks, title: "Tasks", tone: "emerald", newKind: "task", add: "+ Add a task", empty: "Nothing on the list", row: x.taskRow,
		chips: []board.Filter{{ID: board.Open, Label: "Open"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Done, Label: "Done"}}}
	if list, ok := x.checklist[q.Checklist]; ok {
		l.title, l.back = list.Title(), "← Checklists"
	}
	all := map[string]entry{}
	for _, rec := range x.tree.Records() {
		e := x.taskEntry(rec)
		all[rec.ID] = e
		if x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("description")) {
			l.entries = append(l.entries, e)
		}
	}
	l.grow = func(shown []entry, filter string) []entry {
		return x.grow(all, shown, q, x.search != "" || filter == board.Unread)
	}
	return l
}

func (x *reader) taskEntry(rec domain.Record) entry {
	order := []string{"in_progress", "review", "blocked", "todo"}
	if rec.Kind == "checklist_item" {
		return x.itemEntry(rec)
	}
	e := entry{rec: rec, at: rec.UpdatedAt, status: cmp.Or(rec.StringProp("status"), "todo"), unread: x.taskNews[rec.ID] > 0}
	if x.done(rec) {
		e.rank, e.in = len(order), append(e.in, board.Done)
	} else {
		e.rank, e.in = max(0, slices.Index(order, e.status)), append(e.in, board.Open)
	}
	if e.unread {
		e.in = append(e.in, board.Unread)
	}
	return e
}

func (x *reader) itemEntry(rec domain.Record) entry {
	states := ItemStates(x.checklist[checklistOf(rec)])
	e := entry{rec: rec, at: rec.UpdatedAt, status: itemState(rec, states), order: 1 + x.ranks[rec.ID], in: []string{board.Open}}
	if x.done(rec) {
		e.rank, e.in = 4, []string{board.Done}
	}
	return e
}

func taskDone(rec domain.Record) bool {
	status := rec.StringProp("status")
	return status == "done" || status == "cancelled"
}

// grow puts the shown tasks below those that they belong to. All is folded at first. Unfolding a
// task shows everything below it, except what was folded by itself. With find the way to each of
// the shown tasks is open, because the owner looks for them.
func (x *reader) grow(all map[string]entry, shown []entry, q board.Query, find bool) []entry {
	kept, found, must := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, e := range shown {
		kept[e.rec.ID] = true
		for _, id := range x.above(e.rec.Ref()) {
			kept[id] = true
			found[id] = find
		}
	}
	for _, id := range x.above(q.Show) {
		must[id] = true
	}
	below := func(id string) (out []entry) {
		for _, rec := range x.tree.Siblings(id) {
			if kept[rec.ID] {
				out = append(out, all[rec.ID])
			}
		}
		return out
	}
	var out []entry
	var add func(e entry, lead, guide string, depth int, open bool)
	add = func(e entry, lead, guide string, depth int, open bool) {
		kids := below(e.rec.ID)
		chosen, has := q.Open[e.rec.ID]
		switch {
		case must[e.rec.ID]:
			open = true
		case has:
			open = chosen
		case found[e.rec.ID]:
			open = true
		}
		e.branch = board.Branch{Lead: lead, Depth: depth, Folds: len(kids) > 0, Open: open && len(kids) > 0}
		out = append(out, e)
		if !e.branch.Open {
			return
		}
		for i, kid := range kids {
			if i == len(kids)-1 {
				add(kid, guide+"└─ ", guide+"   ", depth+1, open)
			} else {
				add(kid, guide+"├─ ", guide+"│  ", depth+1, open)
			}
		}
	}
	roots := below("")
	slices.SortStableFunc(roots, before)
	for _, root := range roots {
		add(root, "", "", 0, q.Open[""])
	}
	return out
}

func (x *reader) taskRow(e entry) board.Row {
	row := board.Row{Record: e.rec, Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, Share: -1, Done: x.done(e.rec), Branch: e.branch}
	_, row.Tone = look(e.status)
	row.Glyph = tick(row.Done)
	done, total, news := 0, 0, x.taskNews[e.rec.ID]
	for _, rec := range x.tree.Subtree(e.rec.ID)[1:] {
		total++
		if x.done(rec) {
			done++
		}
		if !e.branch.Open { // else its own row says it
			news += x.taskNews[rec.ID]
		}
	}
	if total > 0 {
		row.Share, row.Count = percent(done, total), fmt.Sprintf("%d/%d", done, total)
	}
	if news > 0 {
		row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d unread", news), Tone: "gold"})
	}
	if e.rec.Kind == "checklist_item" {
		row.Body = append(body("Item", "emerald", e.rec.Title()), body("Notes", "muted", e.rec.StringProp("body"))...)
		return row
	}
	row.Body = append(body("Task", "emerald", e.rec.TaskBody()), body("Description", "muted", e.rec.StringProp("description"))...)
	return row
}
