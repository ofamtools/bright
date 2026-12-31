package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store/projectnorm"
)

// EnsureTailorRoot returns the active root task and root lane for "Tailor every noun",
// creating whichever is missing. If a root exists in archived form, it is unarchived
// rather than duplicated.
func (s *Store) EnsureTailorRoot(ctx context.Context, projectID string) (taskRec, laneRec domain.Record, err error) {
	tasks, err := s.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err != nil {
		return domain.Record{}, domain.Record{}, err
	}
	var hasTask bool
	for _, t := range tasks {
		if domain.IsTailorRoot(t) {
			taskRec, hasTask = t, true
			if !t.BoolProp("archived") {
				break
			}
		}
	}
	if hasTask && taskRec.BoolProp("archived") {
		if unarchived, uerr := s.Unarchive(ctx, taskRec.Ref()); uerr == nil {
			taskRec = unarchived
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
		if domain.IsTailorRoot(l) {
			laneRec, hasLane = l, true
			if !l.BoolProp("archived") {
				break
			}
		}
	}
	if hasLane && laneRec.BoolProp("archived") {
		if unarchived, uerr := s.Unarchive(ctx, laneRec.Ref()); uerr == nil {
			laneRec = unarchived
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

// tailorIndex holds a single-pass snapshot of the Tailor root and existing child tasks/lanes
// (including archived entries so archived Tailor items are never resurrected).
type tailorIndex struct {
	rootTask    domain.Record
	hasRootTask bool
	rootLane    domain.Record
	hasRootLane bool
	tasksByKind map[string]domain.Record
	lanesByKind map[string]domain.Record
}

func (s *Store) loadTailorIndex(ctx context.Context) (tailorIndex, error) {
	idx := tailorIndex{
		tasksByKind: map[string]domain.Record{},
		lanesByKind: map[string]domain.Record{},
	}
	tasks, err := s.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err != nil {
		return idx, err
	}
	for _, t := range tasks {
		if domain.IsTailorRoot(t) && !t.BoolProp("archived") {
			idx.rootTask, idx.hasRootTask = t, true
			break
		}
	}
	if idx.hasRootTask {
		for _, t := range tasks {
			if t.StringProp("parentId") != idx.rootTask.ID {
				continue
			}
			nk := strings.TrimSpace(t.StringProp(domain.TailorNounKindProp))
			if nk == "" {
				continue
			}
			// Prefer an active record if both active and archived exist, but still record archived
			// entries so we never recreate something the owner archived.
			if prev, exists := idx.tasksByKind[nk]; !exists || (prev.BoolProp("archived") && !t.BoolProp("archived")) {
				idx.tasksByKind[nk] = t
			}
		}
	}

	lanes, err := s.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
	if err != nil {
		return idx, err
	}
	for _, l := range lanes {
		if domain.IsTailorRoot(l) && !l.BoolProp("archived") {
			idx.rootLane, idx.hasRootLane = l, true
			break
		}
	}
	if idx.hasRootLane {
		for _, l := range lanes {
			if l.StringProp("parentId") != idx.rootLane.ID {
				continue
			}
			nk := strings.TrimSpace(l.StringProp(domain.TailorNounKindProp))
			if nk == "" {
				continue
			}
			if prev, exists := idx.lanesByKind[nk]; !exists || (prev.BoolProp("archived") && !l.BoolProp("archived")) {
				idx.lanesByKind[nk] = l
			}
		}
	}
	return idx, nil
}

// EnsureNounTailor ensures that nounRec has its own child task and child lane under
// "Tailor every noun" whenever an active Tailor root already exists in the store.
// Archived Tailor roots or children are respected and never recreated unasked.
func (s *Store) EnsureNounTailor(ctx context.Context, nounRec domain.Record) (taskRec, laneRec domain.Record, err error) {
	if nounRec.Kind != "noun" || strings.TrimSpace(nounRec.ID) == "" {
		return domain.Record{}, domain.Record{}, nil
	}
	idx, err := s.loadTailorIndex(ctx)
	if err != nil || (!idx.hasRootTask && !idx.hasRootLane) {
		return domain.Record{}, domain.Record{}, err
	}
	taskRec, laneRec, _, err = s.ensureNounTailorFromIndex(ctx, nounRec, &idx)
	return taskRec, laneRec, err
}

// ensureNounTailors runs EnsureNounTailor across a batch of newly created nouns
// while scanning tasks and lanes at most once.
func (s *Store) ensureNounTailors(ctx context.Context, nouns []domain.Record) {
	if len(nouns) == 0 {
		return
	}
	idx, err := s.loadTailorIndex(ctx)
	if err != nil || (!idx.hasRootTask && !idx.hasRootLane) {
		return
	}
	for _, nounRec := range nouns {
		if nounRec.Kind != "noun" || strings.TrimSpace(nounRec.ID) == "" {
			continue
		}
		_, _, _, _ = s.ensureNounTailorFromIndex(ctx, nounRec, &idx)
	}
}

func (s *Store) ensureNounTailorFromIndex(ctx context.Context, nounRec domain.Record, idx *tailorIndex) (taskRec, laneRec domain.Record, createdAny bool, err error) {
	kind := strings.TrimSpace(nounRec.ID)
	plural := nounPluralTitle(nounRec)
	title := "Tailor " + plural

	if idx.hasRootTask {
		if existing, ok := idx.tasksByKind[kind]; ok {
			taskRec = existing
		} else {
			props := map[string]any{
				"title":                   title,
				"body":                    fmt.Sprintf("Look, where enter goes, pages, actions, bindings and mode of the noun `%s`.", kind),
				"parentId":                idx.rootTask.ID,
				"level":                   2,
				"status":                  "todo",
				"priority":                "p2",
				domain.TailorNounKindProp: kind,
			}
			if pid := strings.TrimSpace(idx.rootTask.StringProp("projectId")); pid != "" {
				props["projectId"] = pid
			}
			taskRec, err = s.Create(ctx, "task", "", props)
			if err != nil {
				return domain.Record{}, domain.Record{}, createdAny, err
			}
			idx.tasksByKind[kind] = taskRec
			createdAny = true
		}
	}

	if idx.hasRootLane {
		if existing, ok := idx.lanesByKind[kind]; ok {
			laneRec = existing
		} else {
			props := map[string]any{
				"title":                   title,
				"summary":                 fmt.Sprintf("Its own page and actions for the noun %s.", kind),
				"parentId":                idx.rootLane.ID,
				"laneStatus":              "planned",
				domain.TailorNounKindProp: kind,
			}
			if taskRec.ID != "" {
				props["taskId"] = taskRec.ID
			}
			laneRec, err = s.Create(ctx, "lane", "", props)
			if err != nil {
				return taskRec, domain.Record{}, createdAny, err
			}
			idx.lanesByKind[kind] = laneRec
			createdAny = true
		}
	}

	return taskRec, laneRec, createdAny, nil
}

// SyncAllNounTailors ensures every noun record in the store has a child task and lane
// under "Tailor every noun" using a single scan of tasks and lanes (zero writes when
// nothing is missing). When createRoot is false, it only runs if an active Tailor root
// already exists.
func (s *Store) SyncAllNounTailors(ctx context.Context, createRoot bool, projectID string) (int, error) {
	if createRoot {
		if _, _, err := s.EnsureTailorRoot(ctx, projectID); err != nil {
			return 0, err
		}
	}
	idx, err := s.loadTailorIndex(ctx)
	if err != nil || (!idx.hasRootTask && !idx.hasRootLane) {
		return 0, err
	}
	nouns, err := s.List(ctx, domain.Query{Kind: "noun", SortBy: "id"})
	if err != nil {
		return 0, err
	}
	created := 0
	for _, n := range nouns {
		_, _, made, err := s.ensureNounTailorFromIndex(ctx, n, &idx)
		if err != nil {
			return created, err
		}
		if made {
			created++
		}
	}
	return len(nouns), nil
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

	rootTask, _, err := s.EnsureTailorRoot(ctx, "")
	if err != nil {
		return domain.Record{}, err
	}
	idx, err := s.loadTailorIndex(ctx)
	if err != nil {
		return domain.Record{}, err
	}
	nounTask, _, _, err := s.ensureNounTailorFromIndex(ctx, nounRec, &idx)
	if err != nil {
		return domain.Record{}, err
	}
	if nounTask.BoolProp("archived") {
		if unarchived, uerr := s.Unarchive(ctx, nounTask.Ref()); uerr == nil {
			nounTask = unarchived
		}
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
	first, _, multi := strings.Cut(rawTitle, "\n")
	if title = strings.TrimSpace(first); len([]rune(title)) > 96 {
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
		body = fmt.Sprintf("Missing action for noun `%s`.", nounKind)
	}
	return title, body
}

func (s *Store) finishSeedDefaults(ctx context.Context) error {
	if err := s.BackfillPipelineStepRelations(ctx); err != nil {
		return err
	}
	if _, err := ApplySeedBatchOnce(Automatic(ctx), s, "single-main-project-v1", "Single Main Project on Tasks & Checklist Items", "1", func() (int, error) { return projectnorm.NormalizeAll(Automatic(ctx), s) }); err != nil {
		return err
	}
	_, err := s.SyncAllNounTailors(ctx, false, "")
	return err
}

func nounPluralTitle(rec domain.Record) string {
	if p := cmp.Or(strings.TrimSpace(rec.StringProp("plural")), strings.TrimSpace(rec.StringProp("title"))); p != "" {
		return p
	}
	id := strings.ReplaceAll(strings.TrimSpace(rec.ID), "_", " ")
	if id == "" {
		return "Noun"
	}
	runes := []rune(id)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes) + "s"
}
