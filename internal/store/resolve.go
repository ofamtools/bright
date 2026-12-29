package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// TaskTree returns the requested task followed by all recursive descendant subtasks
// in deterministic depth-first order (sorted by `order`, then creation time).
func (s *Store) TaskTree(ctx context.Context, rootID string) ([]domain.Record, error) {
	root, err := s.Get(ctx, domain.Ref{Kind: "task", ID: rootID})
	if err != nil {
		return nil, err
	}
	all, err := s.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		return nil, err
	}
	children := map[string][]domain.Record{}
	for _, t := range all {
		if pid := t.StringProp("parentId"); pid != "" {
			children[pid] = append(children[pid], t)
		}
	}
	lessTask := func(a, b domain.Record) bool {
		oa, ob := a.IntProp("order"), b.IntProp("order")
		if oa != ob {
			if oa == 0 {
				return false
			}
			if ob == 0 {
				return true
			}
			return oa < ob
		}
		return a.CreatedAt.Before(b.CreatedAt)
	}
	var out []domain.Record
	visited := map[string]bool{}
	var walk func(rec domain.Record)
	walk = func(rec domain.Record) {
		if visited[rec.ID] {
			return
		}
		visited[rec.ID] = true
		out = append(out, rec)
		kids := children[rec.ID]
		sort.SliceStable(kids, func(i, j int) bool { return lessTask(kids[i], kids[j]) })
		for _, k := range kids {
			walk(k)
		}
	}
	walk(root)
	return out, nil
}

func normalizeNewTaskProps(props map[string]any) {
	title, _ := props["title"].(string)
	body, _ := props["body"].(string)
	if domain.IsLongTaskTitle(title) {
		if strings.TrimSpace(body) == "" {
			props["body"] = title
		}
		props["title"] = domain.CompactTaskTitle(title)
		return
	}
	if strings.TrimSpace(body) != "" && strings.TrimSpace(title) == "" {
		props["title"] = domain.CompactTaskTitle(body)
	}
}

func normalizePatchedTaskProps(before domain.Record, patch, props map[string]any) {
	_, hasTitle := patch["title"]
	_, hasBody := patch["body"]
	if hasTitle {
		newTitle, _ := props["title"].(string)
		if domain.IsLongTaskTitle(newTitle) {
			if !hasBody && strings.TrimSpace(before.StringProp("body")) == "" {
				props["body"] = newTitle
			}
			props["title"] = domain.CompactTaskTitle(newTitle)
		}
	}
	if hasBody && !hasTitle {
		newBody, _ := props["body"].(string)
		oldTitle := before.StringProp("title")
		oldBody := before.StringProp("body")
		if strings.TrimSpace(oldTitle) == "" || (oldBody != "" && oldTitle == domain.CompactTaskTitle(oldBody)) {
			if strings.TrimSpace(newBody) != "" {
				props["title"] = domain.CompactTaskTitle(newBody)
			}
		}
	}
}

// FormatTaskTreePrompt renders a task and all its subtasks into a crisp checklist block
// so any dispatched agent immediately sees every subtask and its current state.
func FormatTaskTreePrompt(tree []domain.Record) string {
	if len(tree) == 0 {
		return ""
	}
	root := tree[0]
	var sb strings.Builder
	rootText := root.TaskBody()
	if rootText == "" {
		rootText = root.Title()
	}
	fmt.Fprintf(&sb, "Task [%s] (%s): %s", root.ID, root.StringProp("status"), rootText)
	if notes := strings.TrimSpace(root.StringProp("notes")); notes != "" {
		fmt.Fprintf(&sb, "\nNotes: %s", notes)
	}
	if len(tree) > 1 {
		sb.WriteString("\nSubtasks:")
		baseLevel := root.IntProp("level")
		if baseLevel < 1 {
			baseLevel = 1
		}
		for _, sub := range tree[1:] {
			lvl := sub.IntProp("level") - baseLevel
			if lvl < 1 {
				lvl = 1
			}
			indent := strings.Repeat("  ", lvl)
			box := "[ ]"
			if sub.StringProp("status") == "done" {
				box = "[x]"
			} else if sub.StringProp("status") == "in_progress" {
				box = "[~]"
			}
			subText := sub.TaskBody()
			if subText == "" {
				subText = sub.Title()
			}
			fmt.Fprintf(&sb, "\n%s- %s (%s) %s", indent, box, sub.ID, subText)
		}
	}
	return sb.String()
}

// NounSchemas decodes all first-class `noun` records into NounSchema snapshots.
func (s *Store) NounSchemas(ctx context.Context) ([]domain.NounSchema, error) {
	recs, err := s.List(ctx, domain.Query{Kind: "noun", SortBy: "id"})
	if err != nil {
		return nil, err
	}
	out := make([]domain.NounSchema, 0, len(recs))
	for _, rec := range recs {
		out = append(out, s.NounSchema(ctx, rec))
	}
	return withSideNouns(out), nil
}

