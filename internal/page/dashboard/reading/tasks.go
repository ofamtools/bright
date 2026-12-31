package reading

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklisttree"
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
// When inside an opened checklist and ui.dashboard_checklist_tree_parity is on (default), it uses
// the shared Checklists-page tree ordering, spacers, Done divider, expanded-by-default folding,
// state glyphs, and gutter accent bars.
func (x *reader) tasks(q board.Query) list {
	if cl, ok := x.checklist[q.Checklist]; ok && x.flag(domain.DashboardChecklistTreeParitySetting, true) {
		return x.checklistTreeList(cl, q)
	}
	l := list{id: board.Tasks, title: "Tasks", tone: "emerald", newKind: "task", add: "+ Add a task", empty: "Nothing on the list", row: x.taskRow,
		chips: []board.Filter{{ID: board.Open, Label: "Open"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Done, Label: "Done"}}}
	if cl, ok := x.checklist[q.Checklist]; ok {
		l.standsIn(checklisttree.ChecklistTitle(cl), "← Checklists")
	}
	all := map[string]entry{}
	for _, rec := range x.tree.Records() {
		if checklisttree.IsBlank(rec) {
			continue
		}
		e := x.taskEntry(rec)
		all[rec.ID] = e
		if x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("description")) {
			l.put(e)
		}
	}
	l.grownBy(func(shown []entry, filter string) []entry {
		return x.grow(all, shown, q, x.search != "" || filter == board.Unread)
	})
	return l
}

// checklistTreeList builds an opened checklist with full Checklists-page tree parity.
func (x *reader) checklistTreeList(cl domain.Record, q board.Query) list {
	states := checklisttree.ParseStatesFor(cl)
	doneBottom := x.flag("ui.checklists_done_bottom", true)
	keepSpacers := x.flag("ui.checklists_keep_spacers", true)
	folding := x.flag("ui.checklists_tree_folding", true) && x.search == ""

	ordered := checklisttree.OrderItemTree(x.tree.Records())
	nodes, _, _ := checklisttree.BuildTree(ordered, states, doneBottom)

	l := list{
		id: board.Tasks, title: checklisttree.ChecklistTitle(cl), tone: "emerald", newKind: "task",
		add: "+ Add a task", empty: "Nothing on the list", back: "← Checklists",
		checklistTree: true,
		hasTreeIndent: folding && slices.ContainsFunc(nodes, func(n checklisttree.Node) bool { return n.Under > 0 || n.Depth > 0 }),
		chips:         []board.Filter{{ID: board.Open, Label: "Open"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Done, Label: "Done"}},
	}
	all := make(map[string]entry, len(nodes))
	nodeByID := make(map[string]checklisttree.Node, len(nodes))
	for i, n := range nodes {
		nodeByID[n.Rec.ID] = n
		e := entry{rec: n.Rec, at: n.Rec.UpdatedAt, status: n.State, order: i + 1}
		if n.Rec.Kind == "task" {
			e.unread = x.taskNews[n.Rec.ID] > 0
		}
		if keepSpacers && n.Blank {
			all[n.Rec.ID] = e
			if x.search == "" {
				l.put(e)
			}
			continue
		}
		if !keepSpacers && n.Blank {
			continue
		}
		if n.Final {
			e.in = append(e.in, board.Done)
		} else {
			e.in = append(e.in, board.Open)
		}
		if e.unread {
			e.in = append(e.in, board.Unread)
		}
		all[n.Rec.ID] = e
		if x.found(n.Rec.Title(), n.Rec.StringProp("body"), n.Rec.StringProp("description"), n.State) {
			l.put(e)
		}
	}
	l.grownBy(func(shown []entry, filter string) []entry {
		return x.growChecklistTree(nodes, states, all, shown, filter, q, doneBottom, keepSpacers, folding)
	})
	l.drawnBy(func(e entry) board.Row {
		return x.checklistRow(e, nodeByID[e.rec.ID], states, keepSpacers)
	})
	return l
}

