// Package singleproj holds dispatcher helpers enforcing a single main project on
// tasks and checklist items while keeping internal/dispatch compact.
package singleproj

import (
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store/projectnorm"
)

const edgeInProject = "in_project"

// ParseStringList normalizes []string, []any, or comma-separated strings into unique non-empty values.
func ParseStringList(raw any) []string {
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	switch t := raw.(type) {
	case []string:
		for _, v := range t {
			add(v)
		}
	case []any:
		for _, v := range t {
			add(domain.FormatValue(v))
		}
	case string:
		for _, p := range strings.Split(t, ",") {
			add(p)
		}
	}
	return out
}

// ParseRefList parses kind:id references from raw list/string arguments.
func ParseRefList(raw any) []domain.Ref {
	items := ParseStringList(raw)
	out := make([]domain.Ref, 0, len(items))
	for _, s := range items {
		if k, id, ok := strings.Cut(s, ":"); ok {
			if k, id = strings.TrimSpace(k), strings.TrimSpace(id); k != "" && id != "" {
				out = append(out, domain.Ref{Kind: k, ID: id})
			}
		}
	}
	return out
}

// SyncTargets applies project targets to rec when rec is a single-project kind.
// Returns (targets, true, err) if handled, or (nil, false, nil) for multi-project kinds.
func SyncTargets(ctx context.Context, st projectnorm.Store, rec domain.Record, targets []domain.Record) ([]domain.Record, bool, error) {
	if !projectnorm.IsSingleProjectKind(rec.Kind) {
		return nil, false, nil
	}
	if len(targets) == 0 {
		_, err := projectnorm.SyncSingleProject(ctx, st, rec, "")
		return nil, true, err
	}
	winner, _ := projectnorm.PickWinner(targets, targets[0].ID)
	if _, err := projectnorm.SyncSingleProject(ctx, st, rec, winner.ID); err != nil {
		return nil, true, err
	}
	return []domain.Record{winner}, true, nil
}

// AttachPair syncs a single-project record when paired with a project ref.
// Returns (rel, true, err) if handled, or (zero, false, nil) otherwise.
func AttachPair(ctx context.Context, st projectnorm.Store, target, item domain.Ref) (domain.Relation, bool, error) {
	var recRef, projRef domain.Ref
	switch {
	case target.Kind == "project" && projectnorm.IsSingleProjectKind(item.Kind):
		recRef, projRef = item, target
	case item.Kind == "project" && projectnorm.IsSingleProjectKind(target.Kind):
		recRef, projRef = target, item
	default:
		return domain.Relation{}, false, nil
	}
	rec, err := st.Get(ctx, recRef)
	if err != nil {
		return domain.Relation{}, true, err
	}
	_, err = projectnorm.SyncSingleProject(ctx, st, rec, projRef.ID)
	return domain.Relation{From: recRef, Edge: edgeInProject, To: projRef}, true, err
}

// ClearIfMatches clears a single-project record's projectId when detached from projectID.
func ClearIfMatches(ctx context.Context, st projectnorm.Store, ref domain.Ref, projectID string) {
	if !projectnorm.IsSingleProjectKind(ref.Kind) {
		return
	}
	if rec, err := st.Get(ctx, ref); err == nil && rec.StringProp("projectId") == projectID {
		_, _ = projectnorm.SyncSingleProject(ctx, st, rec, "")
	}
}

// ApplyInherited enforces single-project inheritance on single-project kinds.
func ApplyInherited(ctx context.Context, st projectnorm.Store, rec domain.Record, projIDs []string) ([]string, bool) {
	if !projectnorm.IsSingleProjectKind(rec.Kind) {
		return nil, false
	}
	winner, ok := projectnorm.PickWinnerID(ctx, st, projIDs, projIDs[0])
	if !ok {
		return nil, true
	}
	_, _ = projectnorm.SyncSingleProject(ctx, st, rec, winner.ID)
	return []string{winner.ID}, true
}
