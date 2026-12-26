package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"bright/internal/domain"
)

// EnsureTailorRoot returns the root task and root lane for "Tailor every noun",
// creating whichever is missing.
func (s *Store) EnsureTailorRoot(ctx context.Context, projectID string) (taskRec, laneRec domain.Record, err error) {
	tasks, err := s.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err != nil {
		return domain.Record{}, domain.Record{}, err
	}
	var hasTask bool
	for _, t := range tasks {
		if domain.IsTailorRoot(t) && !t.BoolProp("archived") {
			taskRec, hasTask = t, true
			break
		}
	}
	if !hasTask {
		props := map[string]any{
			"title":               domain.TailorRootTitle,
			"body":                "One item per noun. Done means it was looked at once; missing actions can always be added.",
			"status":              "todo",
			"priority":            "p2",
			"level":               1,
			"parentId":            "",
			domain.TailorRootProp: true,
		}
		if strings.TrimSpace(projectID) != "" {
			props["projectId"] = strings.TrimSpace(projectID)
		}
		taskRec, err = s.Create(ctx, "task", "", props)
		if err != nil {
			return domain.Record{}, domain.Record{}, err
		}
	}

	lanes, err := s.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
	if err != nil {
		return taskRec, domain.Record{}, err
	}
	var hasLane bool
	for _, l := range lanes {
		if domain.IsTailorRoot(l) && !l.BoolProp("archived") {
			laneRec, hasLane = l, true
			break
		}
	}
	if !hasLane {
		laneRec, err = s.Create(ctx, "lane", "", map[string]any{
			"title":               domain.TailorRootTitle,
			"summary":             "One lane per noun, for its own page and actions. New nouns are added here.",
			"laneStatus":          "planned",
			"taskId":              taskRec.ID,
			domain.TailorRootProp: true,
		})
		if err != nil {
			return taskRec, domain.Record{}, err
		}
	}
	return taskRec, laneRec, nil
}

// findTailorRoot looks up the active Tailor every noun root task and lane without creating them.
func (s *Store) findTailorRoot(ctx context.Context) (taskRec domain.Record, hasTask bool, laneRec domain.Record, hasLane bool, err error) {
	tasks, err := s.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		return domain.Record{}, false, domain.Record{}, false, err
	}
	for _, t := range tasks {
		if domain.IsTailorRoot(t) {
			taskRec, hasTask = t, true
			break
		}
	}
	lanes, err := s.List(ctx, domain.Query{Kind: "lane"})
	if err != nil {
		return taskRec, hasTask, domain.Record{}, false, err
	}
	for _, l := range lanes {
		if domain.IsTailorRoot(l) {
			laneRec, hasLane = l, true
			break
		}
	}
	return taskRec, hasTask, laneRec, hasLane, nil
}

// EnsureNounTailor ensures that nounRec has its own child task and child lane under
// "Tailor every noun" whenever a Tailor root already exists in the store.
// When no Tailor root exists yet, it is a no-op so fresh test stores stay clean.
func (s *Store) EnsureNounTailor(ctx context.Context, nounRec domain.Record) (taskRec, laneRec domain.Record, err error) {
	if nounRec.Kind != "noun" || strings.TrimSpace(nounRec.ID) == "" {
		return domain.Record{}, domain.Record{}, nil
	}
	rootTask, hasRootTask, rootLane, hasRootLane, err := s.findTailorRoot(ctx)
	if err != nil || (!hasRootTask && !hasRootLane) {
		return domain.Record{}, domain.Record{}, err
	}
	return s.ensureNounTailorUnder(ctx, nounRec, rootTask, hasRootTask, rootLane, hasRootLane)
}

func (s *Store) ensureNounTailorUnder(
	ctx context.Context,
	nounRec domain.Record,
	rootTask domain.Record, hasRootTask bool,
	rootLane domain.Record, hasRootLane bool,
) (taskRec, laneRec domain.Record, err error) {
	kind := strings.TrimSpace(nounRec.ID)
	plural := nounPluralTitle(nounRec)
	title := "Tailor " + plural

	if hasRootTask {
		tasks, err := s.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
		if err != nil {
			return domain.Record{}, domain.Record{}, err
		}
		var found bool
		for _, t := range tasks {
			if t.BoolProp("archived") {
				continue
			}
			if t.StringProp("parentId") == rootTask.ID && t.StringProp(domain.TailorNounKindProp) == kind {
				taskRec, found = t, true
				break
			}
		}
		if !found {
			props := map[string]any{
				"title":                   title,
				"body":                    fmt.Sprintf("Look, where enter goes, pages, actions, bindings and mode of the noun `%s`.", kind),
				"parentId":                rootTask.ID,
				"level":                   2,
				"status":                  "todo",
				"priority":                "p2",
				domain.TailorNounKindProp: kind,
			}
			if pid := strings.TrimSpace(rootTask.StringProp("projectId")); pid != "" {
				props["projectId"] = pid
			}
			taskRec, err = s.Create(ctx, "task", "", props)
			if err != nil {
				return domain.Record{}, domain.Record{}, err
			}
		}
	}

	if hasRootLane {
		lanes, err := s.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
		if err != nil {
			return taskRec, domain.Record{}, err
		}
		var found bool
		for _, l := range lanes {
			if l.BoolProp("archived") {
				continue
			}
			if l.StringProp("parentId") == rootLane.ID && l.StringProp(domain.TailorNounKindProp) == kind {
				laneRec, found = l, true
				break
			}
		}
		if !found {
			props := map[string]any{
				"title":                   title,
				"summary":                 fmt.Sprintf("Its own page and actions for the noun %s.", kind),
				"parentId":                rootLane.ID,
				"laneStatus":              "planned",
				domain.TailorNounKindProp: kind,
			}
			if taskRec.ID != "" {
				props["taskId"] = taskRec.ID
			}
			laneRec, err = s.Create(ctx, "lane", "", props)
			if err != nil {
				return taskRec, domain.Record{}, err
			}
		}
	}

	return taskRec, laneRec, nil
}

