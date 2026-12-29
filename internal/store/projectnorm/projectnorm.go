// Package projectnorm enforces a single main project on tasks and checklist items,
// resolving multi-project ties deterministically (favoring bright, then video ideas)
// and providing the one-time idempotent startup migration.
package projectnorm

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	edgeInProject = "in_project"
	edgeProjectID = "projectId"
)

// Store is the minimal store interface needed to sync and normalize single-project records.
type Store interface {
	List(ctx context.Context, q domain.Query) ([]domain.Record, error)
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
	Related(ctx context.Context, ref domain.Ref, edge string) ([]domain.Relation, error)
	SetProperty(ctx context.Context, ref domain.Ref, key string, val any) (domain.Record, error)
	Relate(ctx context.Context, from domain.Ref, edge string, to domain.Ref, props map[string]any) (domain.Relation, error)
	Unrelate(ctx context.Context, from domain.Ref, edge string, to domain.Ref) error
}

// IsSingleProjectKind reports whether records of kind hold at most one main project.
func IsSingleProjectKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "task", "checklist_item":
		return true
	default:
		return false
	}
}

func priorityTier(proj domain.Record, preferredID string) int {
	title := strings.TrimSpace(proj.Title())
	id := strings.TrimSpace(proj.ID)
	if strings.EqualFold(title, "bright") || strings.EqualFold(id, "proj-bright") || strings.EqualFold(id, "bright") {
		return 0
	}
	if strings.EqualFold(title, "video ideas") || strings.EqualFold(id, "proj-video-ideas") || strings.EqualFold(id, "video-ideas") {
		return 1
	}
	if preferredID != "" && id == preferredID {
		return 2
	}
	return 3
}

// PickWinner selects the single winning project from candidates:
// 1. "bright" (title "bright" case-insensitively, or id "proj-bright" / "bright")
// 2. "video ideas" (title "video ideas" case-insensitively, or id "proj-video-ideas" / "video-ideas")
// 3. preferredID (e.g. existing projectId or first caller-supplied project)
// 4. first sorted by ID
func PickWinner(candidates []domain.Record, preferredID string) (domain.Record, bool) {
	if len(candidates) == 0 {
		return domain.Record{}, false
	}
	pref := strings.TrimSpace(preferredID)
	unique := make([]domain.Record, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	for _, p := range candidates {
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		unique = append(unique, p)
	}
	if len(unique) == 0 {
		return domain.Record{}, false
	}
	slices.SortStableFunc(unique, func(a, b domain.Record) int {
		return cmp.Or(
			cmp.Compare(priorityTier(a, pref), priorityTier(b, pref)),
			cmp.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID)),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return unique[0], true
}

// PickWinnerID resolves candidate project IDs from st and chooses the single winning project.
func PickWinnerID(ctx context.Context, st Store, candidateIDs []string, preferredID string) (domain.Record, bool) {
	var candidates []domain.Record
	seen := map[string]bool{}
	for _, raw := range candidateIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: id}); err == nil {
			candidates = append(candidates, proj)
		}
	}
	return PickWinner(candidates, preferredID)
}

// SyncSingleProject enforces at most one main project on rec:
// updates props.projectId to targetID (or "" to unassign), removes the in_project and
// projectId edges to any other project, and ensures the single in_project edge when targetID != "".
func SyncSingleProject(ctx context.Context, st Store, rec domain.Record, targetID string) (domain.Record, error) {
	targetID = strings.TrimSpace(targetID)
	var targetRef domain.Ref
	if targetID != "" {
		targetRef = domain.Ref{Kind: "project", ID: targetID}
	}

	hasExactEdge := false
	if rels, err := st.Related(ctx, rec.Ref(), ""); err == nil {
		for _, rel := range rels {
			if rel.Edge != edgeInProject && rel.Edge != edgeProjectID {
				continue
			}
			other := rel.To
			if other == rec.Ref() {
				other = rel.From
			}
			if other.Kind != "project" {
				continue
			}
			if targetID != "" && rel.From == rec.Ref() && rel.To == targetRef {
				// The projectId edge is the store's own mirror of props.projectId: it stays too.
				hasExactEdge = hasExactEdge || rel.Edge == edgeInProject
				continue
			}
			_ = st.Unrelate(ctx, rel.From, rel.Edge, rel.To)
		}
	}

	if strings.TrimSpace(rec.StringProp("projectId")) != targetID {
		updated, err := st.SetProperty(ctx, rec.Ref(), "projectId", targetID)
		if err != nil {
			return rec, err
		}
		rec = updated
	}
	if targetID != "" && !hasExactEdge {
		if _, err := st.Relate(ctx, rec.Ref(), edgeInProject, targetRef, nil); err != nil {
			return rec, err
		}
	}
	return rec, nil
}

// NormalizeAll migrates every task and checklist_item in st so each has at most one
// canonical main project in both props.projectId and its single in_project edge.
func NormalizeAll(ctx context.Context, st Store) (int, error) {
	projs, err := st.List(ctx, domain.Query{Kind: "project", IncludeArchived: true})
	if err != nil {
		return 0, err
	}
	projByID := make(map[string]domain.Record, len(projs))
	for _, p := range projs {
		projByID[p.ID] = p
	}

	changed := 0
	for _, kind := range []string{"task", "checklist_item"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
		if err != nil {
			return changed, err
		}
		for _, rec := range recs {
			n, err := normalizeRecord(ctx, st, rec, projByID)
			if err != nil {
				return changed, err
			}
			changed += n
		}
	}
	return changed, nil
}

func normalizeRecord(ctx context.Context, st Store, rec domain.Record, projByID map[string]domain.Record) (int, error) {
	existingPID := strings.TrimSpace(rec.StringProp("projectId"))
	var candidates []domain.Record
	seen := map[string]bool{}
	addCandidate := func(id string) {
		if id == "" || seen[id] {
			return
		}
		if p, ok := projByID[id]; ok {
			seen[id] = true
			candidates = append(candidates, p)
		}
	}
	addCandidate(existingPID)

	rels, err := st.Related(ctx, rec.Ref(), "")
	if err != nil {
		return 0, err
	}
	exactInProj := 0
	otherProjEdges := 0
	for _, rel := range rels {
		if rel.Edge != edgeInProject && rel.Edge != edgeProjectID {
			continue
		}
		other := rel.To
		if other == rec.Ref() {
			other = rel.From
		}
		if other.Kind != "project" {
			continue
		}
		addCandidate(other.ID)
		switch {
		case rel.From != rec.Ref() || other.ID != existingPID:
			otherProjEdges++
		case rel.Edge == edgeInProject:
			exactInProj++
		}
	}

	if len(candidates) == 0 {
		if otherProjEdges == 0 {
			return 0, nil
		}
		if _, err := SyncSingleProject(ctx, st, rec, ""); err != nil {
			return 0, err
		}
		return 1, nil
	}

	winner, ok := PickWinner(candidates, existingPID)
	if !ok {
		return 0, nil
	}
	if len(candidates) == 1 && existingPID == winner.ID && exactInProj == 1 && otherProjEdges == 0 {
		return 0, nil
	}
	if _, err := SyncSingleProject(ctx, st, rec, winner.ID); err != nil {
		return 0, err
	}
	return 1, nil
}
