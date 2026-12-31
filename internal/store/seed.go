package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/harnesses"
)

// SeedDefaults ensures every built-in first-class noun, harness, minor mode,
// theme, and setting exists in the store as inspectable, editable data.
// Existing records are preserved so user edits are never overwritten.
func SeedDefaults(ctx context.Context, s *Store) error {
	for _, n := range slices.Concat(nounsInFiles(), []domain.NounSchema{checkInNoun(), dataVersionNoun()}) {
		if n.Kind == "decision" {
			continue
		}
		props := map[string]any{
			"title": n.Plural, "labelProp": n.EffectiveLabelProp(), "plural": n.Plural, "icon": n.Icon, "color": n.Color,
			"description": n.Description, "minorMode": n.MinorMode, "parentProp": n.ParentProp, "columns": n.Columns, "properties": n.Properties,
		}
		if n.OpensOn != "" {
			props[domain.OpensOnProp] = n.OpensOn
		}
		if len(n.Also) > 0 {
			props["also"] = n.Also
		}
		if err := ensure(ctx, s, "noun", n.Kind, props); err != nil {
			return err
		}
	}

	if err := errors.Join(ensureRecordsInFiles(ctx, s), seedMissingLabels(ctx, s), seedFolderLists(ctx, s), seedPlaceTypes(ctx, s), seedRunProperties(ctx, s), seedStepCheckIns(ctx, s), seedTypingAtWork(ctx, s)); err != nil {
		return err
	}
	if err := seedTaskBodies(ctx, s); err != nil {
		return err
	}
	if err := seedViews(ctx, s); err != nil {
		return err
	}

	// Non-destructively upgrade legacy builtin `spec.turn.toggle_star` (f -> universal `*` via record.toggle_star)
	// so existing databases never clash with `f` (turn.cycle_view).
	if oldStar, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.turn.toggle_star"}); err == nil {
		if oldStar.BoolProp("builtin") && oldStar.StringProp("key") == "f" {
			if err := lockedOut(s.Delete(ctx, oldStar.Ref())); err != nil {
				return err
			}
		}
	}
	// Non-destructively retire legacy builtin `y` (record.duplicate) and migrate legacy
	// builtin `p` bindings so `y y` (copy) and `p` (paste) work cleanly on existing databases.
	if oldDup, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.record.duplicate"}); err == nil {
		if oldDup.BoolProp("builtin") && oldDup.StringProp("key") == "y" {
			if err := lockedOut(s.Delete(ctx, oldDup.Ref())); err != nil {
				return err
			}
		}
	}
	for _, mig := range []struct {
		id     string
		oldKey string
		newKey string
	}{
		{"spec.task.run_pipeline", "p", "r"},
		{"spec.pane.send", "p", "r"},
		{"spec.feed.pick_task", "p", "K"},
		{"bind.feed.empty.pick_task", "p", "K"},
		{"spec.video.play", "p", "o"},
		{"spec.pomodoro.pause", "p", "P"},
	} {
		if bRec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: mig.id}); err == nil {
			if bRec.BoolProp("builtin") && bRec.StringProp("key") == mig.oldKey {
				if _, err := s.SetProperty(ctx, bRec.Ref(), "key", mig.newKey); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	if bRec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.lane.archive_finished"}); err == nil && bRec.BoolProp("builtin") && bRec.StringProp("when") == "page==pipelines" {
		if _, err := s.SetProperty(ctx, bRec.Ref(), "when", "page==lanes || page==pipelines"); lockedOut(err) != nil {
			return err
		}
	}
	if _, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_scroll_margin"}); err == nil {
		if err := lockedOut(s.Delete(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_scroll_margin"})); err != nil {
			return err
		}
	}
	if err := errors.Join(renameActions(ctx, s), renameLabels(ctx, s)); err != nil {
		return err
	}
	// Non-destructively ensure existing `noun:pane` records expose `parentProp: "parentId"`.
	if paneNoun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "pane"}); err == nil && paneNoun.StringProp("parentProp") == "" {
		patch := map[string]any{"parentProp": "parentId"}
		sc := paneNoun.NounSchema()
		if _, hasParent := sc.PropertySpec("parentId"); !hasParent {
			if rawProps, ok := paneNoun.Props["properties"].([]any); ok {
				patch["properties"] = append(rawProps, domain.PropertySpec{Name: "parentId", Type: domain.PropRef, TargetKind: "pane"})
			}
		}
		if _, err := s.Patch(ctx, paneNoun.Ref(), patch); lockedOut(err) != nil {
			return err
		}
	}

	// Non-destructively ensure `projectId` exists on `noun:task` and `noun:pane`, and `dirs` exists on `noun:project`.
	var locked error
	ensureNounProp := func(nounID string, spec map[string]any) {
		if locked != nil {
			return
		}
		nRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: nounID})
		if err != nil {
			return
		}
		propName, _ := spec["name"].(string)
		if _, has := nRec.NounSchema().PropertySpec(propName); has {
			return
		}
		if rawProps, ok := nRec.Props["properties"].([]any); ok {
			_, err := s.Patch(ctx, nRec.Ref(), map[string]any{"properties": append(rawProps, spec)})
			locked = lockedOut(err)
		}
	}
	ensureNounProp("task", map[string]any{"name": "projectId", "type": string(domain.PropRef), "targetKind": "project"})
	ensureNounProp("task", map[string]any{"name": "spacer", "type": string(domain.PropBool), "default": false})
	ensureNounProp("checklist", map[string]any{"name": "itemOrder", "type": string(domain.PropJSON), "description": "Optional explicit item ordering (task IDs); items not listed append by creation time"})
	ensureNounProp("pane", map[string]any{"name": "projectId", "type": string(domain.PropRef), "targetKind": "project"})
	ensureNounProp("pane", map[string]any{"name": "laneId", "type": string(domain.PropRef), "targetKind": "lane"})
	ensureNounProp("turn", map[string]any{"name": "laneId", "type": string(domain.PropRef), "targetKind": "lane"})
	ensureNounProp("project", map[string]any{"name": "dirs", "type": string(domain.PropJSON), "listOf": domain.ListOfFolders})
	ensureNounProp("noun", map[string]any{"name": "views", "type": string(domain.PropJSON)})
	ensureNounProp("noun", map[string]any{"name": "showView", "type": string(domain.PropRef), "targetKind": "view"})
	ensureNounProp("page", map[string]any{"name": "showView", "type": string(domain.PropRef), "targetKind": "view"})
	ensureNounProp("page", map[string]any{"name": "showViews", "type": string(domain.PropJSON)})
	ensureNounProp("question", map[string]any{"name": "questionKind", "type": string(domain.PropEnum), "options": []string{"for_me", "my_question"}, "default": "my_question"})
	ensureNounProp("question", map[string]any{"name": "batchId", "type": string(domain.PropString)})
	ensureNounProp("question", map[string]any{"name": "batchTitle", "type": string(domain.PropString)})
	ensureNounProp("question", map[string]any{"name": "batchIndex", "type": string(domain.PropInt)})
	ensureNounProp("question", map[string]any{"name": "batchTotal", "type": string(domain.PropInt)})
	ensureNounProp("question", map[string]any{"name": "laneId", "type": string(domain.PropRef), "targetKind": "lane"})
	ensureNounProp("scope", map[string]any{"name": "tagMatch", "type": string(domain.PropEnum), "options": []string{"any", "all"}, "default": "any"})
	ensureNounProp("lane", map[string]any{"name": "orchestratorPaneId", "type": string(domain.PropRef), "targetKind": "pane"})
	ensureNounProp("lane", map[string]any{"name": "wave", "type": string(domain.PropString)})
	ensureNounProp("lane", map[string]any{"name": "feature", "type": string(domain.PropString)})
	ensureNounProp("pipeline", map[string]any{"name": "useWorktree", "type": string(domain.PropBool)})
	ensureNounProp("run", map[string]any{"name": "useWorktree", "type": string(domain.PropBool)})
	ensureNounProp("run", map[string]any{"name": "worktreeId", "type": string(domain.PropRef), "targetKind": "worktree"})
	ensureNounProp("run", map[string]any{"name": "worktreePath", "type": string(domain.PropDir)})
	ensureNounProp("run", map[string]any{"name": "branch", "type": string(domain.PropString)})
	ensureNounProp("setting", map[string]any{"name": "pages", "type": string(domain.PropJSON), "listOf": "page", "description": "Pages where this setting appears in Contextual Settings (g ,)."})
	if locked != nil {
		return locked
	}
	if err := seedDefaultPromptLinks(ctx, s); err != nil {
		return err
	}

	// Non-destructively remove legacy hardcoded `default: "claude"` on `harness` properties
	// of `noun:task` and `noun:schedule` so new records inherit `setting:agent.default_harness`.
	for _, nounID := range []string{"task", "schedule"} {
		if nRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: nounID}); err == nil {
			if rawProps, ok := nRec.Props["properties"].([]any); ok {
				changed := false
				for _, item := range rawProps {
					if m, ok := item.(map[string]any); ok && m["name"] == "harness" && m["default"] == "claude" {
						delete(m, "default")
						changed = true
					}
				}
				if changed {
					if _, err := s.Patch(ctx, nRec.Ref(), map[string]any{"properties": rawProps}); lockedOut(err) != nil {
						return err
					}
				}
			}
		}
	}

	for _, b := range catalog.BuiltinBindings() {
		if err := ensure(ctx, s, "binding", b.ID, map[string]any{
			"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When,
			"label": b.Label, "args": b.Args, "priority": b.Priority, "enabled": true, "builtin": true,
		}); err != nil {
			return err
		}
	}

	// Seed every catalog action default binding as a real inspectable/rebindable `binding` record
	// using the exact `"spec." + spec.ID` key that keymap.Resolver deduplicates on.
	for _, spec := range catalog.BuiltinActions() {
		b, ok := spec.Binding()
		if !ok {
			continue
		}
		if err := ensure(ctx, s, "binding", b.ID, map[string]any{
			"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When,
			"label": b.Label, "priority": b.Priority, "enabled": true, "builtin": true,
		}); err != nil {
			return err
		}
	}

	for id, props := range defaultHarnesses() {
		if err := ensure(ctx, s, "harness", id, props); err != nil {
			return err
		}
	}

	for id, props := range modesInFiles() {
		if err := ensure(ctx, s, "mode", id, props); err != nil {
			return err
		}
		if wantWhen, ok := props["when"].(string); ok && wantWhen != "" {
			if cur, err := s.Get(ctx, domain.Ref{Kind: "mode", ID: id}); err == nil && cur.StringProp("when") == "" {
				if _, err := s.SetProperty(ctx, cur.Ref(), "when", wantWhen); lockedOut(err) != nil {
					return err
				}
			}
		}
	}

	for id, props := range themesInFiles() {
		if err := ensure(ctx, s, "theme", id, props); err != nil {
			return err
		}
	}

	for id, props := range allSettings() {
		if err := ensure(ctx, s, "setting", id, props); err != nil {
			return err
		}
		// Non-destructively attach missing UI widget/type metadata and pages to existing settings
		// without ever overwriting the user's saved `value`.
		if cur, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
			patch := map[string]any{}
			for _, metaKey := range append(domain.ValueSpecProps(), "pages") {
				if want, ok := props[metaKey]; ok {
					if _, exists := cur.Props[metaKey]; !exists {
						patch[metaKey] = want
					}
				}
			}
			if len(patch) > 0 {
				if _, err := s.Patch(ctx, cur.Ref(), patch); lockedOut(err) != nil {
					return err
				}
			}
		}
	}

	for _, fm := range domain.DefaultFilterModeRecords() {
		if err := ensure(ctx, s, "filter_mode", fm.ID, fm.Props); err != nil {
			return err
		}
	}

	if err := seedPipelines(ctx, s); err != nil {
		return err
	}

	// One-time non-destructive starter batch tracked by first-class `seed:starter-defaults-v1`
	// so user edits or deletions of starter tags, rules, and templates are never resurrected.
	if _, err := ApplySeedBatchOnce(ctx, s, "starter-defaults-v1", "Starter Tags, Rules & Templates", "1", func() (int, error) {
		total, err := seedStarterRecordsInFiles(ctx, s)
		if err != nil {
			return total, err
		}
		n, err := seedPipelineTags(ctx, s)
		return total + n, err
	}); err != nil {
		return err
	}
	if err := errors.Join(seedLateDefaults(ctx, s), seedWorkQueues(ctx, s), migrateChecklistItems(ctx, s), migrateTaskOrderOutOfProps(ctx, s)); err != nil {
		return err
	}
	if err := s.BackfillRefRelations(ctx); err != nil {
		return err
	}
	return s.finishSeedDefaults(ctx)
}