// SyncAllNounTailors ensures every noun record in the store has a child task and lane
// under "Tailor every noun". When createRoot is false, it only runs if a Tailor root
// already exists.
func (s *Store) SyncAllNounTailors(ctx context.Context, createRoot bool, projectID string) (int, error) {
	var rootTask, rootLane domain.Record
	var hasTask, hasLane bool
	var err error
	if createRoot {
		rootTask, rootLane, err = s.EnsureTailorRoot(ctx, projectID)
		if err != nil {
			return 0, err
		}
		hasTask, hasLane = true, true
	} else {
		rootTask, hasTask, rootLane, hasLane, err = s.findTailorRoot(ctx)
		if err != nil || (!hasTask && !hasLane) {
			return 0, err
		}
	}

	nouns, err := s.List(ctx, domain.Query{Kind: "noun", SortBy: "id"})
	if err != nil {
		return 0, err
	}
	count := 0
	for _, n := range nouns {
		if _, _, err := s.ensureNounTailorUnder(ctx, n, rootTask, hasTask, rootLane, hasLane); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// AddMissingAction creates a missing-action task under the noun's Tailor task (creating
// the Tailor root and noun task/lane if absent). Works even when the noun's Tailor task
// is already marked done.
func (s *Store) AddMissingAction(ctx context.Context, nounKind, title, details string) (domain.Record, error) {
	nounKind = strings.TrimSpace(nounKind)
	if nounKind == "" {
		return domain.Record{}, errors.New("noun kind is required")
	}
	rawTitle := strings.TrimSpace(title)
	if rawTitle == "" {
		return domain.Record{}, errors.New("missing action title is required")
	}
	nounRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: nounKind})
	if err != nil {
		return domain.Record{}, fmt.Errorf("noun %q not found: %w", nounKind, err)
	}

	rootTask, rootLane, err := s.EnsureTailorRoot(ctx, "")
	if err != nil {
		return domain.Record{}, err
	}
	nounTask, _, err := s.ensureNounTailorUnder(ctx, nounRec, rootTask, true, rootLane, true)
	if err != nil {
		return domain.Record{}, err
	}

	shortTitle, body := splitMissingActionText(rawTitle, strings.TrimSpace(details), nounKind)
	props := map[string]any{
		"title":                   shortTitle,
		"body":                    body,
		"parentId":                nounTask.ID,
		"level":                   3,
		"status":                  "todo",
		"priority":                "p2",
		domain.TailorNounKindProp: nounKind,
		"tags":                    []string{"task", domain.MissingActionTag},
	}
	if pid := cmp.Or(strings.TrimSpace(nounTask.StringProp("projectId")), strings.TrimSpace(rootTask.StringProp("projectId"))); pid != "" {
		props["projectId"] = pid
	}
	created, err := s.Create(ctx, "task", "", props)
	if err != nil {
		return domain.Record{}, err
	}
	_, _ = s.Relate(ctx, created.Ref(), "missing_action", nounRec.Ref(), nil)
	return created, nil
}

func splitMissingActionText(rawTitle, details, nounKind string) (title, body string) {
	first, rest, multi := strings.Cut(rawTitle, "\n")
	title = strings.TrimSpace(first)
	if len([]rune(title)) > 96 {
		title = strings.TrimSpace(string([]rune(title)[:95])) + "…"
	}
	switch {
	case multi && details != "":
		body = strings.TrimSpace(rawTitle) + "\n\n" + details
	case multi:
		body = strings.TrimSpace(rawTitle)
	case details != "":
		body = details
	case len([]rune(rawTitle)) > 96:
		body = rawTitle
	default:
		_ = rest
		body = fmt.Sprintf("Missing action for noun `%s`.", nounKind)
	}
	return title, body
}

func (s *Store) finishSeedDefaults(ctx context.Context) error {
	if err := s.BackfillPipelineStepRelations(ctx); err != nil {
		return err
	}
	_, err := s.SyncAllNounTailors(ctx, false, "")
	return err
}

func nounPluralTitle(rec domain.Record) string {
	if p := strings.TrimSpace(rec.StringProp("plural")); p != "" {
		return p
	}
	if t := strings.TrimSpace(rec.StringProp("title")); t != "" {
		return t
	}
	id := strings.ReplaceAll(strings.TrimSpace(rec.ID), "_", " ")
	if id == "" {
		return "Noun"
	}
	runes := []rune(id)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes) + "s"
}
