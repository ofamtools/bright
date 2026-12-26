package domain

import "slices"

// LaneArchivePolicy configures whether cancelled nodes may sit inside an otherwise-merged tree.
type LaneArchivePolicy struct {
	AllowCancelled bool
}

// StrictMergedPolicy requires EVERY node in the tree (root + all descendants) to be `merged`.
func StrictMergedPolicy() LaneArchivePolicy { return LaneArchivePolicy{AllowCancelled: false} }

// LaneTree is an encapsulated, immutable unit representing one root lane and its full
// descendant subtree. Construct once from LaneForest; query any derived answer in any order.
type LaneTree struct {
	root     Record
	nodes    []Record            // root + all descendants in deterministic pre-order
	children map[string][]Record // parentID -> direct children within this subtree
}

func buildLaneTree(root Record, srcChildren map[string][]Record) LaneTree {
	var nodes []Record
	children := make(map[string][]Record)
	var walk func(Record)
	walk = func(n Record) {
		nodes = append(nodes, n)
		if kids := srcChildren[n.ID]; len(kids) > 0 {
			children[n.ID] = slices.Clone(kids)
			for _, ch := range kids {
				walk(ch)
			}
		}
	}
	walk(root)
	return LaneTree{root: root, nodes: nodes, children: children}
}

// Root returns the root lane record of this tree.
func (t LaneTree) Root() Record { return t.root }

// Nodes returns the root and all descendants in deterministic pre-order.
func (t LaneTree) Nodes() []Record { return slices.Clone(t.nodes) }

// Descendants returns all nodes below the root in deterministic pre-order.
func (t LaneTree) Descendants() []Record {
	if len(t.nodes) <= 1 {
		return nil
	}
	return slices.Clone(t.nodes[1:])
}

// Leaves returns actionable leaf work units (root itself when childless, else all leaf descendants).
func (t LaneTree) Leaves() []Record {
	if len(t.nodes) == 0 {
		return nil
	}
	if len(t.children[t.root.ID]) == 0 {
		return []Record{t.root}
	}
	var out []Record
	for _, n := range t.nodes[1:] {
		if len(t.children[n.ID]) == 0 {
			out = append(out, n)
		}
	}
	return out
}

// SubtreeOf returns a LaneTree rooted at any node inside this tree.
func (t LaneTree) SubtreeOf(id string) (LaneTree, bool) {
	if id == "" {
		return LaneTree{}, false
	}
	for _, n := range t.nodes {
		if n.ID == id {
			return buildLaneTree(n, t.children), true
		}
	}
	return LaneTree{}, false
}

// WorkDoneNodes returns the leaf nodes whose implementation work is done or merged.
func (t LaneTree) WorkDoneNodes() []Record {
	var out []Record
	for _, n := range t.Leaves() {
		if LaneStateOf(n).WorkDone() {
			out = append(out, n)
		}
	}
	return out
}

// MergedNodes returns the leaf nodes that have landed in the target branch.
func (t LaneTree) MergedNodes() []Record {
	var out []Record
	for _, n := range t.Leaves() {
		if LaneStateOf(n).Merged() {
			out = append(out, n)
		}
	}
	return out
}

// UnmergedNodes returns every node (root OR descendant) that does NOT yet satisfy policy.
func (t LaneTree) UnmergedNodes(policy LaneArchivePolicy) []Record {
	var blockers []Record
	for _, n := range t.nodes {
		if !LaneStateOf(n).ArchiveSatisfied(policy.AllowCancelled) {
			blockers = append(blockers, n)
		}
	}
	return blockers
}

// TotalCount returns the number of actionable leaf work units in the tree.
func (t LaneTree) TotalCount() int { return len(t.Leaves()) }

// WorkDoneCount returns how many leaf work units are done or merged.
func (t LaneTree) WorkDoneCount() int { return len(t.WorkDoneNodes()) }

// MergedCount returns how many leaf work units are merged.
func (t LaneTree) MergedCount() int { return len(t.MergedNodes()) }

// AllWorkDone reports whether every leaf work unit has finished implementation work.
func (t LaneTree) AllWorkDone() bool {
	return t.TotalCount() > 0 && t.WorkDoneCount() == t.TotalCount()
}

// AllMerged reports whether every node in the tree (root + all descendants) is merged.
func (t LaneTree) AllMerged() bool {
	return len(t.nodes) > 0 && len(t.UnmergedNodes(StrictMergedPolicy())) == 0
}

// HasPartialMerge reports whether at least one node is merged while other nodes are not.
// Partial merges never mutate or inherit `merged` onto the parent lane.
func (t LaneTree) HasPartialMerge() bool {
	merged := 0
	for _, n := range t.nodes {
		if LaneStateOf(n).Merged() {
			merged++
		}
	}
	return merged > 0 && merged < len(t.nodes)
}

// HasRunning reports whether any node in the tree is actively running.
func (t LaneTree) HasRunning() bool {
	for _, n := range t.nodes {
		if LaneStateOf(n).Running() {
			return true
		}
	}
	return false
}

// EffectiveRank computes the tree's display urgency across root AND descendants,
// bubbling running or attention-needing children above planned roots.
func (t LaneTree) EffectiveRank() int {
	if len(t.nodes) == 0 {
		return ParseLaneState("").Rank()
	}
	best := LaneStateOf(t.root).Rank()
	for _, n := range t.nodes[1:] {
		if r := LaneStateOf(n).Rank(); r < best {
			best = r
		}
	}
	return best
}

// Archivable reports whether every node satisfies policy AND at least one node is merged
// (preventing archival of an all-cancelled tree with zero merged work when AllowCancelled=true).
func (t LaneTree) Archivable(policy LaneArchivePolicy) bool {
	if len(t.nodes) == 0 || len(t.UnmergedNodes(policy)) > 0 {
		return false
	}
	for _, n := range t.nodes {
		if LaneStateOf(n).Merged() {
			return true
		}
	}
	return false
}