func seedDefaultPromptLinks(ctx context.Context, s *Store) error {
	for _, link := range []struct {
		nounID   string
		promptID string
	}{
		{"task", "prompt-summary-task"},
		{"pane", "prompt-summary-pane"},
		{"turn", "prompt-summary-turn"},
	} {
		_, err := s.Relate(ctx,
			domain.Ref{Kind: "noun", ID: link.nounID},
			"summary_prompt",
			domain.Ref{Kind: "prompt", ID: link.promptID},
			nil,
		)
		if lockedOut(err) != nil {
			return err
		}
	}
	return nil
}

// Upgrade only legacy schemas. Write the labelProp marker last so an
// interrupted seed can resume without overwriting edits or explicit blanks.
func seedMissingLabels(ctx context.Context, s *Store) error {
	nouns, err := s.List(ctx, domain.Query{Kind: "noun"})
	if err != nil {
		return err
	}
	for _, n := range nouns {
		if _, declared := n.Props["labelProp"]; declared {
			continue
		}
		schema := n.NounSchema()
		records, err := s.List(ctx, domain.Query{Kind: schema.Kind})
		if err != nil {
			return err
		}
		for _, rec := range records {
			if _, ok := rec.Prop(schema.LabelProp); ok {
				continue
			}
			patch := map[string]any{schema.LabelProp: rec.DerivedLabel(), "updatedAt": rec.UpdatedAt.UTC().Format(time.RFC3339Nano)}
			if _, err := s.Patch(ctx, rec.Ref(), patch); err != nil {
				return err
			}
		}
		if _, err := s.Patch(ctx, n.Ref(), schema.LabelSchemaDefaults(n)); err != nil {
			return err
		}
	}
	return nil
}

