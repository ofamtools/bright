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
	return domain.ProjectLookup{
		Project: func(id string) (domain.Record, bool) {
			p, err := s.Get(ctx, domain.Ref{Kind: "project", ID: id})
			return p, err == nil
		},
		Record: func(r domain.Ref) (domain.Record, bool) {
			got, err := s.Get(ctx, r)
			return got, err == nil
		},
		InProject: func(r domain.Ref) []domain.Record {
			rels, err := s.Related(ctx, r, "")
			if err != nil {
				return nil
			}
			var out []domain.Record
			seen := map[string]bool{}
			for _, rel := range rels {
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
				if p, perr := s.Get(ctx, other); perr == nil {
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
			rels, err := s.Related(ctx, r, "")
			if err != nil {
				return nil
			}
			var ids []string
			for _, rel := range rels {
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
