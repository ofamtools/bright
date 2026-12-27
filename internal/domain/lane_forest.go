package domain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// StepLog is one recorded stage on a pipeline run.
type StepLog struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	PaneID string `json:"paneId"`
}

// ParseStepLogs reads a record's stepLogs list.
func ParseStepLogs(rec Record) []StepLog {
	raw, ok := rec.Props["stepLogs"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepLog
	_ = json.Unmarshal(b, &out)
	return out
}

// LaneStatus is the status of a lane or run record.
func LaneStatus(r Record) string {
	return cmp.Or(r.StringProp("laneStatus"), r.StringProp("status"))
}

// LaneForest is the canonical, immutable lane hierarchy ordered in fixed (CreatedAt, ID)
// trees, with missing parents promoted to roots and any parent cycle broken at its earliest lane.
// Every lane tree, rollup, wave/feature inheritance, tag filter, and grouping query derives from it.
type LaneForest struct {
	roots    []Record
	byID     map[string]Record
	parentOf map[string]string
	children map[string][]Record
	tree     map[string][]Record // root ID -> root and all descendants in pre-order
	rootOf   map[string]string   // lane ID -> root ID
	topSub   map[string]string   // lane ID -> direct child ID under its root ("" for root)
	depthOf  map[string]int      // lane ID -> depth from its root (0 for root)
	ordered  []Record
}

// BuildLaneForest builds the fixed lane tree ordering shared by the Tasks page, trees, and views.
func BuildLaneForest(lanes []Record) LaneForest {
	f := LaneForest{
		byID:     map[string]Record{},
		parentOf: map[string]string{},
		children: map[string][]Record{},
		tree:     map[string][]Record{},
		rootOf:   map[string]string{},
		topSub:   map[string]string{},
		depthOf:  map[string]int{},
	}
	if len(lanes) == 0 {
		return f
	}
	sorted := slices.Clone(lanes)
	slices.SortStableFunc(sorted, func(a, b Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	orderIdx := make(map[string]int, len(sorted))
	for i, l := range sorted {
		orderIdx[l.ID] = i
		f.byID[l.ID] = l
	}
	for _, l := range sorted {
		if pid := strings.TrimSpace(l.StringProp("parentId")); pid != "" {
			if _, ok := orderIdx[pid]; ok {
				f.parentOf[l.ID] = pid
			}
		}
	}
	// Break parent cycles by detaching the earliest lane on each cycle.
	state := make(map[string]uint8, len(sorted))
	for _, l := range sorted {
		if state[l.ID] != 0 {
			continue
		}
		var path []string
		pos := map[string]int{}
		cur := l.ID
		for cur != "" && state[cur] == 0 {
			pos[cur] = len(path)
			path = append(path, cur)
			state[cur] = 1
			cur = f.parentOf[cur]
		}
		if cur != "" && state[cur] == 1 {
			best := cur
			for _, id := range path[pos[cur]:] {
				if orderIdx[id] < orderIdx[best] {
					best = id
				}
			}
			delete(f.parentOf, best)
		}
		for _, id := range path {
			state[id] = 2
		}
	}
	for _, l := range sorted {
		if pid := f.parentOf[l.ID]; pid != "" {
			f.children[pid] = append(f.children[pid], l)
		} else {
			f.roots = append(f.roots, l)
		}
	}
	f.ordered = make([]Record, 0, len(sorted))
	for _, r := range f.roots {
		var walk func(Record, string, int)
		walk = func(l Record, subID string, depth int) {
			f.tree[r.ID] = append(f.tree[r.ID], l)
			f.ordered = append(f.ordered, l)
			f.rootOf[l.ID] = r.ID
			f.topSub[l.ID] = subID
			f.depthOf[l.ID] = depth
			for _, ch := range f.children[l.ID] {
				nextSub := subID
				if nextSub == "" {
					nextSub = ch.ID
				}
				walk(ch, nextSub, depth+1)
			}
		}
		walk(r, "", 0)
	}
	return f
}

func (f LaneForest) Roots() []Record                 { return f.roots }
func (f LaneForest) Record(id string) (Record, bool) { r, ok := f.byID[id]; return r, ok }
func (f LaneForest) ParentOf(id string) string       { return f.parentOf[id] }
func (f LaneForest) Children(id string) []Record     { return f.children[id] }
func (f LaneForest) Tree(rootID string) []Record     { return f.tree[rootID] }
func (f LaneForest) RootOf(id string) string         { return f.rootOf[id] }
func (f LaneForest) TopSub(id string) string         { return f.topSub[id] }
func (f LaneForest) DepthOf(id string) int           { return f.depthOf[id] }
func (f LaneForest) Ordered() []Record               { return f.ordered }

// Subtree returns id and all of its descendants in deterministic pre-order.
func (f LaneForest) Subtree(id string) []Record {
	if f.rootOf[id] == id {
		return slices.Clone(f.tree[id])
	}
	root, ok := f.byID[id]
	if !ok {
		return nil
	}
	var out []Record
	var walk func(Record)
	walk = func(n Record) {
		out = append(out, n)
		for _, ch := range f.children[n.ID] {
			walk(ch)
		}
	}
	walk(root)
	return out
}

// Descendants returns all descendants below id in deterministic pre-order.
func (f LaneForest) Descendants(id string) []Record {
	sub := f.Subtree(id)
	if len(sub) <= 1 {
		return nil
	}
	return sub[1:]
}

// Ancestors returns the cycle-free parent chain of id (parent first, up to root).
func (f LaneForest) Ancestors(id string) []Record {
	var out []Record
	for pid := f.parentOf[id]; pid != ""; pid = f.parentOf[pid] {
		if parent, ok := f.byID[pid]; ok {
			out = append(out, parent)
		}
	}
	return out
}

// HasRunning reports whether any lane in the forest is currently running.
func (f LaneForest) HasRunning() bool {
	return slices.ContainsFunc(f.ordered, func(r Record) bool { return LaneStateOf(r).Running() })
}

// Trees builds an immutable LaneTree view for every root lane in deterministic order.
func (f LaneForest) Trees() []LaneTree {
	out := make([]LaneTree, 0, len(f.roots))
	for _, root := range f.roots {
		out = append(out, LaneTree{forest: f, root: root, nodes: f.tree[root.ID]})
	}
	return out
}

// TreeFor returns the root LaneTree containing laneID (whether laneID is a root or descendant).
func (f LaneForest) TreeFor(laneID string) (LaneTree, bool) {
	rootID := f.rootOf[laneID]
	nodes := f.tree[rootID]
	if rootID == "" || len(nodes) == 0 {
		return LaneTree{}, false
	}
	return LaneTree{forest: f, root: nodes[0], nodes: nodes}, true
}

// ArchivableTrees returns every root LaneTree that satisfies policy.
func (f LaneForest) ArchivableTrees(policy LaneArchivePolicy) []LaneTree {
	var out []LaneTree
	for _, t := range f.Trees() {
		if t.Archivable(policy) {
			out = append(out, t)
		}
	}
	return out
}

// PostOrder returns the subtree rooted at id in bottom-up post-order (deepest leaves
// first, working up to id last). Works for both root lanes and intermediate parents.
func (f LaneForest) PostOrder(id string) []Record {
	root, ok := f.byID[id]
	if !ok {
		return nil
	}
	var out []Record
	var walk func(Record)
	walk = func(n Record) {
		for _, ch := range f.children[n.ID] {
			walk(ch)
		}
		out = append(out, n)
	}
	walk(root)
	return out
}

// WaveOf resolves a lane's Wave parent from itself or its nearest ancestor in the forest.
func (f LaneForest) WaveOf(id string) string {
	return firstInLaneChain(f, id, func(r Record) (string, bool) { w := directLaneWave(r); return w, w != "" })
}

// FeaturesOf resolves a lane's Feature tags from itself or its nearest ancestor in the forest.
func (f LaneForest) FeaturesOf(id string) []string {
	return firstInLaneChain(f, id, func(r Record) ([]string, bool) { feats := directLaneFeatures(r); return feats, len(feats) > 0 })
}

func firstInLaneChain[T any](f LaneForest, id string, extract func(Record) (T, bool)) T {
	if rec, ok := f.Record(id); ok {
		if v, found := extract(rec); found {
			return v
		}
		for _, anc := range f.Ancestors(id) {
			if v, found := extract(anc); found {
				return v
			}
		}
	}
	var zero T
	return zero
}

// LaneItem is one lane (or run/step) in fixed LaneForest order, annotated for one owner record.
type LaneItem struct {
	Record Record
	Own    bool
	Root   string
	Depth  int
}

// LaneGroup is one touched root lane tree (or run) for an owner record.
type LaneGroup struct {
	Root  string
	Items []LaneItem
}

// LaneIndex holds pre-computed LaneGroups keyed by owner record ID so binding many tasks
// never rescans the forest.
type LaneIndex struct {
	byOwner map[string][]LaneGroup
}

// BuildLaneIndex indexes touched lane trees and runs by owner record ID in one pass.
func BuildLaneIndex(forest LaneForest, runs []Record, linked func(Record) []string) LaneIndex {
	byOwner := map[string][]LaneGroup{}
	for _, r := range forest.Roots() {
		type touch struct {
			allOwn            bool
			ownSub, ownDirect map[string]bool
		}
		touched := map[string]*touch{}
		tree := forest.Tree(r.ID)
		for _, l := range tree {
			sub := forest.TopSub(l.ID)
			for _, id := range linked(l) {
				if id == "" {
					continue
				}
				t := touched[id]
				if t == nil {
					t = &touch{}
					touched[id] = t
				}
				if sub == "" {
					t.allOwn = true
				} else {
					if t.ownSub == nil {
						t.ownSub, t.ownDirect = map[string]bool{}, map[string]bool{}
					}
					t.ownSub[sub], t.ownDirect[l.ID] = true, true
				}
			}
		}
		for tid, t := range touched {
			items := make([]LaneItem, 0, len(tree))
			for _, l := range tree {
				depth := forest.DepthOf(l.ID)
				own := t.allOwn || (depth == 1 && t.ownSub[l.ID]) || (depth >= 2 && t.ownDirect[l.ID])
				items = append(items, LaneItem{Record: l, Own: own, Root: r.ID, Depth: depth})
			}
			byOwner[tid] = append(byOwner[tid], LaneGroup{Root: r.ID, Items: items})
		}
	}
	sortedRuns := slices.Clone(runs)
	slices.SortStableFunc(sortedRuns, func(a, b Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range sortedRuns {
		steps := ParseStepLogs(r)
		items := make([]LaneItem, 0, 1+len(steps))
		items = append(items, LaneItem{Record: r, Own: true, Root: r.ID, Depth: 0})
		for i, st := range steps {
			items = append(items, LaneItem{
				Record: Record{Kind: "step", ID: fmt.Sprintf("%s#%d", r.ID, i), Props: map[string]any{"title": st.Name, "status": st.Status}},
				Own:    true, Root: r.ID, Depth: 1,
			})
		}
		seen := map[string]bool{}
		for _, id := range linked(r) {
			if id != "" && !seen[id] {
				seen[id] = true
				byOwner[id] = append(byOwner[id], LaneGroup{Root: r.ID, Items: items})
			}
		}
	}
	return LaneIndex{byOwner: byOwner}
}

// Groups returns the lane and run groups touching ownerID, in fixed order.
func (x LaneIndex) Groups(ownerID string) []LaneGroup { return x.byOwner[ownerID] }
