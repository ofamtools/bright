package tasks

import (
	"cmp"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dispatched"
)

// taskFoldView is a cycle-safe projection of a task list with collapsed subtrees hidden.
type taskFoldView struct {
	parentOf       map[string]string
	childrenOf     map[string][]string
	descendants    map[string]int
	collapsed      map[string]bool
	hasAnyChildren bool
	visible        []domain.Record
	today          domain.DayTasks // for the ☀ markers
	doneSplitIdx   int             // index in visible where bottom Done section starts, or -1
	doneRootCount  int             // number of fully-done root trees in Done section
	flat           bool            // the rows are the root tasks alone
	heading        string          // the opened task: its row is the heading of the list
	found          map[string]int  // by root task, what the search finds under it; nil without one
}

func buildTaskFoldView(base []domain.Record, isCollapsed func(string) bool, enabled bool) taskFoldView {
	return foldViewWith(base, func(t domain.Record) string { return t.StringProp("parentId") }, isCollapsed, enabled)
}

func foldViewWith(base []domain.Record, parentOf func(domain.Record) string, isCollapsed func(string) bool, enabled bool) taskFoldView {
	fv := taskFoldView{
		parentOf:     make(map[string]string, len(base)),
		childrenOf:   map[string][]string{},
		descendants:  map[string]int{},
		doneSplitIdx: -1,
	}
	if len(base) == 0 {
		return fv
	}

	present := make(map[string]bool, len(base))
	for _, t := range base {
		present[t.ID] = true
	}
	for _, t := range base {
		pid := parentOf(t)
		if pid == "" || pid == t.ID || !present[pid] {
			continue
		}
		fv.parentOf[t.ID] = pid
	}

	// Break any parent cycles before computing children and descendant counts.
	walk := make(map[string]int, len(base)) // which walk up came by here
	for i, t := range base {
		cur := t.ID
		for cur != "" && walk[cur] == 0 {
			walk[cur] = i + 1
			cur = fv.parentOf[cur]
		}
		if cur != "" && walk[cur] == i+1 {
			delete(fv.parentOf, cur)
		}
	}

	for _, t := range base {
		if pid := fv.parentOf[t.ID]; pid != "" {
			fv.childrenOf[pid] = append(fv.childrenOf[pid], t.ID)
		}
	}
	fv.hasAnyChildren = len(fv.childrenOf) > 0

	var countDesc func(id string) int
	countDesc = func(id string) int {
		if n, ok := fv.descendants[id]; ok {
			return n
		}
		total := 0
		for _, cid := range fv.childrenOf[id] {
			total += 1 + countDesc(cid)
		}
		fv.descendants[id] = total
		return total
	}
	for id := range fv.childrenOf {
		countDesc(id)
	}

	if !enabled || isCollapsed == nil {
		fv.visible = base
		return fv
	}

	fv.visible = make([]domain.Record, 0, len(base))
	fv.collapsed = map[string]bool{}
	for _, t := range base {
		if fv.hasChildren(t.ID) && isCollapsed(t.ID) {
			fv.collapsed[t.ID] = true
		}
		if !fv.hasCollapsedAncestor(t.ID, isCollapsed) {
			fv.visible = append(fv.visible, t)
		}
	}
	return fv
}

func (fv taskFoldView) withToday(day domain.DayTasks) taskFoldView {
	fv.today = day
	return fv
}

func (fv taskFoldView) rootOf(id string) string {
	cur := id
	for {
		pid := fv.parentOf[cur]
		if pid == "" {
			return cur
		}
		cur = pid
	}
}

// withDoneBottom stably partitions visible rows so fully-done root task trees
// sit at the bottom of the list while preserving relative order in both sections.
func (fv taskFoldView) withDoneBottom(base []domain.Record, trees doneTrees) taskFoldView {
	if len(fv.visible) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	doneRoots := fullyDoneRootTrees(base, trees, fv)
	if len(doneRoots) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	active := make([]domain.Record, 0, len(fv.visible))
	done := make([]domain.Record, 0, len(fv.visible))
	doneRootSeen := make(map[string]bool, len(doneRoots))
	for _, t := range fv.visible {
		rootID := fv.rootOf(t.ID)
		if doneRoots[rootID] {
			done = append(done, t)
			doneRootSeen[rootID] = true
		} else {
			active = append(active, t)
		}
	}
	if len(done) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = 0
		return fv
	}
	if len(active) == 0 {
		fv.doneSplitIdx = -1
		fv.doneRootCount = len(doneRootSeen)
		return fv
	}
	fv.visible = append(active, done...)
	fv.doneSplitIdx = len(active)
	fv.doneRootCount = len(doneRootSeen)
	return fv
}

func (fv taskFoldView) hasDoneDivider() bool {
	return fv.doneSplitIdx > 0 && fv.doneSplitIdx < len(fv.visible) && fv.doneRootCount > 0
}
func (fv taskFoldView) doneCount() int { return fv.doneRootCount }
func (fv taskFoldView) isDoneDividerBefore(i int) bool {
	return fv.hasDoneDivider() && i == fv.doneSplitIdx
}
func (fv taskFoldView) isFolded(id string) bool { return fv.collapsed[id] }
func (fv taskFoldView) doneSplitIndex() int {
	if !fv.hasDoneDivider() {
		return -1
	}
	return fv.doneSplitIdx
}

