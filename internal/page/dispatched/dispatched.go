// Package dispatched provides pure Snapshot projections for dispatched parent tasks,
// their subtasks, child pipeline runs, and child/subtask agent panes across UI pages.
package dispatched

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const collapseSubtasksSetting = "ui.collapse_dispatched_subtasks"

func isTaskDispatched(rec domain.Record, hasDispatch func(string) bool) bool {
	return rec.ID != "" && (strings.TrimSpace(rec.StringProp("dispatchedAt")) != "" || (hasDispatch != nil && hasDispatch(rec.ID)))
}

func dispatchedAncestor(taskID string, tasks map[string]domain.Record, hasDispatch func(string) bool) (string, bool) {
	taskID = strings.TrimSpace(taskID)
	cur, ok := tasks[taskID]
	if taskID == "" || !ok {
		return "", false
	}
	seen, found := map[string]bool{taskID: true}, ""
	for pid := strings.TrimSpace(cur.StringProp("parentId")); pid != "" && !seen[pid]; {
		seen[pid] = true
		parent, exists := tasks[pid]
		if !exists {
			break
		}
		if isTaskDispatched(parent, hasDispatch) {
			found = pid
		}
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	return found, found != ""
}

// Index is an immutable snapshot of tasks and which ones have been dispatched.
type Index struct {
	tasks      map[string]domain.Record
	dispatched map[string]bool
}

// RunGroup describes a non-release accordion bundle of child/subtask runs.
type RunGroup struct {
	ID     string
	Record domain.Record
	Label  string
	Name   string
	Kind   string
	Finds  string
}

// TodayRow is one display row on the Today page after grouping dispatched subtasks.
type TodayRow struct {
	Record        domain.Record
	ParentID      string
	HiddenCount   int
	ExpandedCount int
	IsChild       bool
	IsLastChild   bool
}

// Enabled reports whether ui.collapse_dispatched_subtasks is enabled (defaults to true).
func Enabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	for _, r := range safeRecords(s, "setting") {
		if r.ID == collapseSubtasksSetting {
			if b, ok := r.Props["value"].(bool); ok {
				return b
			}
		}
	}
	return safeFlag(s, collapseSubtasksSetting, true)
}

// Read scans s for tasks and their dispatch status (dispatchedAt, linked run, or linked pane).
func Read(s page.Snapshot) Index {
	idx := Index{
		tasks:      map[string]domain.Record{},
		dispatched: map[string]bool{},
	}
	if s == nil {
		return idx
	}
	for _, t := range safeRecords(s, "task") {
		idx.tasks[t.ID] = t
		if strings.TrimSpace(t.StringProp("dispatchedAt")) != "" {
			idx.dispatched[t.ID] = true
		}
	}
	for _, r := range safeRecords(s, "run") {
		if tid := strings.TrimSpace(r.StringProp("taskId")); tid != "" {
			idx.dispatched[tid] = true
		}
	}
	for _, p := range safeRecords(s, "pane") {
		if tid := strings.TrimSpace(p.StringProp("taskId")); tid != "" {
			idx.dispatched[tid] = true
		}
	}
	for _, p := range safeLivePanes(s) {
		if tid := strings.TrimSpace(p.StringProp("taskId")); tid != "" {
			idx.dispatched[tid] = true
		}
	}
	return idx
}

// StartsFolded says which tasks of the outliner start folded: those with a dispatch time. A task
// that merely has a run or a pane linked to it stays open. It is nil when the setting is off.
func StartsFolded(s page.Snapshot) func(taskID string) bool {
	if !Enabled(s) {
		return nil
	}
	sent := map[string]bool{}
	for _, t := range safeRecords(s, "task") {
		if isTaskDispatched(t, nil) {
			sent[t.ID] = true
		}
	}
	return func(id string) bool { return sent[id] }
}

// IsDispatched reports whether taskID itself has been dispatched.
func (idx Index) IsDispatched(taskID string) bool {
	return idx.dispatched[strings.TrimSpace(taskID)]
}

// Task returns the task record for taskID if present in the snapshot.
func (idx Index) Task(taskID string) (domain.Record, bool) {
	rec, ok := idx.tasks[strings.TrimSpace(taskID)]
	return rec, ok
}

