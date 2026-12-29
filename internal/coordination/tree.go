package coordination

import (
	"cmp"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// tree puts the lines of child lanes below their parent, when both are in the same group. A child
// whose parent is somewhere else gets the parent's title. items are in the order of the groups.
func (r *Records) tree(items []domain.WorkItem, created map[string]time.Time) []domain.WorkItem {
	titles, group := map[string]string{}, map[string]domain.WorkGroup{}
	for _, lane := range r.lanes {
		titles[lane.ID] = lane.Title()
	}
	for _, it := range items {
		if it.LaneID != "" {
			group[it.LaneID] = it.Group
		}
	}
	children := map[string][]domain.WorkItem{}
	var tops []domain.WorkItem
	for _, it := range items {
		if it.ParentID != "" && group[it.ParentID] == it.Group {
			children[it.ParentID] = append(children[it.ParentID], it)
			continue
		}
		if it.ParentID != "" { // an issue names its stage here instead
			it.Parent = titles[it.ParentID]
		}
		tops = append(tops, it)
	}
	out, placed := make([]domain.WorkItem, 0, len(items)), map[string]bool{}
	var add func(it domain.WorkItem, depth int)
	add = func(it domain.WorkItem, depth int) {
		if it.LaneID != "" && placed[it.LaneID] {
			return
		}
		placed[it.LaneID], it.Depth = true, depth
		out = append(out, it)
		if it.LaneID == "" {
			return
		}
		parts := children[it.LaneID]
		// The parts of a plan read in the order in which they were made.
		slices.SortStableFunc(parts, func(a, b domain.WorkItem) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), created[a.LaneID].Compare(created[b.LaneID]), cmp.Compare(a.LaneID, b.LaneID))
		})
		for _, part := range parts {
			add(part, depth+1)
		}
	}
	for _, it := range tops {
		add(it, 0)
	}
	if len(out) == len(items) {
		return out
	}
	for _, it := range items { // lanes that are each other's parent
		if it.LaneID != "" {
			add(it, 0)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.WorkItem) int { return cmp.Compare(rank(a)/10, rank(b)/10) })
	return out
}
