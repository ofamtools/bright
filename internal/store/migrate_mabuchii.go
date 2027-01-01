package store

import (
	"context"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// migrateBrightToMabuchii idempotently renames pre-Wave-B `bright` record IDs and
// markers in existing live databases to their `mabuchii` equivalents, preserving
// user customizations and state while preventing duplicate builtin bindings/rules.
func migrateBrightToMabuchii(ctx context.Context, s *Store) error {
	if err := migrateRecordID(ctx, s, dataVersionKind, "bright", dataVersionRef().ID, nil); err != nil {
		return err
	}
	if err := migrateSeedMarkers(ctx, s); err != nil {
		return err
	}
	if err := migrateReleaseQueue(ctx, s); err != nil {
		return err
	}
	if err := migrateOpenBindings(ctx, s); err != nil {
		return err
	}
	if err := migrateIgnoreRules(ctx, s); err != nil {
		return err
	}
	return migrateSetByValues(ctx, s)
}

func migrateRecordID(ctx context.Context, s *Store, kind, oldID, newID string, transform func(map[string]any)) error {
	oldRef := domain.Ref{Kind: kind, ID: oldID}
	oldRec, err := s.Get(ctx, oldRef)
	if err != nil {
		return lockedOut(err)
	}
	newRef := domain.Ref{Kind: kind, ID: newID}
	if _, err := s.Get(ctx, newRef); err != nil {
		if locked := lockedOut(err); locked != nil {
			return locked
		}
		props := maps.Clone(oldRec.Props)
		if props == nil {
			props = map[string]any{}
		}
		if transform != nil {
			transform(props)
		}
		if _, err := s.Create(ctx, kind, newID, props); lockedOut(err) != nil {
			return err
		}
	}
	if rels, err := s.Related(ctx, oldRef, ""); err == nil {
		for _, rel := range rels {
			from, to := rel.From, rel.To
			if from == oldRef {
				from = newRef
			}
			if to == oldRef {
				to = newRef
			}
			if from != to {
				if _, err := s.Relate(ctx, from, rel.Edge, to, rel.Meta); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	return lockedOut(s.Delete(ctx, oldRef))
}

func defaultReleaseQueueRename() (oldQ, newQ string) {
	def, ok := Default(domain.Ref{Kind: "setting", ID: "releases.queue"})
	if !ok {
		return "", ""
	}
	raw, _ := def.Value.(string)
	newQ = strings.TrimSpace(raw)
	if !strings.HasPrefix(newQ, "mabuchii-") {
		return "", ""
	}
	return "bright-" + strings.TrimPrefix(newQ, "mabuchii-"), newQ
}

func migrateSeedMarkers(ctx context.Context, s *Store) error {
	recs, err := s.List(ctx, domain.Query{Kind: "seed", IncludeArchived: true})
	if err != nil {
		return lockedOut(err)
	}
	const oldPrefix, newPrefix = "came-with-bright.", "came-with-mabuchii."
	oldQ, newQ := defaultReleaseQueueRename()
	for _, rec := range recs {
		suffix, ok := strings.CutPrefix(rec.ID, oldPrefix)
		if !ok {
			continue
		}
		if oldQ != "" && suffix == "queue."+oldQ {
			suffix = "queue." + newQ
		}
		if err := migrateRecordID(ctx, s, "seed", rec.ID, newPrefix+suffix, nil); err != nil {
			return err
		}
	}
	return nil
}

func migrateReleaseQueue(ctx context.Context, s *Store) error {
	oldQ, newQ := defaultReleaseQueueRename()
	if oldQ == "" || newQ == "" {
		return nil
	}
	if err := migrateRecordID(ctx, s, "queue", oldQ, newQ, nil); err != nil {
		return err
	}
	if setRec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: "releases.queue"}); err == nil {
		if setRec.StringProp("value") == oldQ {
			if _, err := s.SetProperty(ctx, setRec.Ref(), "value", newQ); lockedOut(err) != nil {
				return err
			}
		}
	}
	for _, kind := range []string{"queue_entry", "run", "release"} {
		recs, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
		if err != nil {
			if locked := lockedOut(err); locked != nil {
				return locked
			}
			continue
		}
		for _, rec := range recs {
			if rec.StringProp("queueId") == oldQ {
				if _, err := s.SetProperty(ctx, rec.Ref(), "queueId", newQ); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	return nil
}

func migrateOpenBindings(ctx context.Context, s *Store) error {
	defaults := allBuiltinBindings()
	var userUpdated map[string]bool
	loadedUpdated := false
	for _, m := range []struct{ oldID, newID, oldAct, newAct string }{
		{"spec.file.open_bright", "spec.file.open_mabuchii", "file.open_bright", "file.open_mabuchii"},
		{"spec.dir.open_bright", "spec.dir.open_mabuchii", "dir.open_bright", "dir.open_mabuchii"},
	} {
		if err := migrateRecordID(ctx, s, "binding", m.oldID, m.newID, func(props map[string]any) {
			if act, _ := props["action"].(string); act == m.oldAct {
				props["action"] = m.newAct
			}
			if seeded, _ := props["seeded"].(string); seeded != "" {
				return
			}
			def, ok := defaults[m.newID]
			if !ok {
				return
			}
			if !loadedUpdated {
				userUpdated, _ = s.userUpdatedEventIDs(ctx, "binding")
				loadedUpdated = true
			}
			oldKey, _ := props["key"].(string)
			if (oldKey != "" && oldKey != def.Key) || userUpdated[m.oldID] {
				props["seeded"] = def.Mark()
			}
		}); err != nil {
			return err
		}
	}
	bindings, err := s.List(ctx, domain.Query{Kind: "binding", IncludeArchived: true})
	if err != nil {
		return lockedOut(err)
	}
	for _, b := range bindings {
		switch b.StringProp("action") {
		case "file.open_bright":
			if _, err := s.SetProperty(ctx, b.Ref(), "action", "file.open_mabuchii"); lockedOut(err) != nil {
				return err
			}
		case "dir.open_bright":
			if _, err := s.SetProperty(ctx, b.Ref(), "action", "dir.open_mabuchii"); lockedOut(err) != nil {
				return err
			}
		}
	}
	return nil
}

func migrateIgnoreRules(ctx context.Context, s *Store) error {
	for _, m := range []struct{ oldID, newID, oldPat, newPat string }{
		{"ignore-bright-runs", "ignore-mabuchii-runs", "**/.local/share/bright/runs/**", "**/.local/share/mabuchii/runs/**"},
		{"ignore-bright-release-cache", "ignore-mabuchii-release-cache", "**/.cache/bright-release/**", "**/.cache/mabuchii-release/**"},
	} {
		if err := migrateRecordID(ctx, s, "ignore_rule", m.oldID, m.newID, func(props map[string]any) {
			if pat, _ := props["pattern"].(string); pat == m.oldPat {
				props["pattern"] = m.newPat
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func migrateSetByValues(ctx context.Context, s *Store) error {
	for kind, fields := range map[string][]string{
		"repo":     {"defaultBranchSetBy"},
		"worktree": {"workDoneSetBy", "mergedSetBy"},
	} {
		recs, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
		if err != nil {
			if locked := lockedOut(err); locked != nil {
				return locked
			}
			continue
		}
		for _, rec := range recs {
			patch := map[string]any{}
			for _, f := range fields {
				if rec.StringProp(f) == "bright" {
					patch[f] = SetByMabuchii
				}
			}
			if len(patch) > 0 {
				if _, err := s.Patch(ctx, rec.Ref(), patch); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	return nil
}