// Ancestor returns the highest dispatched ancestor task ID for taskID (strict descendants only).
func (idx Index) Ancestor(taskID string) (string, bool) {
	return dispatchedAncestor(taskID, idx.tasks, idx.IsDispatched)
}

// IsSubtask reports whether taskID is a strict descendant of a dispatched task.
func (idx Index) IsSubtask(taskID string) bool {
	_, ok := dispatchedAncestor(taskID, idx.tasks, idx.IsDispatched)
	return ok
}

// FoldPrefix returns the accordion chevron prefix for an open/closed bundle row.
func FoldPrefix(open bool) string {
	if open {
		return "▾ "
	}
	return "▸ "
}

// GroupLooseRuns groups loose non-release runs when ui.collapse_dispatched_subtasks is enabled.
func GroupLooseRuns(s page.Snapshot, n int, at func(int) domain.Record) ([]RunGroup, map[string]int) {
	if !Enabled(s) || n == 0 {
		return nil, nil
	}
	loose := make([]domain.Record, n)
	for i := range n {
		loose[i] = at(i)
	}
	return Read(s).RunGroups(loose)
}

// RunGroups groups loose non-release runs (ordered oldest-first) into collapsible bundles
// by dispatched parent task or parent startedByRunId. Returns the ordered groups and a map
// from run ID to its group index. Runs not in runToGroup stay loose.
func (idx Index) RunGroups(loose []domain.Record) ([]RunGroup, map[string]int) {
	if len(loose) == 0 {
		return nil, nil
	}
	byID := make(map[string]domain.Record, len(loose))
	for _, r := range loose {
		byID[r.ID] = r
	}
	topStarter := func(r domain.Record) string {
		cur := r.ID
		seen := map[string]bool{cur: true}
		for {
			parent := strings.TrimSpace(byID[cur].StringProp("startedByRunId"))
			if parent == "" || seen[parent] {
				return cur
			}
			seen[parent] = true
			if _, exists := byID[parent]; !exists {
				return parent
			}
			cur = parent
		}
	}

	taskHasSubRun := map[string]bool{}
	rootHasChild := map[string]bool{}
	for _, r := range loose {
		if anc, ok := idx.Ancestor(r.StringProp("taskId")); ok {
			taskHasSubRun[anc] = true
		}
		if strings.TrimSpace(r.StringProp("startedByRunId")) != "" {
			rootHasChild[topStarter(r)] = true
		}
	}

	keyFor := func(r domain.Record) (id, kind string, rec domain.Record, name string) {
		tid := strings.TrimSpace(r.StringProp("taskId"))
		if anc, ok := idx.Ancestor(tid); ok {
			parent := idx.tasks[anc]
			return "task:" + anc, "Task", parent, cmp.Or(parent.Title(), anc)
		}
		if tid != "" && taskHasSubRun[tid] {
			parent := idx.tasks[tid]
			return "task:" + tid, "Task", parent, cmp.Or(parent.Title(), tid)
		}
		top := topStarter(r)
		if top != "" && (top != r.ID || rootHasChild[r.ID]) {
			rootRec, ok := byID[top]
			if !ok {
				rootRec = r
			}
			return "run-group:" + top, "Pipeline", rootRec, cmp.Or(rootRec.Title(), top)
		}
		return "", "", domain.Record{}, ""
	}

	var groups []RunGroup
	groupIdx := map[string]int{}
	runToGroup := map[string]int{}
	for _, r := range loose {
		gid, kind, rec, name := keyFor(r)
		if gid == "" {
			continue
		}
		gi, ok := groupIdx[gid]
		if !ok {
			gi = len(groups)
			groupIdx[gid] = gi
			groups = append(groups, RunGroup{ID: gid, Record: rec, Name: name, Kind: kind, Finds: name})
		}
		groups[gi].Finds += " " + r.Title()
		runToGroup[r.ID] = gi
	}
	return groups, runToGroup
}