// todayByParent reports whether the task is on Today only because a parent is.
func (fv taskFoldView) todayByParent(id string) bool { return fv.today.Inherited(id) }

// asRoots marks the rows as the root tasks alone, with what a search found under each.
func (fv taskFoldView) asRoots(found map[string]int) taskFoldView {
	fv.flat, fv.found = true, found
	return fv
}

// headedBy marks the row of id as the heading of the list.
func (fv taskFoldView) headedBy(id string) taskFoldView {
	fv.heading = id
	return fv
}

func (fv taskFoldView) onlyRoots() bool       { return fv.flat }
func (fv taskFoldView) isOpened() bool        { return fv.heading != "" }
func (fv taskFoldView) openedID() string      { return fv.heading }
func (fv taskFoldView) isSearched() bool      { return fv.found != nil }
func (fv taskFoldView) foundIn(id string) int { return fv.found[id] }

// isHeading is true for the row that names the opened task.
func (fv taskFoldView) isHeading(id string) bool { return id != "" && fv.heading == id }

// atTop is true for a task that stands at the top level of the list on screen.
func (fv taskFoldView) atTop(id string) bool {
	pid := fv.parentOf[id]
	return pid == "" || pid == fv.heading
}

func (fv taskFoldView) hasTree() bool                 { return fv.hasAnyChildren }
func (fv taskFoldView) rows() []domain.Record         { return fv.visible }
func (fv taskFoldView) parent(id string) string       { return fv.parentOf[id] }
func (fv taskFoldView) hasChildren(id string) bool    { return len(fv.childrenOf[id]) > 0 }
func (fv taskFoldView) descendantCount(id string) int { return fv.descendants[id] }

// foldWidth is the room before the status glyphs for the fold arrows, or for the arrow back that
// the heading of an opened task has even when nothing folds.
func (fv taskFoldView) foldWidth(folding bool) int {
	if folding && fv.hasTree() || fv.isOpened() {
		return 2
	}
	return 0
}

func (fv taskFoldView) hasCollapsedAncestor(id string, isCollapsed func(string) bool) bool {
	cur := fv.parentOf[id]
	for cur != "" {
		if isCollapsed(cur) {
			return true
		}
		cur = fv.parentOf[cur]
	}
	return false
}

func (fv taskFoldView) ancestors(id string) []string {
	var out []string
	cur := fv.parentOf[id]
	for cur != "" {
		out = append(out, cur)
		cur = fv.parentOf[cur]
	}
	return out
}

// visibleAncestor returns id if it is visible, or its highest collapsed ancestor.
func (fv taskFoldView) visibleAncestor(id string, isCollapsed func(string) bool) string {
	if id == "" {
		return ""
	}
	top := id
	cur := fv.parentOf[id]
	for cur != "" {
		if isCollapsed(cur) {
			top = cur
		}
		cur = fv.parentOf[cur]
	}
	return top
}

func (fv taskFoldView) parentIDs(base []domain.Record) []string {
	var out []string
	for _, t := range base {
		if fv.hasChildren(t.ID) && !fv.isHeading(t.ID) {
			out = append(out, t.ID)
		}
	}
	return out
}

func (p *Page) foldingEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_tree_folding", true) && s.Search() == ""
}

func (p *Page) shouldGroupDoneBottom(modalOpen bool, s page.Snapshot) bool {
	if !tasksDoneBottomEnabled(s) {
		return false
	}
	if !p.modal && !modalOpen && !p.todayOnly && p.view == doneViewIndex {
		return false
	}
	return true
}

func (p *Page) collapsedFn(s page.Snapshot) func(string) bool {
	starts := dispatched.StartsFolded(s)
	return func(id string) bool { return p.b.isCollapsedFor(id, starts) }
}

func (p *Page) foldViewFor(base []domain.Record, modalOpen bool, s page.Snapshot) taskFoldView {
	if p.twoScreens(s) {
		fv := p.screenView(base, s)
		if fv.onlyRoots() && p.shouldGroupDoneBottom(false, s) {
			fv = fv.withDoneBottom(fv.rows(), p.forest.of(s).doneTrees())
		}
		return fv
	}
	fv := buildTaskFoldView(base, p.collapsedFn(s), p.foldingEnabled(s)).withToday(p.days.of(s, todayISO(s)))
	if p.shouldGroupDoneBottom(modalOpen, s) {
		fv = fv.withDoneBottom(base, p.forest.of(s).doneTrees())
	}
	return fv
}

func (p *Page) foldView(s page.Snapshot) taskFoldView {
	return p.folded.read(p.outlineStamp(s), func() taskFoldView {
		return p.foldViewFor(p.baseTasks(s), false, s)
	})
}