// seedTaskBodies non-destructively ensures `noun:task` exposes the `body` text
// property and backfills existing long-titled tasks so full text lives in `body`
// while `title` holds a clean ellipsized single-line label.
func seedTaskBodies(ctx context.Context, s *Store) error {
	if taskNoun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "task"}); err == nil {
		sc := taskNoun.NounSchema()
		if _, hasBody := sc.PropertySpec("body"); !hasBody {
			if rawProps, ok := taskNoun.Props["properties"].([]any); ok {
				bodySpec := map[string]any{"name": "body", "type": string(domain.PropText)}
				inserted := make([]any, 0, len(rawProps)+1)
				added := false
				for _, item := range rawProps {
					inserted = append(inserted, item)
					if !added {
						if m, ok := item.(map[string]any); ok && m["name"] == "title" {
							inserted = append(inserted, bodySpec)
							added = true
						}
					}
				}
				if !added {
					inserted = append(inserted, bodySpec)
				}
				if _, err := s.Patch(ctx, taskNoun.Ref(), map[string]any{"properties": inserted}); err != nil {
					return err
				}
			}
		}
	}

	tasks, err := s.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		return err
	}
	for _, tk := range tasks {
		rawTitle := tk.StringProp("title")
		if !domain.IsLongTaskTitle(rawTitle) || strings.TrimSpace(tk.StringProp("body")) != "" {
			continue
		}
		patch := map[string]any{
			"title":     domain.CompactTaskTitle(rawTitle),
			"body":      rawTitle,
			"updatedAt": tk.UpdatedAt.UTC().Format(time.RFC3339),
		}
		if _, err := s.Patch(ctx, tk.Ref(), patch); err != nil {
			return err
		}
	}
	return nil
}