// GroupToday folds subtasks of dispatched parent tasks under their parent row.
func (idx Index) GroupToday(rows []domain.Record, expanded map[string]bool) []TodayRow {
	if len(rows) == 0 {
		return nil
	}
	present := make(map[string]bool, len(rows))
	for _, r := range rows {
		present[r.ID] = true
	}
	childrenOf := map[string][]domain.Record{}
	for _, r := range rows {
		if anc, ok := idx.Ancestor(r.ID); ok {
			childrenOf[anc] = append(childrenOf[anc], r)
		}
	}
	if len(childrenOf) == 0 {
		out := make([]TodayRow, len(rows))
		for i, r := range rows {
			out[i] = TodayRow{Record: r}
		}
		return out
	}

	out := make([]TodayRow, 0, len(rows))
	emitted := map[string]bool{}
	emitParent := func(parent domain.Record, kids []domain.Record) {
		emitted[parent.ID] = true
		if len(kids) == 0 {
			out = append(out, TodayRow{Record: parent})
			return
		}
		if expanded[parent.ID] {
			out = append(out, TodayRow{Record: parent, ExpandedCount: len(kids)})
			for i, k := range kids {
				out = append(out, TodayRow{Record: k, ParentID: parent.ID, IsChild: true, IsLastChild: i == len(kids)-1})
			}
			return
		}
		out = append(out, TodayRow{Record: parent, HiddenCount: len(kids)})
	}

	for _, r := range rows {
		if anc, ok := idx.Ancestor(r.ID); ok {
			if present[anc] || emitted[anc] {
				continue
			}
			if parent, ok := idx.tasks[anc]; ok {
				emitParent(parent, childrenOf[anc])
			} else {
				out = append(out, TodayRow{Record: r})
			}
			continue
		}
		if emitted[r.ID] {
			continue
		}
		emitParent(r, childrenOf[r.ID])
	}
	return out
}

// FormatTodayText decorates a Today row's title or body with accordion or child-tree markers.
func FormatTodayText(text string, row TodayRow) string {
	switch {
	case row.HiddenCount == 1:
		return "▸ " + text + " (1 subtask)"
	case row.HiddenCount > 1:
		return "▸ " + text + " (" + itoa(row.HiddenCount) + " subtasks)"
	case row.ExpandedCount > 0:
		return "▾ " + text
	case row.IsChild && row.IsLastChild:
		return "  └─ " + text
	case row.IsChild:
		return "  ├─ " + text
	default:
		return text
	}
}

// ProjectToday builds Today display rows and flat task slice, folding dispatched subtasks when enabled.
func ProjectToday(s page.Snapshot, raw []domain.Record, expanded map[string]bool) ([]TodayRow, []domain.Record) {
	var rows []TodayRow
	if Enabled(s) {
		rows = Read(s).GroupToday(raw, expanded)
	} else {
		rows = make([]TodayRow, len(raw))
		for i, tk := range raw {
			rows[i] = TodayRow{Record: tk}
		}
	}
	tasks := make([]domain.Record, len(rows))
	for i, r := range rows {
		tasks[i] = r.Record
	}
	return rows, tasks
}