// NounSchema is the schema in a `noun` record, with what its form fields say.
func (s *Store) NounSchema(ctx context.Context, noun domain.Record) domain.NounSchema {
	return domain.ResolveFields(noun.NounSchema(), func(ref domain.Ref) (domain.Record, bool) {
		rec, err := s.Get(ctx, ref)
		return rec, err == nil
	})
}

func (s *Store) nounSchemaLocked(ctx context.Context, noun domain.Record) domain.NounSchema {
	return domain.ResolveFields(noun.NounSchema(), func(ref domain.Ref) (domain.Record, bool) {
		rec, err := s.getLocked(ctx, ref)
		return rec, err == nil
	})
}

// RecordToNounSchema converts a universal `noun` record into a NounSchema value object.
func RecordToNounSchema(rec domain.Record) domain.NounSchema {
	return rec.NounSchema()
}

// LabelPropForKind resolves the declared label property for a noun kind.
func (s *Store) LabelPropForKind(ctx context.Context, kind string) string {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return "title"
	}
	return rec.NounSchema().EffectiveLabelProp()
}

// DefaultHarness returns the user's configured `setting:agent.default_harness` value,
// falling back to "claude" when unset.
func (s *Store) DefaultHarness(ctx context.Context) string {
	if s != nil {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}); err == nil {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func applyInlineAutoTagsToProps(props map[string]any, inlineTags []string) {
	if len(inlineTags) == 0 {
		return
	}
	existing := domain.Record{Props: props}.Tags()
	merged, changed := domain.MergeRecordTags(existing, inlineTags)
	if changed || props["tags"] == nil {
		props["tags"] = merged
	}
}

func (s *Store) SearchFuzzy(ctx context.Context, kind, query string, limit int) ([]domain.Record, error) {
	return s.List(ctx, domain.Query{Kind: kind, Search: query, Limit: limit})
}

var ErrAmbiguous = errors.New("ambiguous reference")

type AmbiguousRefError struct {
	Kind, Query string
	Candidates  []domain.Record
	labelProp   string
}

func (e *AmbiguousRefError) Unwrap() error { return ErrAmbiguous }
func (e *AmbiguousRefError) Error() string {
	var items []string
	for _, rec := range e.Candidates[:min(5, len(e.Candidates))] {
		items = append(items, fmt.Sprintf("%q (%s)", rec.Label(e.labelProp), rec.ID))
	}
	return fmt.Sprintf("ambiguous %s %q: matches %d records — %s; refine query or specify ID", e.Kind, e.Query, len(e.Candidates), strings.Join(items, ", "))
}

// ResolveCandidates applies the same resolution rules to live and persisted records. An ID that
// is not there is not found, however similar other records are.
func ResolveCandidates(kind, labelProp, query string, recs []domain.Record) (domain.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" || kind == "" {
		return domain.Record{}, ErrNotFound
	}
	named := domain.NamesID(kind, query, recs)
	find := domain.ReferenceMatches
	if named {
		find = domain.IDMatches
	}
	matches := find(recs, labelProp, query)
	switch len(matches) {
	case 0:
		if named {
			return domain.Record{}, fmt.Errorf("%w: there is no %s with the ID %s", ErrNotFound, kind, strings.TrimPrefix(query, kind+":"))
		}
		return domain.Record{}, fmt.Errorf("%w: no %s matching %q", ErrNotFound, kind, query)
	case 1:
		return matches[0], nil
	default:
		return domain.Record{}, &AmbiguousRefError{Kind: kind, Query: query, Candidates: matches, labelProp: labelProp}
	}
}

func (s *Store) ResolveRef(ctx context.Context, kind, query string) (domain.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" || kind == "" {
		return domain.Record{}, ErrNotFound
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: kind, ID: strings.TrimPrefix(query, kind+":")})
	if !errors.Is(err, ErrNotFound) {
		return rec, err
	}
	records, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
	if err != nil {
		return domain.Record{}, err
	}
	labelProp := s.LabelPropForKind(ctx, kind)
	named := domain.NamesID(kind, query, records)
	if !named {
		open := slices.DeleteFunc(slices.Clone(records), func(r domain.Record) bool { return r.BoolProp("archived") })
		if rec, err = ResolveCandidates(kind, labelProp, query, open); !errors.Is(err, ErrNotFound) {
			return rec, err
		}
	}
	rec, err = ResolveCandidates(kind, labelProp, query, records)
	if kind != "question" || !errors.Is(err, ErrNotFound) {
		return rec, err
	}
	if named {
		query = "decision:" + strings.TrimPrefix(query, "question:")
	}
	if decision, derr := s.ResolveRef(ctx, "decision", query); !errors.Is(derr, ErrNotFound) {
		return decision, derr
	}
	return domain.Record{}, err
}
