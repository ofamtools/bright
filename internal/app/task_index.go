package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// taskIndex is the tasks each record is linked to. Pages ask for it for every record of
// every frame, so it is worked out once each time the records are read.
type taskIndex struct {
	links  map[domain.Ref][]string
	loads  int64
	source *store.Snapshot // for a worker, resolve just the links it needs
}

// load takes all relations, of which changed says what is new. Only the records at the ends of
// those are worked out again.
func (x *taskIndex) load(rels []domain.Relation, changed store.Changes) {
	x.loads++
	if changed.Whole() {
		x.links = map[domain.Ref][]string{}
		x.link(rels, func(domain.Ref) bool { return true })
		return
	}
	again := map[domain.Ref]bool{}
	for _, rel := range changed.Links() {
		if linksTasks(rel.Edge) {
			again[rel.From], again[rel.To] = true, true
		}
	}
	if len(again) == 0 {
		return
	}
	for ref := range again {
		delete(x.links, ref)
	}
	x.link(rels, func(ref domain.Ref) bool { return again[ref] })
}

func (x *taskIndex) of(ref domain.Ref) []string {
	if _, ok := x.links[ref]; !ok && x.source != nil {
		x.links[ref] = nil
		x.link(x.source.Links(ref), func(at domain.Ref) bool { return at == ref })
	}
	return slices.Clip(x.links[ref])
}

// version changes each time the records are read.
func (x *taskIndex) version() int64 { return x.loads }

// link lists the tasks that the chosen records are linked to, in either direction.
func (x *taskIndex) link(rels []domain.Relation, chosen func(domain.Ref) bool) {
	add := func(ref, task domain.Ref) {
		if task.Kind == "task" && task.ID != "" && chosen(ref) && !slices.Contains(x.links[ref], task.ID) {
			x.links[ref] = append(x.links[ref], task.ID)
		}
	}
	for _, rel := range rels {
		if linksTasks(rel.Edge) {
			add(rel.From, rel.To)
			add(rel.To, rel.From)
		}
	}
}

// linksTasks is whether a relation with this edge links a record to a task.
func linksTasks(edge string) bool {
	switch edge {
	case "has_artifact", "references", "tracks", "asks", "relates_to", "taskId", "works_on", "claims", "attached_to", "promoted_from":
		return true
	}
	return false
}
