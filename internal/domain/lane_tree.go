package domain

import "slices"

// LaneArchivePolicy configures whether cancelled nodes may sit inside an otherwise-merged tree.
type LaneArchivePolicy struct {
	AllowCancelled bool
}

// StrictMergedPolicy requires EVERY node in the tree (root + all descendants) to be `merged`.
func StrictMergedPolicy() LaneArchivePolicy { return LaneArchivePolicy{AllowCancelled: false} }

// LaneTree is an immutable view over one root lane and its descendant subtree inside a LaneForest.
// Construct once from LaneForest; every query delegates to the canonical forest without copying maps.
type LaneTree struct {
	forest LaneForest
	root   Record
	nodes  []Record // root + all descendants in deterministic pre-order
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
	if len(t.forest.Children(t.root.ID)) == 0 {
		return []Record{t.root}
	}
	var out []Record
	for _, n := range t.nodes[1:] {
		if len(t.forest.Children(n.ID)) == 0 {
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
			return LaneTree{forest: t.forest, root: n, nodes: t.forest.Subtree(id)}, true
		}
	}
	return LaneTree{}, false
}

func filterLaneNodes(nodes []Record, match func(LaneState) bool) []Record {
	var out []Record
	for _, n := range nodes {
		if match(LaneStateOf(n)) {
			out = append(out, n)
		}
	}
	return out
}

// WorkDoneNodes returns the leaf nodes whose implementation work is done or merged.
func (t LaneTree) WorkDoneNodes() []Record {
	return filterLaneNodes(t.Leaves(), LaneState.WorkDone)
}

// MergedNodes returns the leaf nodes that have landed in the target branch.
func (t LaneTree) MergedNodes() []Record {
	return filterLaneNodes(t.Leaves(), LaneState.Merged)
}

// UnmergedNodes returns every node (root OR descendant) that does NOT yet satisfy policy.
func (t LaneTree) UnmergedNodes(policy LaneArchivePolicy) []Record {
	return filterLaneNodes(t.nodes, func(s LaneState) bool { return !s.ArchiveSatisfied(policy.AllowCancelled) })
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
	merged := len(filterLaneNodes(t.nodes, LaneState.Merged))
	return merged > 0 && merged < len(t.nodes)
}

// HasRunning reports whether any node in the tree is actively running.
func (t LaneTree) HasRunning() bool {
	return slices.ContainsFunc(t.nodes, func(n Record) bool { return LaneStateOf(n).Running() })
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
	return slices.ContainsFunc(t.nodes, func(n Record) bool { return LaneStateOf(n).Merged() })
}
