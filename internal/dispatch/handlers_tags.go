package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

func (d *Dispatcher) dispatchTagAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "tag.create":
		name := domain.NormalizeTagName(strArg(args, "name"))
		if name == "" {
			return Result{}, errors.New("tag name is required")
		}
		props := map[string]any{"name": name, "color": cmp.Or(strArg(args, "color"), "pink"), "description": strArg(args, "description")}
		copyNonEmptyArgs(props, args, "defaultPipelineId", "defaultAction")
		rec, err := d.ensureTagRecord(ctx, name, props)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Tag #" + name, Done: rec}, nil

	case "tag.add", "tag.remove", "tag.set":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		tagName := domain.NormalizeTagName(strArg(args, "tag"))
		if ref.IsZero() || (actionID != "tag.set" && tagName == "") {
			if actionID == "tag.set" {
				return Result{}, errors.New("kind and id are required")
			}
			return Result{}, errors.New("kind, id, and tag are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		switch actionID {
		case "tag.add":
			tagRec, err := d.ensureTagRecord(ctx, tagName, nil)
			if err != nil {
				return Result{}, err
			}
			canonName := cmp.Or(tagRec.StringProp("name"), tagName)
			updated, err := d.syncRecordTags(ctx, rec, append(rec.Tags(), canonName))
			if err != nil {
				return Result{}, err
			}
			if quoted := updated.MentionedTags(); domain.HasTagName(quoted, canonName) {
				quoted = slices.DeleteFunc(quoted, func(t string) bool { return strings.EqualFold(t, canonName) })
				patch := map[string]any{"tags": updated.Tags(), domain.MentionedTags: nil}
				if len(quoted) > 0 {
					patch[domain.MentionedTags] = quoted
				}
				if updated, err = d.store.Patch(ctx, updated.Ref(), patch); err != nil {
					return Result{}, err
				}
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Tagged %s with #%s", rec.Title(), canonName), Done: updated}, nil

		case "tag.remove":
			next := slices.DeleteFunc(slices.Clone(rec.Tags()), func(t string) bool { return strings.EqualFold(t, tagName) })
			updated, err := d.syncRecordTags(ctx, rec, next)
			if err != nil {
				return Result{}, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed #%s from %s", tagName, rec.Title()), Done: updated}, nil

		default: // tag.set
			updated, err := d.syncRecordTags(ctx, rec, parseTagListArg(args["tags"]))
			if err != nil {
				return Result{}, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Set %d tag(s) on %s", len(updated.Tags()), rec.Title()), Done: updated}, nil
		}

	case "tag.records":
		_, tagName, err := d.resolveTagRecord(ctx, strArg(args, "tag"))
		if err != nil {
			return Result{}, err
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: strArg(args, "kind"), Tag: tagName})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d record(s) tagged #%s", len(recs), tagName), Data: recs}, nil

	case "tag.run_action":
		tagRec, tagName, err := d.resolveTagRecord(ctx, strArg(args, "tag"))
		if err != nil {
			return Result{}, err
		}
		defaultPipe := tagRec.StringProp("defaultPipelineId")
		targetAction := cmp.Or(strings.TrimSpace(strArg(args, "action")), strings.TrimSpace(tagRec.StringProp("defaultAction")))
		if targetAction == "" && defaultPipe != "" {
			targetAction = "pipeline.run"
		}
		if targetAction == "" {
			return Result{}, fmt.Errorf("specify --action or set defaultPipelineId/defaultAction on #%s", tagName)
		}
		kindFilter := strArg(args, "kind")
		if kindFilter == "" && (targetAction == "pipeline.run" || strings.HasPrefix(targetAction, "task.")) {
			kindFilter = "task"
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: kindFilter, Tag: tagName})
		if err != nil {
			return Result{}, err
		}
		sort.SliceStable(recs, func(i, j int) bool {
			if pi, pj := priorityRank(recs[i].StringProp("priority")), priorityRank(recs[j].StringProp("priority")); pi != pj {
				return pi < pj
			}
			if oi, oj := recs[i].IntProp("order"), recs[j].IntProp("order"); oi != oj {
				return oi < oj
			}
			return recs[i].CreatedAt.Before(recs[j].CreatedAt)
		})
		if limit := intArg(args, "limit"); limit > 0 && len(recs) > limit {
			recs = recs[:limit]
		}
		if len(recs) == 0 {
			return Result{ActionID: actionID, Message: fmt.Sprintf("No records tagged #%s to process", tagName), Done: []any{}}, nil
		}
		removeAfter, extraArgs := boolArg(args, "removeTagAfter", false), jsonMapArg(args, "args")
		spec, _ := d.catalog.Get(targetAction)
		results, succeeded := make([]map[string]any, 0, len(recs)), 0
		for _, rec := range recs {
			callArgs := maps.Clone(extraArgs)
			if callArgs == nil {
				callArgs = map[string]any{}
			}
			switch {
			case targetAction == "pipeline.run":
				if _, ok := callArgs["id"]; !ok && defaultPipe != "" {
					callArgs["id"] = defaultPipe
				}
				if rec.Kind == "task" {
					callArgs["taskId"] = rec.ID
				}
			case spec.Noun == "record" || spec.Noun == "relation" || spec.Noun == "tag":
				callArgs["kind"], callArgs["id"] = rec.Kind, rec.ID
			default:
				if _, ok := callArgs["id"]; !ok {
					callArgs["id"] = rec.ID
				}
			}
			res, execErr := d.Execute(ctx, targetAction, callArgs)
			entry := map[string]any{"ref": rec.Ref().String(), "title": rec.Title(), "action": targetAction}
			if execErr != nil {
				entry["error"] = execErr.Error()
			} else {
				succeeded++
				entry["message"] = res.Message
				if removeAfter {
					_, _ = d.Execute(ctx, "tag.remove", map[string]any{"kind": rec.Kind, "id": rec.ID, "tag": tagName})
				}
			}
			results = append(results, entry)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Ran %s on %d/%d record(s) tagged #%s", targetAction, succeeded, len(recs), tagName), Done: results}, nil
	}
	return Result{}, fmt.Errorf("unknown tag action %q", actionID)
}

func (d *Dispatcher) ensureTagRecord(ctx context.Context, name string, extraProps map[string]any) (domain.Record, error) {
	norm := domain.NormalizeTagName(name)
	if norm == "" {
		return domain.Record{}, errors.New("empty tag name")
	}
	if all, err := d.store.List(ctx, domain.Query{Kind: "tag"}); err == nil {
		for _, tg := range all {
			if strings.EqualFold(tg.StringProp("name"), norm) || strings.EqualFold(tg.ID, norm) {
				if len(extraProps) > 0 {
					return d.store.Patch(ctx, tg.Ref(), extraProps)
				}
				return tg, nil
			}
		}
	}
	props := map[string]any{"name": norm, "color": "pink"}
	maps.Copy(props, extraProps)
	return d.store.Upsert(ctx, "tag", tagSlugID(norm), props)
}

func (d *Dispatcher) resolveTagRecord(ctx context.Context, input string) (domain.Record, string, error) {
	norm := domain.NormalizeTagName(input)
	if norm == "" {
		return domain.Record{}, "", errors.New("tag is required")
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "tag", ID: norm}); err == nil {
		return rec, cmp.Or(rec.StringProp("name"), norm), nil
	}
	if all, err := d.store.List(ctx, domain.Query{Kind: "tag"}); err == nil {
		for _, tg := range all {
			if strings.EqualFold(tg.StringProp("name"), norm) || strings.EqualFold(tg.ID, tagSlugID(norm)) {
				return tg, tg.StringProp("name"), nil
			}
		}
	}
	return domain.Record{}, norm, nil
}

