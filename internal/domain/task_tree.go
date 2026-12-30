package domain

import (
	"cmp"
	"slices"
	"strings"
)

// ScopeIncludesSubtasksSetting controls whether subtasks of a task matching an
// active scope automatically inherit membership in that scope (mirroring Today).
const ScopeIncludesSubtasksSetting = "ui.scope_includes_subtasks"

// TaskTreeIndex is an in-memory, cycle-safe, orphan-normalized pre-order index
// of a task tree built by collecting root nodes and recursively walking children
// with one canonical sibling comparator (explicit list rank, then CreatedAt ASC,
// then ID ASC). All fields stay private for strict encapsulation.
type TaskTreeIndex struct {
	records  []Record
	index    map[string]int
	parent   map[string]string
	depth    map[string]int
	children map[string][]string
	roots    []string
}

// ChecklistItemOrder extracts the explicit task ID ordering stored on a checklist record.
func ChecklistItemOrder(cl Record) []string {
	if cl.Props == nil {
		return nil
	}
	raw := Strings(cl.Props["itemOrder"])
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// TaskOrderRanks builds an in-memory rank lookup from all checklists' itemOrder lists.
// Tasks within the same checklist are compared only against siblings in that checklist.
func TaskOrderRanks(checklists []Record) map[string]int {
	if len(checklists) == 0 {
		return nil
	}
	ranks := map[string]int{}
	for _, cl := range checklists {
		for i, id := range ChecklistItemOrder(cl) {
			if _, exists := ranks[id]; !exists {
				ranks[id] = i
			}
		}
	}
	if len(ranks) == 0 {
		return nil
	}
	return ranks
}

// BuildTaskTree constructs a fresh in-memory TaskTreeIndex from tasks using
// optional container ranks (from TaskOrderRanks). Orphaned tasks (whose parentId
// is absent from tasks) are normalized to root nodes, and cycles are broken.
func BuildTaskTree(tasks []Record, ranks map[string]int) TaskTreeIndex {
	return buildTaskTreeWithOverride(tasks, ranks, "", nil)
}

func buildTaskTreeWithOverride(tasks []Record, ranks map[string]int, overrideParent string, overrideOrder []string) TaskTreeIndex {
	idx := TaskTreeIndex{
		index:    make(map[string]int, len(tasks)),
		parent:   make(map[string]string, len(tasks)),
		depth:    make(map[string]int, len(tasks)),
		children: map[string][]string{},
	}
	if len(tasks) == 0 {
		return idx
	}

	byID := make(map[string]Record, len(tasks))
	unique := make([]Record, 0, len(tasks))
	for _, t := range tasks {
		if t.ID == "" {
			continue
		}
		if _, seen := byID[t.ID]; seen {
			continue
		}
		byID[t.ID] = t
		unique = append(unique, t)
	}

	for _, t := range unique {
		pid := strings.TrimSpace(t.StringProp("parentId"))
		if pid == "" || pid == t.ID {
			continue
		}
		if _, ok := byID[pid]; ok {
			idx.parent[t.ID] = pid
		}
	}

	// Break any parent cycles before grouping children.
	walkMark := make(map[string]int, len(unique))
	for i, t := range unique {
		cur := t.ID
		for cur != "" && walkMark[cur] == 0 {
			walkMark[cur] = i + 1
			cur = idx.parent[cur]
		}
		if cur != "" && walkMark[cur] == i+1 {
			delete(idx.parent, cur)
		}
	}

	var rootRecs []Record
	kidRecs := map[string][]Record{}
	for _, t := range unique {
		if pid := idx.parent[t.ID]; pid != "" {
			kidRecs[pid] = append(kidRecs[pid], t)
		} else {
			rootRecs = append(rootRecs, t)
		}
	}

	var overrideRanks map[string]int
	if len(overrideOrder) > 0 {
		overrideRanks = make(map[string]int, len(overrideOrder))
		for i, id := range overrideOrder {
			if _, exists := overrideRanks[id]; !exists {
				overrideRanks[id] = i
			}
		}
	}
	sortGroup := func(parentKey string, group []Record) {
		groupRanks := ranks
		if overrideRanks != nil && parentKey == overrideParent {
			groupRanks = overrideRanks
		}
		slices.SortStableFunc(group, func(a, b Record) int {
			return compareTaskSiblings(a, b, groupRanks)
		})
	}

	sortGroup("", rootRecs)
	idx.roots = make([]string, len(rootRecs))
	for i, r := range rootRecs {
		idx.roots[i] = r.ID
	}

	idx.records = make([]Record, 0, len(unique))
	var walk func(rec Record, d int)
	walk = func(rec Record, d int) {
		idx.index[rec.ID] = len(idx.records)
		idx.depth[rec.ID] = d
		idx.records = append(idx.records, rec)
		kids := kidRecs[rec.ID]
		if len(kids) == 0 {
			return
		}
		sortGroup(rec.ID, kids)
		kidIDs := make([]string, len(kids))
		for i, k := range kids {
			kidIDs[i] = k.ID
		}
		idx.children[rec.ID] = kidIDs
		for _, k := range kids {
			walk(k, d+1)
		}
	}
	for _, r := range rootRecs {
		walk(r, 0)
	}
	return idx
}

func compareTaskSiblings(a, b Record, ranks map[string]int) int {
	if len(ranks) > 0 {
		ra, oka := ranks[a.ID]
		rb, okb := ranks[b.ID]
		if oka != okb {
			if oka {
				return -1
			}
			return 1
		}
		if oka && ra != rb {
			return cmp.Compare(ra, rb)
		}
	}
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// Records returns all indexed tasks in canonical visual pre-order.
func (x TaskTreeIndex) Records() []Record { return x.records }

// Len returns the number of tasks in the index.
func (x TaskTreeIndex) Len() int { return len(x.records) }

// IndexOf returns the 0-based visual index of id, or -1 if absent.
func (x TaskTreeIndex) IndexOf(id string) int {
	if i, ok := x.index[id]; ok {
		return i
	}
	return -1
}

// RecordAt returns the task at visual index i.
func (x TaskTreeIndex) RecordAt(i int) (Record, bool) {
	if i < 0 || i >= len(x.records) {
		return Record{}, false
	}
	return x.records[i], true
}

// Above returns the task visually immediately above id.
func (x TaskTreeIndex) Above(id string) (Record, bool) {
	i := x.IndexOf(id)
	if i <= 0 {
		return Record{}, false
	}
	return x.records[i-1], true
}

// Below returns the task visually immediately below id.
func (x TaskTreeIndex) Below(id string) (Record, bool) {
	i := x.IndexOf(id)
	if i < 0 || i+1 >= len(x.records) {
		return Record{}, false
	}
	return x.records[i+1], true
}

// Parent returns the normalized parent ID of id ("" for roots and orphans).
func (x TaskTreeIndex) Parent(id string) string { return x.parent[id] }

// Depth returns the 0-based tree depth of id derived strictly from ancestry.
func (x TaskTreeIndex) Depth(id string) int { return x.depth[id] }

// Siblings returns the ordered direct children of parentID (or root tasks when parentID == "").
func (x TaskTreeIndex) Siblings(parentID string) []Record {
	ids := x.roots
	if parentID != "" {
		ids = x.children[parentID]
	}
	out := make([]Record, 0, len(ids))
	for _, id := range ids {
		if i, ok := x.index[id]; ok {
			out = append(out, x.records[i])
		}
	}
	return out
}

// Subtree returns rootID followed by all of its descendants in canonical pre-order.
func (x TaskTreeIndex) Subtree(rootID string) []Record {
	start, ok := x.index[rootID]
	if !ok {
		return nil
	}
	baseDepth := x.depth[rootID]
	out := []Record{x.records[start]}
	for i := start + 1; i < len(x.records); i++ {
		if x.depth[x.records[i].ID] <= baseDepth {
			break
		}
		out = append(out, x.records[i])
	}
	return out
}

// ApplyTaskSiblingOrder computes the updated flat DFS pre-order ID slice for a
// checklist after reordering or inserting siblings under parentID. Every other
// parent preserves its existing canonical order, and deleted/archived IDs drop out.
func ApplyTaskSiblingOrder(listTasks []Record, existingOrder []string, parentID string, orderedSiblings []Record) []string {
	parentID = strings.TrimSpace(parentID)
	overrideIDs := make([]string, 0, len(orderedSiblings))
	sibByID := make(map[string]Record, len(orderedSiblings))
	for _, s := range orderedSiblings {
		if s.ID == "" {
			continue
		}
		if _, seen := sibByID[s.ID]; seen {
			continue
		}
		cp := s.Clone()
		if cp.Props == nil {
			cp.Props = map[string]any{}
		}
		cp.Props["parentId"] = parentID
		sibByID[s.ID] = cp
		overrideIDs = append(overrideIDs, s.ID)
	}

	merged := make([]Record, 0, len(listTasks)+len(orderedSiblings))
	seen := make(map[string]bool, len(listTasks)+len(orderedSiblings))
	for _, t := range listTasks {
		if t.ID == "" || t.BoolProp("archived") {
			continue
		}
		if updated, ok := sibByID[t.ID]; ok {
			merged = append(merged, updated)
		} else {
			merged = append(merged, t)
		}
		seen[t.ID] = true
	}
	for _, id := range overrideIDs {
		if !seen[id] {
			merged = append(merged, sibByID[id])
			seen[id] = true
		}
	}

	var existingRanks map[string]int
	if len(existingOrder) > 0 {
		existingRanks = make(map[string]int, len(existingOrder))
		for i, id := range existingOrder {
			if _, exists := existingRanks[id]; !exists {
				existingRanks[id] = i
			}
		}
	}
	tree := buildTaskTreeWithOverride(merged, existingRanks, parentID, overrideIDs)
	out := make([]string, len(tree.records))
	for i, r := range tree.records {
		out[i] = r.ID
	}
	return out
}

// TaskSubtreePostOrder returns the active subtree rooted at rootID in cycle-safe
// bottom-up post-order (deepest subtasks first, rootID last). It follows both
// `parentId` properties and any optional extraChildren edges (e.g. `child_of`).
// Returns nil if rootID is not present in tasks.
func TaskSubtreePostOrder(tasks []Record, rootID string, extraChildren map[string][]string) []Record {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" || len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]Record, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	if _, ok := byID[rootID]; !ok {
		return nil
	}

	children := make(map[string][]string, len(tasks))
	seenEdge := make(map[string]map[string]bool)
	addChild := func(pid, cid string) {
		if pid == "" || cid == "" || pid == cid {
			return
		}
		if _, ok := byID[pid]; !ok {
			return
		}
		if _, ok := byID[cid]; !ok {
			return
		}
		if seenEdge[pid] == nil {
			seenEdge[pid] = map[string]bool{}
		}
		if !seenEdge[pid][cid] {
			seenEdge[pid][cid] = true
			children[pid] = append(children[pid], cid)
		}
	}
	for _, t := range tasks {
		if pid := strings.TrimSpace(t.StringProp("parentId")); pid != "" {
			addChild(pid, t.ID)
		}
	}
	for pid, kids := range extraChildren {
		for _, cid := range kids {
			addChild(strings.TrimSpace(pid), strings.TrimSpace(cid))
		}
	}

	visited := map[string]bool{}
	var out []Record
	var walk func(id string)
	walk = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		for _, cid := range children[id] {
			walk(cid)
		}
		if rec, ok := byID[id]; ok {
			out = append(out, rec)
		}
	}
	walk(rootID)
	return out
}

// TaskDescendantSet returns the set of all recursive descendant task IDs under
// rootID (excluding rootID itself). Cycle-safe.
func TaskDescendantSet(tasks []Record, rootID string) map[string]bool {
	post := TaskSubtreePostOrder(tasks, rootID, nil)
	out := make(map[string]bool, max(0, len(post)-1))
	for _, t := range post {
		if t.ID != rootID {
			out[t.ID] = true
		}
	}
	return out
}