// ApplyTodayFold updates expanded state for a fold command ("toggle:id", "expand_all:", etc.).
// It returns the parent that takes the focus when the focused row folds away with its group.
func ApplyTodayFold(arg string, curIdx int, hasCur bool, rows []TodayRow, set func(id string, on bool), toggle func(id string)) (focus string) {
	parent := ""
	if hasCur && curIdx >= 0 && curIdx < len(rows) {
		parent = rows[curIdx].ParentID
	}
	state, targetID, _ := strings.Cut(arg, ":")
	if state == "expand_all" || state == "collapse_all" {
		on := state == "expand_all"
		for _, r := range rows {
			if r.HiddenCount > 0 || r.ExpandedCount > 0 {
				set(r.Record.ID, on)
			}
		}
		if on {
			return ""
		}
		return parent
	}
	if targetID == "" && hasCur && curIdx >= 0 && curIdx < len(rows) {
		targetID = cmp.Or(parent, rows[curIdx].Record.ID)
	}
	if targetID == "" {
		return ""
	}
	switch state {
	case "expand":
		set(targetID, true)
		return ""
	case "collapse":
		set(targetID, false)
	default:
		toggle(targetID) // a listed subtask means that its group was open
	}
	if targetID != parent {
		return ""
	}
	return parent
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// CollapseAgentSlots merges the panes of dispatched work, found by parentId or by their subtask,
// into the slot of their parent pane. The parent stays active unless another one is pinned, and a
// slot of a pipeline run keeps its active stage. Child panes without dispatched work stay alone.
func (idx Index) CollapseAgentSlots(slots []domain.PipelineSlotGroup, pinned map[string]string) []domain.PipelineSlotGroup {
	if len(slots) < 2 {
		return slots
	}
	paneSlot := make(map[string]int, len(slots))
	paneByID := make(map[string]domain.Record, len(slots))
	taskSlot := map[string]int{}
	for si, sl := range slots {
		for _, p := range sl.Panes {
			paneSlot[p.ID] = si
			paneByID[p.ID] = p
		}
		prim := sl.Primary()
		if tid := strings.TrimSpace(prim.StringProp("taskId")); tid != "" && !idx.IsSubtask(tid) {
			if _, exists := taskSlot[tid]; !exists {
				taskSlot[tid] = si
			}
		}
	}

	targetOf := make([]int, len(slots))
	for i := range targetOf {
		targetOf[i] = -1
	}
	for si, sl := range slots {
		prim := sl.Primary()
		// 1. Walk parentId up to the highest listed ancestor pane in a different slot that shares dispatched work.
		target, ofSubtask := -1, idx.IsSubtask(prim.StringProp("taskId"))
		seen := map[string]bool{prim.ID: true}
		cur := strings.TrimSpace(prim.StringProp("parentId"))
		for hops := 0; cur != "" && !seen[cur] && hops < 8; hops++ {
			seen[cur] = true
			pRec, ok := paneByID[cur]
			if !ok {
				break
			}
			ancTask := pRec.StringProp("taskId")
			if psi := paneSlot[cur]; psi != si && (ofSubtask || idx.IsDispatched(ancTask) || idx.IsSubtask(ancTask)) {
				target = psi
			}
			cur = strings.TrimSpace(pRec.StringProp("parentId"))
		}
		// 2. Fallback: dispatched subtask pane whose parent task already has a slot.
		if target < 0 {
			if anc, ok := idx.Ancestor(prim.StringProp("taskId")); ok {
				if tsi, exists := taskSlot[anc]; exists && tsi != si {
					target = tsi
				}
			}
		}
		targetOf[si] = target
	}

	// Flatten chains (child -> mid -> root) safely with cycle guard.
	rootTarget := func(si int) int {
		cur := targetOf[si]
		seen := map[int]bool{si: true}
		for cur >= 0 && !seen[cur] {
			seen[cur] = true
			if targetOf[cur] < 0 {
				return cur
			}
			cur = targetOf[cur]
		}
		return -1
	}

	out := slices.Clone(slots)
	absorbed := make([]bool, len(slots))
	changed := make([]bool, len(slots))
	for si := range slots {
		rt := rootTarget(si)
		if rt < 0 || rt == si {
			continue
		}
		out[rt].Panes = append(out[rt].Panes, slots[si].Panes...)
		absorbed[si] = true
		changed[rt] = true
	}

	var result []domain.PipelineSlotGroup
	for si, sl := range out {
		if absorbed[si] {
			continue
		}
		if changed[si] {
			sl.RunID = cmp.Or(sl.RunID, sl.Key)
			if !sl.IsPipeline {
				sl.IsPipeline, sl.ActiveIndex = true, 0
			}
			if pin := pinned[sl.RunID]; pin != "" {
				if sel, ok := sl.SelectPane(pin); ok {
					sl = sel
				}
			}
		}
		result = append(result, sl)
	}
	return result
}

func safeRecords(s page.Snapshot, kind string) (out []domain.Record) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	for r := range s.Records(kind) {
		out = append(out, r)
	}
	return out
}

func safeLivePanes(s page.Snapshot) (out []domain.Record) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	for r := range s.LivePanes() {
		out = append(out, r)
	}
	return out
}

func safeFlag(s page.Snapshot, id string, fallback bool) (out bool) {
	out = fallback
	defer func() {
		if recover() != nil {
			out = fallback
		}
	}()
	return s.Flag(id, fallback)
}
