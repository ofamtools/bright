package store

import (
	"context"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// ProjectLookup reads what domain.ResolveProjects needs to find the project of a record.
func (s *Store) ProjectLookup(ctx context.Context) domain.ProjectLookup {
	return projectLookup(func(ref domain.Ref) (domain.Record, bool) {
		rec, err := s.Get(ctx, ref)
		return rec, err == nil
	}, func(ref domain.Ref) []domain.Relation {
		rels, _ := s.Related(ctx, ref, "")
		return rels
	})
}

// ProjectLookup is the same for what the snapshot has.
func (s *Snapshot) ProjectLookup() domain.ProjectLookup { return projectLookup(s.Record, s.Links) }

func projectLookup(find func(domain.Ref) (domain.Record, bool), links func(domain.Ref) []domain.Relation) domain.ProjectLookup {
	return domain.ProjectLookup{
		Project: func(id string) (domain.Record, bool) { return find(domain.Ref{Kind: "project", ID: id}) },
		Record:  find,
		InProject: func(r domain.Ref) []domain.Record {
			var out []domain.Record
			seen := map[string]bool{}
			for _, rel := range links(r) {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == r {
					other = rel.From
				}
				if other.Kind != "project" || seen[other.ID] {
					continue
				}
				if p, ok := find(other); ok {
					seen[other.ID] = true
					out = append(out, p)
				}
			}
			sort.SliceStable(out, func(i, j int) bool {
				return strings.ToLower(out[i].Title()) < strings.ToLower(out[j].Title())
			})
			return out
		},
		TaskLinks: func(r domain.Ref) []string {
			var ids []string
			for _, rel := range links(r) {
				switch rel.Edge {
				case "has_artifact", "references", "tracks", "asks", "relates_to", "taskId", "works_on", "claims", "attached_to", "promoted_from":
					other := rel.To
					if other == r {
						other = rel.From
					}
					if other.Kind == "task" && other.ID != "" && !slices.Contains(ids, other.ID) {
						ids = append(ids, other.ID)
					}
				}
			}
			return ids
		},
	}
}