// growChecklistTree orders and folds an opened checklist with Checklists-page parity:
// expanded by default, clean depth indentation, (+N) folded descendant counts, and Done (N) divider.
func (x *reader) growChecklistTree(
	nodes []checklisttree.Node, states []string, all map[string]entry, shown []entry,
	filter string, q board.Query, doneBottom, keepSpacers, folding bool,
) []entry {
	filtering := filter != board.All || x.search != ""
	kept := make(map[string]bool, len(nodes))
	findAnc := make(map[string]bool)
	if !filtering {
		for _, n := range nodes {
			if keepSpacers || !n.Blank {
				kept[n.Rec.ID] = true
			}
		}
	} else {
		idxByID := make(map[string]int, len(nodes))
		for i, n := range nodes {
			idxByID[n.Rec.ID] = i
		}
		for _, e := range shown {
			i, ok := idxByID[e.rec.ID]
			if !ok || nodes[i].Blank {
				continue
			}
			kept[e.rec.ID] = true
			for up := nodes[i].Under; up > 0; up = nodes[up-1].Under {
				pid := nodes[up-1].Rec.ID
				kept[pid] = true
				findAnc[pid] = true
			}
		}
	}
	must := map[string]bool{}
	for _, id := range x.above(q.Show) {
		must[id] = true
	}

	// Count kept descendants per node (bottom-up, since nodes is DFS-ordered).
	keptDesc := make([]int, len(nodes))
	for i := len(nodes) - 1; i >= 0; i-- {
		if !kept[nodes[i].Rec.ID] {
			continue
		}
		if up := nodes[i].Under; up > 0 {
			keptDesc[up-1] += keptDesc[i] + 1
		}
	}

	defaultOpen := true
	if v, ok := q.Open[""]; ok {
		defaultOpen = v
	}

	nodeOpen := make([]bool, len(nodes))
	nodeHidden := make([]bool, len(nodes))
	var out []entry
	openRoots, doneRoots, firstDoneIdx := 0, 0, -1

	for i, n := range nodes {
		if !kept[n.Rec.ID] {
			continue
		}
		if n.Under > 0 && (nodeHidden[n.Under-1] || !nodeOpen[n.Under-1]) {
			nodeHidden[i] = true
			continue
		}
		open := defaultOpen
		if n.Under > 0 {
			open = nodeOpen[n.Under-1]
		}
		if !folding {
			open = true
		} else {
			if chosen, has := q.Open[n.Rec.ID]; has {
				open = chosen
			}
			if must[n.Rec.ID] || findAnc[n.Rec.ID] {
				open = true
			}
		}
		nodeOpen[i] = open
		folds := folding && keptDesc[i] > 0
		hidden := 0
		if folds && !open {
			hidden = keptDesc[i]
		}
		e := all[n.Rec.ID]
		e.branch = board.Branch{Depth: n.Depth, Folds: folds, Open: open && folds, Hidden: hidden}
		if doneBottom && n.Under == 0 && !n.Blank {
			if n.Over {
				if firstDoneIdx < 0 {
					firstDoneIdx = len(out)
				}
				doneRoots++
			} else {
				openRoots++
			}
		}
		out = append(out, e)
	}
	if doneBottom && openRoots > 0 && doneRoots > 0 && firstDoneIdx >= 0 {
		out[firstDoneIdx].branch.Divider = checklisttree.DoneDividerLabel(states, doneRoots)
	}
	return out
}

func (x *reader) checklistRow(e entry, n checklisttree.Node, states []string, keepSpacers bool) board.Row {
	if keepSpacers && n.Blank {
		return board.Row{Record: e.rec, Blank: true, Share: -1, Branch: e.branch}
	}
	glyph := checklisttree.StateGlyph(n.State, states)
	tone := checklisttree.StateColorName(n.State, states)
	bar, barTone := checklisttree.GutterBar(n.State, states, n.Final)
	fresh := !n.Final && checklisttree.StateIndex(n.State, states) == 0
	row := board.Row{
		Record: e.rec, Title: cmp.Or(strings.TrimSpace(e.rec.StringProp("title")), "(empty item)"),
		Status: n.State, Tone: tone, Glyph: glyph, GutterBar: bar, GutterTone: barTone,
		Since: e.at, Unread: e.unread, Share: -1, Done: n.Final, Fresh: fresh, Branch: e.branch,
	}
	if pill := checklisttree.StatePill(n.State, states, n.Final, keepSpacers, n.Blank); pill != "" {
		row.StatePill = board.Pill{Text: pill, Tone: tone}
	}
	done, total, news := 0, 0, x.taskNews[e.rec.ID]
	for _, rec := range x.tree.Subtree(e.rec.ID)[1:] {
		if keepSpacers && checklisttree.IsBlank(rec) {
			continue
		}
		total++
		if x.done(rec) {
			done++
		}
		if !e.branch.Open {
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
