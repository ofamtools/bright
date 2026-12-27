package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchTagAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "tag.list":
		tags, err := d.store.List(ctx, domain.Query{Kind: "tag", SortBy: "id"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d tag(s)", len(tags)), Data: tags}, nil

	case "tag.create":
		name := domain.NormalizeTagName(strArg(args, "name"))
		if name == "" {
			return Result{}, errors.New("tag name is required")
		}
		color := strArg(args, "color")
		if color == "" {
			color = "pink"
		}
		props := map[string]any{
			"name":        name,
			"color":       color,
			"description": strArg(args, "description"),
		}
		if pid := strArg(args, "defaultPipelineId"); pid != "" {
			props["defaultPipelineId"] = pid
		}
		if act := strArg(args, "defaultAction"); act != "" {
			props["defaultAction"] = act
		}
		rec, err := d.ensureTagRecord(ctx, name, props)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Tag #" + name, Done: rec}, nil

	case "tag.add":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		tagName := domain.NormalizeTagName(strArg(args, "tag"))
		if ref.IsZero() || tagName == "" {
			return Result{}, errors.New("kind, id, and tag are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		tagRec, err := d.ensureTagRecord(ctx, tagName, nil)
		if err != nil {
			return Result{}, err
		}
		canonName := tagRec.StringProp("name")
		if canonName == "" {
			canonName = tagName
		}
		nextTags := append(rec.Tags(), canonName)
		updated, err := d.syncRecordTags(ctx, rec, nextTags)
		if err != nil {
			return Result{}, err
		}
		if quoted := updated.MentionedTags(); domain.HasTagName(quoted, canonName) { // now it is meant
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
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		tagName := domain.NormalizeTagName(strArg(args, "tag"))
		if ref.IsZero() || tagName == "" {
			return Result{}, errors.New("kind, id, and tag are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		wantLower := strings.ToLower(tagName)
		var next []string
		for _, t := range rec.Tags() {
			if strings.ToLower(t) != wantLower {
				next = append(next, t)
			}
		}
		updated, err := d.syncRecordTags(ctx, rec, next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Removed #%s from %s", tagName, rec.Title()), Done: updated}, nil

	case "tag.set":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		if ref.IsZero() {
			return Result{}, errors.New("kind and id are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		rawTags := parseTagListArg(args["tags"])
		updated, err := d.syncRecordTags(ctx, rec, rawTags)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Set %d tag(s) on %s", len(updated.Tags()), rec.Title()),
			Done:     updated,
		}, nil

	case "tag.records":
		tagName, err := d.resolveTagName(ctx, strArg(args, "tag"))
		if err != nil {
			return Result{}, err
		}
		recs, err := d.store.List(ctx, domain.Query{
			Kind: strArg(args, "kind"),
			Tag:  tagName,
		})
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d record(s) tagged #%s", len(recs), tagName),
			Data:     recs,
		}, nil

	case "tag.run_action":
		tagRec, tagName, err := d.resolveTagRecord(ctx, strArg(args, "tag"))
		if err != nil {
			return Result{}, err
		}
		targetAction := strings.TrimSpace(strArg(args, "action"))
		defaultPipe := tagRec.StringProp("defaultPipelineId")
		if targetAction == "" {
			if act := strings.TrimSpace(tagRec.StringProp("defaultAction")); act != "" {
				targetAction = act
			} else if defaultPipe != "" {
				targetAction = "pipeline.run"
			}
		}
		if targetAction == "" {
			return Result{}, fmt.Errorf("specify --action or set defaultPipelineId/defaultAction on #%s", tagName)
		}

		kindFilter := strArg(args, "kind")
		if kindFilter == "" && (targetAction == "pipeline.run" || strings.HasPrefix(targetAction, "task.")) {
			kindFilter = "task"
		}
		recs, err := d.store.List(ctx, domain.Query{
			Kind: kindFilter,
			Tag:  tagName,
		})
		if err != nil {
			return Result{}, err
		}
		// Sort tasks by priority (p0 < p1 < p2 < p3) then order so queue unloading is deterministic!
		sort.SliceStable(recs, func(i, j int) bool {
			pi, pj := priorityRank(recs[i].StringProp("priority")), priorityRank(recs[j].StringProp("priority"))
			if pi != pj {
				return pi < pj
			}
			oi, oj := recs[i].IntProp("order"), recs[j].IntProp("order")
			if oi != oj {
				return oi < oj
			}
			return recs[i].CreatedAt.Before(recs[j].CreatedAt)
		})

		limit := intArg(args, "limit")
		if limit > 0 && len(recs) > limit {
			recs = recs[:limit]
		}
		if len(recs) == 0 {
			return Result{ActionID: actionID, Message: fmt.Sprintf("No records tagged #%s to process", tagName), Done: []any{}}, nil
		}

		removeAfter := boolArg(args, "removeTagAfter", false)
		extraArgs := jsonMapArg(args, "args")
		spec, _ := d.catalog.Get(targetAction)

		results := make([]map[string]any, 0, len(recs))
		succeeded := 0
		for _, rec := range recs {
			callArgs := map[string]any{}
			for k, v := range extraArgs {
				callArgs[k] = v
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
				callArgs["kind"] = rec.Kind
				callArgs["id"] = rec.ID
			default:
				if _, ok := callArgs["id"]; !ok {
					callArgs["id"] = rec.ID
				}
			}

			res, execErr := d.Execute(ctx, targetAction, callArgs)
			entry := map[string]any{
				"ref":    rec.Ref().String(),
				"title":  rec.Title(),
				"action": targetAction,
			}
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
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Ran %s on %d/%d record(s) tagged #%s", targetAction, succeeded, len(recs), tagName),
			Done:     results,
		}, nil
	}
	return Result{}, fmt.Errorf("unknown tag action %q", actionID)
}

func (d *Dispatcher) ensureTagRecord(ctx context.Context, name string, extraProps map[string]any) (domain.Record, error) {
	norm := domain.NormalizeTagName(name)
	if norm == "" {
		return domain.Record{}, errors.New("empty tag name")
	}
	// Check existing tags case-insensitively first (by name or ID).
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
	id := tagSlugID(norm)
	props := map[string]any{
		"name":  norm,
		"color": "pink",
	}
	for k, v := range extraProps {
		props[k] = v
	}
	return d.store.Upsert(ctx, "tag", id, props)
}

func (d *Dispatcher) resolveTagName(ctx context.Context, input string) (string, error) {
	_, name, err := d.resolveTagRecord(ctx, input)
	return name, err
}

func (d *Dispatcher) resolveTagRecord(ctx context.Context, input string) (domain.Record, string, error) {
	norm := domain.NormalizeTagName(input)
	if norm == "" {
		return domain.Record{}, "", errors.New("tag is required")
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "tag", ID: norm}); err == nil {
		name := rec.StringProp("name")
		if name == "" {
			name = norm
		}
		return rec, name, nil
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

// syncRecordTags persists both the sorted unique `tags` property and canonical `tagged`
// relations on `rec` so graph queries, Data Explorer, Forms, and Store.List stay 100% consistent.
func (d *Dispatcher) syncRecordTags(ctx context.Context, rec domain.Record, rawTags []string) (domain.Record, error) {
	seen := map[string]bool{}
	var canon []string
	var tagRefs []domain.Ref
	for _, raw := range rawTags {
		norm := domain.NormalizeTagName(raw)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if seen[key] {
			continue
		}
		seen[key] = true
		tg, err := d.ensureTagRecord(ctx, norm, nil)
		if err != nil {
			return domain.Record{}, err
		}
		name := tg.StringProp("name")
		if name == "" {
			name = norm
		}
		canon = append(canon, name)
		tagRefs = append(tagRefs, tg.Ref())
	}
	sort.Strings(canon)

	// Remove stale `tagged` relations, then add current ones.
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
	switch t := raw.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s := domain.NormalizeTagName(domain.FormatValue(v)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := domain.NormalizeTagName(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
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
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "p0":
		return 0
	case "p1":
		return 1
	case "p2":
		return 2
	case "p3":
		return 3
	default:
		return 4
	}
}
