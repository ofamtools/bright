package app

import (
	"slices"

	"bright/internal/domain"
)

// taskIndex is the tasks each record is linked to. Pages ask for it for every record of
// every frame, so it is worked out once each time the records are read.
type taskIndex struct {
	links map[domain.Ref][]string
	loads int64
}

func (x *taskIndex) load(rels []domain.Relation) {
	x.loads++
	x.links = linksToTasks(rels)
}

func (x *taskIndex) of(ref domain.Ref) []string { return slices.Clip(x.links[ref]) }

// version changes each time the records are read.
func (x *taskIndex) version() int64 { return x.loads }

// linksToTasks lists the tasks each record is linked to, in either direction.
func linksToTasks(rels []domain.Relation) map[domain.Ref][]string {
	links := map[domain.Ref][]string{}
	add := func(ref, task domain.Ref) {
		if task.Kind == "task" && task.ID != "" && !slices.Contains(links[ref], task.ID) {
			links[ref] = append(links[ref], task.ID)
		}
	}
	for _, rel := range rels {
		switch rel.Edge {
		case "has_artifact", "references", "tracks", "asks", "relates_to", "taskId", "works_on", "claims", "attached_to", "promoted_from":
			add(rel.From, rel.To)
			add(rel.To, rel.From)
		}
	}
	return links
}