func (p *Page) expandAncestors(id string, base []domain.Record) {
	if id == "" {
		return
	}
	fv := buildTaskFoldView(base, p.b.isCollapsed, true)
	p.b.expandIDs(fv.ancestors(id))
}

func taskByID(tasks []domain.Record, id string) (domain.Record, bool) {
	for _, t := range tasks {
		if t.ID == id {
			return t, true
		}
	}
	return domain.Record{}, false
}

func foldLabel(t domain.Record) string {
	return cmp.Or(t.StringProp("title"), t.ID)
}

func subtaskWord(n int) string {
	if n == 1 {
		return "subtask"
	}
	return "subtasks"
}

func (p *Page) foldAction(state, taskID string, s page.Snapshot) []page.Effect {
	if effects, done := p.foldOnScreen(state, taskID, s); done {
		return effects
	}
	if !s.Flag("ui.tasks_tree_folding", true) {
		return []page.Effect{page.Status{Text: "Task tree folding is disabled (ui.tasks_tree_folding)"}}
	}
	base := p.baseTasks(s)
	isCollapsed := p.collapsedFn(s)
	fv := buildTaskFoldView(base, isCollapsed, true)
	if p.twoScreens(s) {
		fv = p.foldView(s)
	} else if p.shouldGroupDoneBottom(false, s) {
		fv = fv.withDoneBottom(base, p.forest.of(s).doneTrees())
	}
	cur := domain.Record{}
	if taskID != "" {
		cur, _ = taskByID(base, taskID)
	}
	if cur.ID == "" && len(fv.rows()) > 0 {
		cur = fv.rows()[p.at(len(fv.rows()))]
	}

	switch state {
	case "collapse_all":
		parents := fv.parentIDs(base)
		if len(parents) == 0 {
			return []page.Effect{page.Status{Text: "No task subtrees to collapse"}}
		}
		p.b.collapseAll(parents)
		newVis := p.visible(s)
		if anc := fv.visibleAncestor(cur.ID, p.collapsedFn(s)); anc != "" {
			p.b.selectByID(newVis, anc)
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed all task trees (%d)", len(parents))}}

	case "expand_all":
		n := p.b.expandAll(fv.parentIDs(base), isCollapsed)
		newVis := p.visible(s)
		if cur.ID != "" {
			p.b.selectByID(newVis, cur.ID)
		}
		if n == 0 {
			return []page.Effect{page.Status{Text: "All task trees already expanded"}}
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded all task trees (%d)", n)}}

	case "collapse":
		if cur.ID == "" {
			return nil
		}
		target := cur
		if !fv.hasChildren(cur.ID) || isCollapsed(cur.ID) {
			if pid := fv.parent(cur.ID); pid != "" {
				if parent, ok := taskByID(base, pid); ok {
					target = parent
				}
			} else if fv.hasChildren(cur.ID) {
				return []page.Effect{page.Status{Text: fmt.Sprintf("%s already collapsed", foldLabel(cur))}}
			} else {
				return []page.Effect{page.Status{Text: "No subtasks to collapse"}}
			}
		}
		p.b.setCollapsed(target.ID, true)
		newVis := p.visible(s)
		p.b.selectByID(newVis, target.ID)
		n := fv.descendantCount(target.ID)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", foldLabel(target), n, subtaskWord(n))}}

	case "expand":
		if cur.ID == "" {
			return nil
		}
		if !fv.hasChildren(cur.ID) {
			return []page.Effect{page.Status{Text: "No subtasks to expand"}}
		}
		if !isCollapsed(cur.ID) {
			return []page.Effect{page.Status{Text: fmt.Sprintf("%s already expanded", foldLabel(cur))}}
		}
		p.b.setCollapsed(cur.ID, false)
		newVis := p.visible(s)
		p.b.selectByID(newVis, cur.ID)
		n := fv.descendantCount(cur.ID)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded %s (%d %s)", foldLabel(cur), n, subtaskWord(n))}}

	default: // "toggle"
		if cur.ID == "" {
			return nil
		}
		if fv.hasChildren(cur.ID) {
			collapsed := !isCollapsed(cur.ID)
			p.b.setCollapsed(cur.ID, collapsed)
			newVis := p.visible(s)
			p.b.selectByID(newVis, cur.ID)
			n := fv.descendantCount(cur.ID)
			if collapsed {
				return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", foldLabel(cur), n, subtaskWord(n))}}
			}
			return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded %s (%d %s)", foldLabel(cur), n, subtaskWord(n))}}
		}
		if pid := fv.parent(cur.ID); pid != "" {
			if parent, ok := taskByID(base, pid); ok {
				p.b.setCollapsed(parent.ID, true)
				newVis := p.visible(s)
				p.b.selectByID(newVis, parent.ID)
				n := fv.descendantCount(parent.ID)
				return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed %s (%d %s hidden)", foldLabel(parent), n, subtaskWord(n))}}
			}
		}
		return []page.Effect{page.Status{Text: "No subtasks to fold"}}
	}
}