func ensure(ctx context.Context, s *Store, kind, id string, props map[string]any) error {
	_, err := ensureCounted(ctx, s, kind, id, props)
	return err
}

func ensureCounted(ctx context.Context, s *Store, kind, id string, props map[string]any) (bool, error) {
	_, err := s.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	_, err = s.Create(ctx, kind, id, props)
	if err != nil {
		return false, err
	}
	return true, nil
}

func defaultNouns() []domain.NounSchema { return nounsInFiles() }

func defaultHarnesses() map[string]map[string]any {
	list := harnesses.Runnable()
	out := make(map[string]map[string]any, len(list))
	for _, h := range list {
		props := map[string]any{
			"title":            h.Title,
			"binary":           h.Binary,
			"model":            h.Model,
			"effort":           h.Effort,
			"mode":             h.Mode,
			"interactiveArgs":  h.InteractiveArgs,
			"batchArgs":        h.BatchArgs,
			"description":      h.Description,
			domain.KeepsTyping: h.KeepsTypingAtWork,
		}
		if hooks := h.HookProps(); hooks != nil {
			props["hooks"] = hooks
		}
		if tf := h.TranscriptProps(); tf != nil {
			props["transcriptFormat"] = tf
		}
		if len(h.SkillDirs) > 0 {
			props["skillDirs"] = h.SkillDirs
		}
		if tc := h.ToolCategoryProps(); tc != nil {
			props["toolCategories"] = tc
		}
		out[h.ID] = props
	}
	return out
}
