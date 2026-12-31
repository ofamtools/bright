package reading

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/checklisttree"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// work is what is in one checklist.
type work struct {
	done, total, news int
	last              time.Time
	found             bool // the search finds something in it
}

// readChecklists has the checklists in reach, and the items of those that are not kept as tasks.
// Tasks without a checklist are in the default one, so that one is there as long as there are any.
func (x *reader) readChecklists() {
	x.checklist = map[string]domain.Record{}
	for rec := range x.snap.Records("checklist") {
		if !rec.BoolProp("archived") {
			x.checklist[rec.ID] = rec
		}
	}
	keepSpacers := x.flag("ui.checklists_keep_spacers", true)
	for rec := range x.snap.Records("checklist_item") {
		if rec.BoolProp("archived") {
			continue
		}
		if !keepSpacers && checklisttree.IsBlank(rec) {
			continue
		}
		x.items = append(x.items, rec)
	}
	slices.SortStableFunc(x.items, checklisttree.ByOrder)
	if _, ok := x.checklist[domain.DefaultTasksChecklistID]; !ok && slices.ContainsFunc(x.tree.Records(), func(rec domain.Record) bool {
		return domain.TaskChecklistID(rec) == domain.DefaultTasksChecklistID
	}) {
		x.checklist[domain.DefaultTasksChecklistID] = domain.Record{Kind: "checklist", ID: domain.DefaultTasksChecklistID, Props: map[string]any{"title": "Tasks"}}
	}
}

// checklistOf is the one that a task or an item is in.
func checklistOf(rec domain.Record) string {
	if rec.Kind == "task" {
		return domain.TaskChecklistID(rec)
	}
	return strings.TrimSpace(rec.StringProp("checklistId"))
}

// opened is the checklist to show the inside of: that of the record to turn to, or else the one that
// the owner opened, as long as it is there.
func (x *reader) opened(q board.Query) string {
	id := q.Checklist
	switch q.Show.Kind {
	case "checklist":
		id = ""
	case "task", "checklist_item":
		for _, rec := range slices.Concat(x.tree.Records(), x.items) {
			if _, ok := x.checklist[checklistOf(rec)]; ok && rec.Ref() == q.Show {
				id = checklistOf(rec)
			}
		}
	}
	if _, ok := x.checklist[id]; !ok {
		return ""
	}
	return id
}

// inside leaves only what is in one checklist in the tree. Its items keep their own order.
func (x *reader) inside(id string) {
	var in []domain.Record
	ranks := map[string]int{}
	for _, rec := range slices.Concat(x.tree.Records(), x.items) {
		if checklistOf(rec) == id {
			ranks[rec.ID] = len(in)
			in = append(in, rec)
		}
	}
	x.tree, x.ranks = domain.BuildTaskTree(in, ranks), ranks
}

// done is whether a task or an item is finished, by the states of the checklist that it is in.
func (x *reader) done(rec domain.Record) bool {
	list, ok := x.checklist[checklistOf(rec)]
	if rec.Kind == "task" {
		return taskDone(rec) || ok && checklisttree.IsRecordFinal(rec, checklisttree.EffectiveRecordState(rec, checklisttree.ParseStatesFor(list)), checklisttree.ParseStatesFor(list))
	}
	states := checklisttree.ParseStatesFor(list)
	return checklisttree.IsRecordFinal(rec, checklisttree.EffectiveRecordState(rec, states), states)
}

// ItemStates are the states of the items of a checklist: its own, or else open and done.
func ItemStates(list domain.Record) []domain.ListState {
	if raw, ok := list.Props["states"]; ok && raw != nil {
		return domain.ParseListStates(raw)
	}
	return domain.ParseListStates(checklisttree.DefaultStates())
}

func itemState(rec domain.Record, states []domain.ListState) string {
	return cmp.Or(strings.TrimSpace(rec.StringProp("state")), states[0].Name)
}

// checklists are all of them: the pinned first, then the starred, then those with something open.
func (x *reader) checklists() list {
	l := list{id: board.Tasks, title: "Checklists", tone: "emerald", newKind: "checklist", add: "+ Add a task", empty: "There is no checklist yet", lists: true,
		chips: []board.Filter{{ID: board.Open, Label: "Open"}, {ID: board.Done, Label: "Done"}, {ID: board.Unread, Label: "Unread"}}}
	in := map[string]*work{}
	for id := range x.checklist {
		in[id] = &work{}
	}
	keepSpacers := x.flag("ui.checklists_keep_spacers", true)
	for _, rec := range slices.Concat(x.tree.Records(), x.items) {
		of, ok := in[checklistOf(rec)]
		if !ok {
			continue
		}
		if keepSpacers && checklisttree.IsBlank(rec) {
			continue
		}
		of.total++
		if x.done(rec) {
			of.done++
		}
		if rec.Kind == "task" {
			of.news += x.taskNews[rec.ID]
		}
		if rec.UpdatedAt.After(of.last) {
			of.last = rec.UpdatedAt
		}
		of.found = of.found || x.search != "" && x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("description"))
	}
	for id, rec := range x.checklist {
		of := in[id]
		if !of.found && !x.found(checklisttree.ChecklistTitle(rec), rec.StringProp("description")) {
			continue
		}
		e := entry{rec: rec, at: rec.UpdatedAt, status: "open", rank: 3, unread: of.news > 0}
		if of.last.After(e.at) {
			e.at = of.last
		}
		switch {
		case of.done < of.total:
			e.rank, e.in = 2, append(e.in, board.Open)
		case of.total > 0:
			e.status, e.in = "done", append(e.in, board.Done)
		default:
			e.status = "empty"
		}
		if e.unread {
			e.in = append(e.in, board.Unread)
		}
		if rec.BoolProp("pinned") {
			e.rank = 0
		} else if x.snap.Starred(rec) {
			e.rank = 1
		}
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		of := in[e.rec.ID]
		row := board.Row{Record: e.rec, Title: checklisttree.ChecklistTitle(e.rec), Status: e.status, Since: e.at, Unread: e.unread, Done: e.status == "done",
			Glyph: cmp.Or(domain.FirstLine(e.rec.StringProp("icon")), "☑"), Tone: "cyan", Share: percent(of.done, of.total), Count: fmt.Sprintf("%d/%d", of.done, of.total)}
		if row.Done {
			row.Tone = "emerald"
		}
		if of.news > 0 {
			row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d unread", of.news), Tone: "gold"})
		}
		row.Body = body("What it is for", "muted", e.rec.StringProp("description"))
		if of.total > 0 {
			row.Body = append(row.Body, board.Line{Text: "What is in it", Tone: "emerald", Head: true})
			for _, rec := range slices.Concat(x.tree.Records(), x.items) {
				if checklistOf(rec) != e.rec.ID || keepSpacers && checklisttree.IsBlank(rec) {
					continue
				}
				if len(row.Body) > insideLines {
					row.Body = append(row.Body, board.Line{Text: "…"})
					break
				}
				row.Body = append(row.Body, board.Line{Text: tick(x.done(rec)) + " " + domain.ShowControls(domain.FirstLine(rec.Title()))})
			}
		}
		return row
	})
	return l
}

// insideLines is how many lines the inspector has at most for what is in a checklist.
const insideLines = 60

func tick(done bool) string {
	if done {
		return "☑"
	}
	return "☐"
}