func (d *Dispatcher) syncRecordTags(ctx context.Context, rec domain.Record, rawTags []string) (domain.Record, error) {
	unique := normalizeUniqueStrings(rawTags, domain.NormalizeTagName, true)
	var canon []string
	var tagRefs []domain.Ref
	for _, norm := range unique {
		tg, err := d.ensureTagRecord(ctx, norm, nil)
		if err != nil {
			return domain.Record{}, err
		}
		canon = append(canon, cmp.Or(tg.StringProp("name"), norm))
		tagRefs = append(tagRefs, tg.Ref())
	}
	sort.Strings(canon)
	if existingRels, err := d.store.Related(ctx, rec.Ref(), "tagged"); err == nil {
		want := map[domain.Ref]bool{}
		for _, tr := range tagRefs {
			want[tr] = true
		}
		for _, rel := range existingRels {
			if rel.Edge == "tagged" && rel.From == rec.Ref() && !want[rel.To] {
				_ = d.store.Unrelate(ctx, rel.From, "tagged", rel.To)
			}
		}
	}
	for _, tr := range tagRefs {
		_, _ = d.store.Relate(ctx, rec.Ref(), "tagged", tr, nil)
	}
	return d.store.SetProperty(ctx, rec.Ref(), "tags", canon)
}

func parseTagListArg(raw any) []string {
	if s, ok := raw.([]string); ok {
		return s
	}
	return normalizeUniqueStrings(parseStringListArg(raw), domain.NormalizeTagName, false)
}

func tagSlugID(name string) string {
	var b strings.Builder
	b.WriteString("tag-")
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func priorityRank(p string) int {
	ranks := []string{"p0", "p1", "p2", "p3"}
	if i := slices.Index(ranks, strings.ToLower(strings.TrimSpace(p))); i >= 0 {
		return i
	}
	return len(ranks)
}
