package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"bright/internal/catalog"
	"bright/internal/domain"
)

// SeedDefaults ensures every built-in first-class noun, harness, minor mode,
// theme, and setting exists in the store as inspectable, editable data.
// Existing records are preserved so user edits are never overwritten.
func SeedDefaults(ctx context.Context, s *Store) error {
	for _, n := range slices.Concat(defaultNouns(), []domain.NounSchema{messageNoun(), changeNoun(), topicNoun(), systemSourceNoun(), dataVersionNoun()}, queueNouns()) {
		if err := ensure(ctx, s, "noun", n.Kind, map[string]any{
			"title":       n.Plural,
			"labelProp":   n.EffectiveLabelProp(),
			"plural":      n.Plural,
			"icon":        n.Icon,
			"color":       n.Color,
			"description": n.Description,
			"minorMode":   n.MinorMode,
			"parentProp":  n.ParentProp,
			"columns":     n.Columns,
			"properties":  n.Properties,
		}); err != nil {
			return err
		}
	}

	if err := errors.Join(seedSystemSources(ctx, s), seedMissingLabels(ctx, s), seedFolderLists(ctx, s), seedRunProperties(ctx, s)); err != nil {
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
	if err := renameLabels(ctx, s); err != nil {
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
	ensureNounProp("run", map[string]any{"name": "worktreePath", "type": string(domain.PropPath)})
	ensureNounProp("run", map[string]any{"name": "branch", "type": string(domain.PropString)})
	if locked != nil {
		return locked
	}
	if err := seedDefaultPrompts(ctx, s); err != nil {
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
		if strings.TrimSpace(spec.DefaultKey) == "" {
			continue
		}
		mode := spec.Mode
		if mode == "" {
			mode = "normal"
		}
		label := spec.ShortLabel
		if label == "" {
			label = spec.Title
		}
		prio := 10
		if strings.HasPrefix(mode, "minor.") {
			prio = 60
		}
		if err := ensure(ctx, s, "binding", "spec."+spec.ID, map[string]any{
			"key":      spec.DefaultKey,
			"mode":     mode,
			"action":   spec.ID,
			"when":     spec.When,
			"label":    label,
			"priority": prio,
			"enabled":  true,
			"builtin":  true,
		}); err != nil {
			return err
		}
	}

	for id, props := range defaultHarnesses() {
		if err := ensure(ctx, s, "harness", id, props); err != nil {
			return err
		}
	}

	for id, props := range defaultProfiles() {
		if err := ensure(ctx, s, "profile", id, props); err != nil {
			return err
		}
	}

	for id, props := range withMessageMode(defaultMinorModes()) {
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

	for id, props := range withQueueTheme(defaultThemes()) {
		if err := ensure(ctx, s, "theme", id, props); err != nil {
			return err
		}
	}

	for id, props := range allSettings() {
		if err := ensure(ctx, s, "setting", id, props); err != nil {
			return err
		}
		// Non-destructively attach missing UI widget/type metadata to existing settings
		// without ever overwriting the user's saved `value`.
		if cur, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
			patch := map[string]any{}
			for _, metaKey := range domain.ValueSpecProps() {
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

	// Default first-class customizable Pomodoro timer (starts stopped; start via `pomodoro.start` or Config/Data)
	if err := ensure(ctx, s, "pomodoro", "pomo-default", map[string]any{
		"title":           "Deep Work Session",
		"state":           "stopped",
		"focusMinutes":    25,
		"breakMinutes":    5,
		"remainingSec":    1500,
		"cyclesCompleted": 0,
		"focusBg":         "#0D1B17",
		"focusAccent":     "#34D399",
		"breakBg":         "#1D160F",
		"breakAccent":     "#F59E0B",
		"pausedBg":        "#1B1526",
	}); err != nil {
		return err
	}

	// Default recurring Daily Today & Turn Progress Sweep schedule
	if err := ensure(ctx, s, "schedule", "sched-today-sweep", map[string]any{
		"title":        "Today Progress & Turn Sweep",
		"kind":         "loop",
		"action":       "today.sweep",
		"everySeconds": 300,
		"enabled":      true,
		"runCount":     0,
		"maxRuns":      0,
		"nextRunAt":    time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339),
		"lastStatus":   "ready",
		"description":  "Sweeps unswept turns created/updated today once each and refreshes Today task progress updates & detailed checklists.",
	}); err != nil {
		return err
	}

	// Default reusable pipelines (available in normal mode — run on any task via `p`)
	if err := seedDefaultPipelines(ctx, s); err != nil {
		return err
	}

	// One-time non-destructive starter batch tracked by first-class `seed:starter-defaults-v1`
	// so user edits or deletions of starter tags, rules, and templates are never resurrected.
	if _, err := ApplySeedBatchOnce(ctx, s, "starter-defaults-v1", "Starter Tags, Rules & Templates", "1", func() (int, error) {
		total := 0
		n, err := seedDefaultRules(ctx, s)
		if err != nil {
			return total, err
		}
		total += n
		n, err = seedDefaultProviderUsageAndIntegrations(ctx, s)
		if err != nil {
			return total, err
		}
		total += n
		n, err = seedDefaultTags(ctx, s)
		if err != nil {
			return total, err
		}
		total += n
		return total, nil
	}); err != nil {
		return err
	}
	if err := seedLateDefaults(ctx, s); err != nil {
		return err
	}
	if err := s.BackfillRefRelations(ctx); err != nil {
		return err
	}
	return s.finishSeedDefaults(ctx)
}

func seedDefaultTags(ctx context.Context, s *Store) (int, error) {
	tags := []struct {
		id    string
		props map[string]any
	}{
		{
			id: "tag-queue-tdd",
			props: map[string]any{
				"name":              "queue:tdd",
				"color":             "violet",
				"description":       "Queue for the 7-Step TDD & Hill-Climbing pipeline",
				"defaultPipelineId": "pipe-tdd-7step",
			},
		},
		{
			id: "tag-queue-quick",
			props: map[string]any{
				"name":              "queue:quick",
				"color":             "cyan",
				"description":       "Queue for quick single-agent delegation",
				"defaultPipelineId": "pipe-delegate",
			},
		},
		{
			id: "tag-ai",
			props: map[string]any{
				"name":        "ai",
				"color":       "cyan",
				"description": "Auto-applied to AI agent panes, turns, and prompts",
			},
		},
		{
			id: "tag-urgent",
			props: map[string]any{
				"name":        "urgent",
				"color":       "rose",
				"description": "High-priority item requiring immediate attention",
			},
		},
		{
			id: "tag-today",
			props: map[string]any{
				"name":        "today",
				"color":       "amber",
				"description": "Committed for today's focus queue",
			},
		},
		{
			id: "tag-review",
			props: map[string]any{
				"name":        "review",
				"color":       "emerald",
				"description": "Ready for human review or QA sign-off",
			},
		},
		{
			id: "tag-blocked",
			props: map[string]any{
				"name":        "blocked",
				"color":       "rose",
				"description": "Blocked on external input or dependency",
			},
		},
	}
	created := 0
	for _, tg := range tags {
		added, err := ensureCounted(ctx, s, "tag", tg.id, tg.props)
		if err != nil {
			return created, err
		}
		if added {
			created++
		}
	}
	return created, nil
}

func seedDefaultPipelines(ctx context.Context, s *Store) error {
	tddSteps := []map[string]any{
		{
			"id": "s1-spec", "name": "Spec & Design", "kind": "agent", "harness": "antigravity",
			"prompt": "Write zero-ambiguity spec with disjoint ownedGlobs, all UI states (empty/loading/populated/error/esc), wiring map, and observable acceptance criteria for {{taskTitle}} ({{taskId}}).",
		},
		{
			"id": "s2-tdd", "name": "Red TDD Contract", "kind": "agent", "harness": "claude",
			"prompt": "Translate acceptance criteria for {{taskTitle}} ({{taskId}}) into deterministic failing behavioral + keystroke tests before production code. Emit lockedFiles[] manifest.",
		},
		{
			"id": "s3-impl", "name": "Hill-Climb Impl", "kind": "agent", "harness": "codex",
			"prompt": "Implement the current task and all of its subtasks for {{taskTitle}} ({{taskId}}) strictly inside ownedGlobs until all locked contract tests turn green. Mark each subtask done via bright/MCP as you finish it. Never modify lockedFiles[].",
		},
		{
			"id": "s4-gate", "name": "Affected Tests & UX Gate", "kind": "shell",
			"command": "go vet ./... && go test -count=1 ./internal/archtest ./internal/keymap ./internal/render",
		},
		{
			"id": "s5-qa", "name": "1-by-1 QA Checklist", "kind": "gate",
			"expect": "APPROVE",
			"prompt": "Verify trial binary 1-by-1 QA checklist (How-to-Get-There, What-to-Test, Expected Result, 8 UX checks). Press a to approve & continue to Arch Review.",
		},
		{
			"id": "s6-review", "name": "Arch Review", "kind": "agent", "harness": "antigravity",
			"prompt": "Strictly read-only 8-point architecture & encapsulation review of {{taskTitle}} ({{taskId}}) diff. Emit ACCEPT or REVISE with Before/After fixes.",
		},
		{
			"id": "s7-land", "name": "Conflict-Safe Merge", "kind": "record",
			"action": "task.complete",
			"args":   map[string]any{"id": "{{taskId}}", "cascadeSubtasks": true},
		},
	}
	if err := ensure(ctx, s, "pipeline", "pipe-tdd-7step", map[string]any{
		"title":       "OFAM 7-Step TDD & Hill-Climbing Pipeline",
		"description": "Reusable template: Spec -> Red TDD -> Hill-Climb -> Affected Tests/UX Gate -> 1-by-1 QA -> Arch Review -> Merge.",
		"status":      "ready",
		"steps":       tddSteps,
	}); err != nil {
		return err
	}
	for i, stp := range tddSteps {
		stepID, _ := stp["id"].(string)
		fullStepID := "step-tdd-" + stepID
		if err := ensure(ctx, s, "step", fullStepID, map[string]any{
			"name":     stp["name"],
			"title":    stp["name"],
			"stepKind": stp["kind"],
			"harness":  stp["harness"],
			"prompt":   stp["prompt"],
			"command":  stp["command"],
			"expect":   stp["expect"],
			"action":   stp["action"],
			"args":     stp["args"],
		}); err != nil {
			return err
		}
		if err := ensureHasStep(ctx, s, "pipe-tdd-7step", fullStepID, (i+1)*10); err != nil {
			return err
		}
	}

	delegateSteps := []map[string]any{
		{
			"id": "d1-start", "name": "Mark Task In Progress", "kind": "record",
			"action": "record.set",
			"args":   map[string]any{"kind": "task", "id": "{{taskId}}", "key": "status", "value": "in_progress"},
		},
		{
			"id": "d2-agent", "name": "Dispatch Agent", "kind": "agent",
			"prompt": "Work on task: {{taskTitle}} ({{taskId}}). Review notes and subtasks below, implement cleanly, verify with tests, and summarize results.",
		},
	}
	if err := ensure(ctx, s, "pipeline", "pipe-delegate", map[string]any{
		"title":       "Delegate to Agent (Quick)",
		"description": "Reusable 2-step template: mark the chosen task in_progress and launch an agent pane with its full subtask tree.",
		"status":      "ready",
		"steps":       delegateSteps,
	}); err != nil {
		return err
	}
	for i, stp := range delegateSteps {
		stepID, _ := stp["id"].(string)
		fullStepID := "step-del-" + stepID
		if err := ensure(ctx, s, "step", fullStepID, map[string]any{
			"name":     stp["name"],
			"title":    stp["name"],
			"stepKind": stp["kind"],
			"harness":  stp["harness"],
			"prompt":   stp["prompt"],
			"action":   stp["action"],
			"args":     stp["args"],
		}); err != nil {
			return err
		}
		if err := ensureHasStep(ctx, s, "pipe-delegate", fullStepID, (i+1)*10); err != nil {
			return err
		}
	}

	// Standalone reusable PR steps (attachable to any pipeline via `A` / pipeline.attach_step):
	// 1) Create Draft PR (invokes bright `pr.create` action directly!)
	if err := ensure(ctx, s, "step", "step-pr-create", map[string]any{
		"name":     "Create Draft PR",
		"title":    "Create Draft PR",
		"stepKind": "record",
		"action":   "pr.create",
		"args": map[string]any{
			"title":  "{{taskTitle}}",
			"draft":  true,
			"taskId": "{{taskId}}",
		},
	}); err != nil {
		return err
	}
	// 2) Babysit PR CI -> Mark Ready & Request Reviewers (deterministic `pr.babysit` action!)
	if err := ensure(ctx, s, "step", "step-pr-babysit", map[string]any{
		"name":     "Babysit PR CI",
		"title":    "Babysit PR CI",
		"stepKind": "record",
		"action":   "pr.babysit",
		"args": map[string]any{
			"readyOnGreen": true,
		},
	}); err != nil {
		return err
	}
	return nil
}

func ensureHasStep(ctx context.Context, s *Store, pipeID, stepID string, order int) error {
	pipeRef := domain.Ref{Kind: "pipeline", ID: pipeID}
	stepRef := domain.Ref{Kind: "step", ID: stepID}
	rels, _ := s.Related(ctx, pipeRef, "has_step")
	for _, r := range rels {
		if r.From == pipeRef && r.To == stepRef {
			return nil
		}
	}
	_, err := s.Relate(ctx, pipeRef, "has_step", stepRef, map[string]any{"order": order})
	return err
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

func defaultNouns() []domain.NounSchema {
	return []domain.NounSchema{
		{
			Kind:        "project",
			LabelProp:   "title",
			Plural:      "Projects",
			Icon:        "◈",
			Color:       "cyan",
			Description: "First-class projects with custom icon, color, and theme, linked many-to-many with tasks, links, docs, and any artifact.",
			MinorMode:   "minor.project",
			Columns:     []string{"title", "icon", "color", "themeId", "status"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "icon", Type: domain.PropString, Default: "◈"},
				{Name: "color", Type: domain.PropEnum, Options: domain.ProjectColorOptions()},
				{Name: "themeId", Type: domain.PropRef, TargetKind: "theme"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "paused", "done"}, Default: "active"},
				{Name: "description", Type: domain.PropText},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "dirs", Type: domain.PropJSON, ListOf: domain.ListOfFolders},
			},
		},
		{
			Kind:        "dir",
			LabelProp:   "title",
			Plural:      "Directories",
			Icon:        "⊞",
			Color:       "amber",
			Description: "Working directories and filesystem folders assigned to projects (including inherited pane working directories).",
			MinorMode:   "minor.dir",
			Columns:     []string{"title", "path", "projectId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "description", Type: domain.PropText},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			},
		},
		{
			Kind:        "context",
			LabelProp:   "title",
			Plural:      "Context Items",
			Icon:        "❖",
			Color:       "cyan",
			Description: "Saved project and task context items (notes, instructions, files, URLs, snippets, commands, references) fetched by agents.",
			MinorMode:   "minor.context",
			Columns:     []string{"title", "contextKind", "projectId", "pinned"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "contextKind", Type: domain.PropEnum, Options: []string{"note", "instruction", "file", "url", "snippet", "command", "reference"}, Default: "note"},
				{Name: "body", Type: domain.PropText},
				{Name: "path", Type: domain.PropPath},
				{Name: "url", Type: domain.PropURL},
				{Name: "pinned", Type: domain.PropBool, Default: false},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "archived"}, Default: "active"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "sourceRef", Type: domain.PropString},
				{Name: "sourceProp", Type: domain.PropString},
			},
		},
		{
			Kind:        "lane",
			LabelProp:   "title",
			Plural:      "Lanes",
			Icon:        "∥",
			Color:       "cyan",
			Description: "Tracked agent workstreams/lanes linked to tasks, panes, worktrees, and PRs.",
			MinorMode:   "minor.lane",
			ParentProp:  "parentId",
			Columns:     []string{"title", "laneStatus", "taskId", "paneId", "branch"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "laneStatus", Type: domain.PropEnum, Options: []string{"planned", "running", "review", "done", "merged", "parked", "cancelled"}, Default: "planned"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "parentId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "orchestratorPaneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
				{Name: "branch", Type: domain.PropString},
				{Name: "wave", Type: domain.PropString},
				{Name: "feature", Type: domain.PropString},
				{Name: "summary", Type: domain.PropText},
			},
		},
		{
			Kind:        "task",
			LabelProp:   "title",
			Plural:      "Tasks",
			Icon:        "◆",
			Color:       "amber",
			Description: "Hierarchical work items linked to agent panes, turns, pipelines, and context.",
			MinorMode:   "minor.task",
			ParentProp:  "parentId",
			Columns:     []string{"title", "status", "priority", "harness", "level"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "body", Type: domain.PropText},
				{Name: "status", Type: domain.PropEnum, Options: []string{"todo", "in_progress", "review", "blocked", "done"}, Default: "todo"},
				{Name: "priority", Type: domain.PropEnum, Options: []string{"p0", "p1", "p2", "p3"}, Default: "p2"},
				{Name: "level", Type: domain.PropInt, Default: 1},
				{Name: "parentId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "notes", Type: domain.PropText},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "todayDate", Type: domain.PropString},
				{Name: "todayHistory", Type: domain.PropJSON},
				{Name: "todayHealth", Type: domain.PropString},
				{Name: "todayProgress", Type: domain.PropString},
				{Name: "todayChecklistDocId", Type: domain.PropRef, TargetKind: "document"},
				{Name: "todayCheckedAt", Type: domain.PropDateTime},
				{Name: "completedAt", Type: domain.PropDateTime},
			},
		},
		{
			Kind:        "pane",
			LabelProp:   "title",
			Plural:      "Agent Panes",
			Icon:        "▸",
			Color:       "violet",
			Description: "Live multiplexed PTY sessions running CLI AI agents or shells.",
			MinorMode:   "minor.pane",
			ParentProp:  "parentId",
			Columns:     []string{"title", "harness", "model", "runStatus", "cwd"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "model", Type: domain.PropString},
				{Name: "runStatus", Type: domain.PropEnum, Options: []string{"running", "idle", "needs_input", "exited"}, Default: "idle"},
				{Name: "command", Type: domain.PropString},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "parentId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "unread", Type: domain.PropBool, Default: false},
				{Name: "pinned", Type: domain.PropBool, Default: false},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "summary", Type: domain.PropText},
				{Name: "sweptDate", Type: domain.PropString},
				{Name: "source", Type: domain.PropString},
			},
		},
		{
			Kind:        "turn",
			LabelProp:   "title",
			Plural:      "Feed Turns",
			Icon:        "●",
			Color:       "cyan",
			Description: "Prompt and response turns streamed across all active agent sessions.",
			MinorMode:   "minor.turn",
			Columns:     []string{"title", "status", "harness", "taskId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "role", Type: domain.PropEnum, Options: []string{"user", "agent", "system"}, Default: "user"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"working", "queued", "answered", "done", "failed"}, Default: "queued"},
				{Name: "harness", Type: domain.PropString},
				{Name: "prompt", Type: domain.PropText},
				{Name: "response", Type: domain.PropText},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "unread", Type: domain.PropBool, Default: true},
				{Name: "pinned", Type: domain.PropBool, Default: false},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "summary", Type: domain.PropText},
				{Name: "sweptDate", Type: domain.PropString},
				{Name: "source", Type: domain.PropString},
			},
		},
		{
			Kind:        "pipeline",
			LabelProp:   "title",
			Plural:      "Pipelines",
			Icon:        "⚡",
			Color:       "emerald",
			Description: "Deterministic + AI task automation workflows mixing shell, gate, record, and agent steps.",
			MinorMode:   "minor.pipeline",
			Columns:     []string{"title", "status", "taskId", "lastRunId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "status", Type: domain.PropEnum, Options: []string{"ready", "running", "passed", "failed"}, Default: "ready"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "useWorktree", Type: domain.PropBool},
				{Name: "steps", Type: domain.PropJSON},
				{Name: "lastRunId", Type: domain.PropRef, TargetKind: "run"},
			},
		},
		{
			Kind:        "run",
			LabelProp:   "title",
			Plural:      "Pipeline Runs",
			Icon:        "⟳",
			Color:       "blue",
			Description: "Execution records for deterministic and agent-assisted pipeline runs.",
			Columns:     []string{"title", "status", "currentStep", "summary"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "taskTitle", Type: domain.PropString},
				{Name: "pipelineId", Type: domain.PropRef, TargetKind: "pipeline"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"queued", "running", "paused", "needs_input", "passed", "failed", "cancelled"}},
				{Name: "currentStep", Type: domain.PropString},
				{Name: "summary", Type: domain.PropText},
				{Name: "useWorktree", Type: domain.PropBool},
				{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
				{Name: "worktreePath", Type: domain.PropPath},
				{Name: "branch", Type: domain.PropString},
				{Name: "stepLogs", Type: domain.PropJSON},
				{Name: "artifactsDir", Type: domain.PropPath},
				{Name: "manifestPath", Type: domain.PropPath},
			},
		},
		{
			Kind:        "step",
			LabelProp:   "name",
			Plural:      "Pipeline Steps",
			Icon:        "→",
			Color:       "cyan",
			Description: "Standalone reusable pipeline steps (shell, gate, record, or agent) attached many-to-many via has_step relations.",
			MinorMode:   "minor.step",
			Columns:     []string{"name", "stepKind", "harness", "command"},
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString},
				{Name: "stepKind", Type: domain.PropEnum, Options: []string{"agent", "shell", "gate", "record"}, Default: "agent"},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "prompt", Type: domain.PropText},
				{Name: "command", Type: domain.PropString},
				{Name: "expect", Type: domain.PropString},
				{Name: "action", Type: domain.PropString},
				{Name: "loopBackTo", Type: domain.PropString},
			},
		},
		{
			Kind:        "document",
			LabelProp:   "title",
			Plural:      "Documents & Artifacts",
			Icon:        "▤",
			Color:       "emerald",
			Description: "Markdown docs, specs, reports, and files created or referenced by agents and tasks.",
			MinorMode:   "minor.document",
			Columns:     []string{"title", "format", "path", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "format", Type: domain.PropString, Default: "md"},
				{Name: "body", Type: domain.PropText},
				{Name: "status", Type: domain.PropEnum, Options: []string{"captured", "draft", "final"}, Default: "captured"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
			},
		},
		{
			Kind:        "prompt",
			LabelProp:   "title",
			Plural:      "Saved Prompts",
			Icon:        "✦",
			Color:       "violet",
			Description: "Reusable prompt templates and summarization prompts organized by category, noun kind, and project.",
			Columns:     []string{"title", "category", "scopeKind", "targetKind", "model"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "category", Type: domain.PropEnum, Options: []string{"summarize", "review", "general"}, Default: "general"},
				{Name: "scopeKind", Type: domain.PropEnum, Options: []string{"general", "kind", "project", "category"}, Default: "general"},
				{Name: "group", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropRef, TargetKind: "noun"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "model", Type: domain.PropString},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "body", Type: domain.PropText},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "verb",
			LabelProp:   "title",
			Plural:      "Composed Verbs",
			Icon:        "λ",
			Color:       "magenta",
			Description: "User-defined composed verbs stored as live data records, executed through the unified step runner and exposed live to MCP, CLI, and Command Palette.",
			MinorMode:   "minor.verb",
			Columns:     []string{"title", "actionId", "enabled", "mode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "actionId", Type: domain.PropString},
				{Name: "noun", Type: domain.PropString},
				{Name: "verb", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "tier", Type: domain.PropEnum, Options: []string{"atomic", "mid", "high"}, Default: "high"},
				{Name: "mode", Type: domain.PropString, Default: "normal"},
				{Name: "when", Type: domain.PropString},
				{Name: "shortLabel", Type: domain.PropString},
				{Name: "defaultKey", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "destructive", Type: domain.PropBool, Default: false}, {Name: "answers", Type: domain.PropBool, Default: false, Description: "What it returns is what you run it for: Bright shows that on a page."}, {Name: "single", Type: domain.PropBool, Default: false, Description: "It runs on one record at a time, not on a selection."}, {Name: "sends", Type: domain.PropBool, Default: false, Description: "It gives work or words to somebody: for several records Bright asks first."},
				{Name: "params", Type: domain.PropJSON},
				{Name: "steps", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "rule",
			LabelProp:   "title",
			Plural:      "Rules",
			Icon:        "⚡",
			Color:       "amber",
			Description: "Opt-in property-transition automation rules that run catalog actions before or after record property changes.",
			MinorMode:   "minor.rule",
			Columns:     []string{"title", "enabled", "targetKind", "property", "toValue", "action"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "enabled", Type: domain.PropBool, Default: false},
				{Name: "targetKind", Type: domain.PropString, Default: "task"},
				{Name: "property", Type: domain.PropString, Default: "status"},
				{Name: "fromValue", Type: domain.PropString},
				{Name: "toValue", Type: domain.PropString},
				{Name: "phase", Type: domain.PropEnum, Options: []string{"after", "before"}, Default: "after"},
				{Name: "action", Type: domain.PropString},
				{Name: "actionArgs", Type: domain.PropJSON},
				{Name: "priority", Type: domain.PropInt, Default: 50},
				{Name: "stopOnError", Type: domain.PropBool, Default: false},
				{Name: "lastTriggeredAt", Type: domain.PropDateTime},
				{Name: "triggerCount", Type: domain.PropInt, Default: 0},
				{Name: "lastError", Type: domain.PropText},
			},
		},
		{
			Kind:        "filter_mode",
			LabelProp:   "name",
			Plural:      "Filter Modes",
			Icon:        "⌕",
			Color:       "violet",
			Description: "First-class filter modes controlling match semantics and target fields across modals and pages.",
			Columns:     []string{"name", "targetKind", "matchType", "fields", "enabled"},
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropString, Default: "*"},
				{Name: "matchType", Type: domain.PropEnum, Options: []string{"fuzzy", "substring", "regex", "exact"}, Default: "fuzzy"},
				{Name: "fields", Type: domain.PropJSON},
				{Name: "badge", Type: domain.PropString},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "amber", "emerald", "blue", "rose", "magenta"}, Default: "violet"},
				{Name: "order", Type: domain.PropInt, Default: 50},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "attachment",
			LabelProp:   "title",
			Plural:      "Attachments",
			Icon:        "📎",
			Color:       "cyan",
			Description: "Clipboard images, files, and pasted attachments saved under the XDG attachments folder.",
			MinorMode:   "minor.attachment",
			Columns:     []string{"title", "mimeType", "sizeBytes", "source", "path", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "filename", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "mimeType", Type: domain.PropString},
				{Name: "sizeBytes", Type: domain.PropInt},
				{Name: "source", Type: domain.PropEnum, Options: []string{"clipboard_image", "clipboard_file", "clipboard_path", "clipboard_text"}, Default: "clipboard_image"},
				{Name: "sha256", Type: domain.PropString},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			},
		},
		{
			Kind:        "scope",
			LabelProp:   "title",
			Plural:      "Scopes",
			Icon:        "◎",
			Color:       "violet",
			Description: "First-class workspace scopes binding projects, tasks, panes, side panes, tags, layout, filter query, and active page.",
			MinorMode:   "minor.scope",
			Columns:     []string{"title", "active", "pinned", "layout", "defaultPage"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "icon", Type: domain.PropString, Default: "◎"},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "emerald", "amber", "blue", "rose", "magenta", "pink"}, Default: "violet"},
				{Name: "projectIds", Type: domain.PropJSON},
				{Name: "taskIds", Type: domain.PropJSON},
				{Name: "paneIds", Type: domain.PropJSON},
				{Name: "sidePaneIds", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropJSON},
				{Name: "tagMatch", Type: domain.PropEnum, Options: []string{"any", "all"}, Default: "any"},
				{Name: "layout", Type: domain.PropEnum, Options: []string{"", "grid", "columns", "stack", "focus"}},
				{Name: "filterQuery", Type: domain.PropString},
				{Name: "defaultPage", Type: domain.PropString},
				{Name: "active", Type: domain.PropBool, Default: false},
				{Name: "pinned", Type: domain.PropBool, Default: false},
			},
		},
		{
			Kind:        "repo",
			LabelProp:   "title",
			Plural:      "Git Repos",
			Icon:        "⎇",
			Color:       "cyan",
			Description: "First-class Git repositories associated with worktrees, pipeline runs, and artifacts.",
			Columns:     []string{"title", "defaultBranch", "path", "remote"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "remote", Type: domain.PropString},
				{Name: "defaultBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "archived"}, Default: "active"},
			},
		},
		{
			Kind:        "worktree",
			LabelProp:   "title",
			Plural:      "Git Worktrees",
			Icon:        "⌥",
			Color:       "emerald",
			Description: "Isolated Git worktrees registered by pipeline runs, linked to repo, task, run, and artifacts with safe delayed auto-cleanup.",
			MinorMode:   "minor.worktree",
			Columns:     []string{"title", "branch", "status", "repoId", "path"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "path", Type: domain.PropPath},
				{Name: "branch", Type: domain.PropString},
				{Name: "baseBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "merged", "cleanup_scheduled", "removed"}, Default: "active"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "autoDelete", Type: domain.PropBool, Default: true},
				{Name: "deleteAfter", Type: domain.PropString},
			},
		},
		{
			Kind:        "snippet",
			LabelProp:   "title",
			Plural:      "Code Snippets",
			Icon:        "⌘",
			Color:       "violet",
			Description: "Code snippets captured from agent sessions or saved for reuse.",
			MinorMode:   "minor.snippet",
			Columns:     []string{"title", "language", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "language", Type: domain.PropString, Default: "go"},
				{Name: "code", Type: domain.PropText},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
			},
		},
		{
			Kind:        "command",
			LabelProp:   "title",
			Plural:      "CLI Commands",
			Icon:        "$",
			Color:       "emerald",
			Description: "Saved CLI commands with titles; star any command (*) to launch it from the universal g ! modal in a new interactive zsh shell.",
			MinorMode:   "minor.command",
			Columns:     []string{"title", "command", "cwd", "starred"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "command", Type: domain.PropString},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "description", Type: domain.PropText},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			},
		},
		{
			Kind:        "prompt",
			LabelProp:   "title",
			Plural:      "Saved Prompts",
			Icon:        "✦",
			Color:       "violet",
			Description: "Reusable prompt templates and summarization prompts organized by category, noun kind, and project.",
			Columns:     []string{"title", "category", "scopeKind", "targetKind", "model"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "category", Type: domain.PropEnum, Options: []string{"summarize", "review", "general"}, Default: "general"},
				{Name: "scopeKind", Type: domain.PropEnum, Options: []string{"general", "kind", "project", "category"}, Default: "general"},
				{Name: "group", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropRef, TargetKind: "noun"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "model", Type: domain.PropString},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "body", Type: domain.PropText},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "verb",
			LabelProp:   "title",
			Plural:      "Composed Verbs",
			Icon:        "λ",
			Color:       "magenta",
			Description: "User-defined composed verbs stored as live data records, executed through the unified step runner and exposed live to MCP, CLI, and Command Palette.",
			MinorMode:   "minor.verb",
			Columns:     []string{"title", "actionId", "enabled", "mode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "actionId", Type: domain.PropString},
				{Name: "noun", Type: domain.PropString},
				{Name: "verb", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "tier", Type: domain.PropEnum, Options: []string{"atomic", "mid", "high"}, Default: "high"},
				{Name: "mode", Type: domain.PropString, Default: "normal"},
				{Name: "when", Type: domain.PropString},
				{Name: "shortLabel", Type: domain.PropString},
				{Name: "defaultKey", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "destructive", Type: domain.PropBool, Default: false}, {Name: "answers", Type: domain.PropBool, Default: false, Description: "What it returns is what you run it for: Bright shows that on a page."}, {Name: "single", Type: domain.PropBool, Default: false, Description: "It runs on one record at a time, not on a selection."}, {Name: "sends", Type: domain.PropBool, Default: false, Description: "It gives work or words to somebody: for several records Bright asks first."},
				{Name: "params", Type: domain.PropJSON},
				{Name: "steps", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "rule",
			LabelProp:   "title",
			Plural:      "Rules",
			Icon:        "⚡",
			Color:       "amber",
			Description: "Opt-in property-transition automation rules that run catalog actions before or after record property changes.",
			MinorMode:   "minor.rule",
			Columns:     []string{"title", "enabled", "targetKind", "property", "toValue", "action"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "enabled", Type: domain.PropBool, Default: false},
				{Name: "targetKind", Type: domain.PropString, Default: "task"},
				{Name: "property", Type: domain.PropString, Default: "status"},
				{Name: "fromValue", Type: domain.PropString},
				{Name: "toValue", Type: domain.PropString},
				{Name: "phase", Type: domain.PropEnum, Options: []string{"after", "before"}, Default: "after"},
				{Name: "action", Type: domain.PropString},
				{Name: "actionArgs", Type: domain.PropJSON},
				{Name: "priority", Type: domain.PropInt, Default: 50},
				{Name: "stopOnError", Type: domain.PropBool, Default: false},
				{Name: "lastTriggeredAt", Type: domain.PropDateTime},
				{Name: "triggerCount", Type: domain.PropInt, Default: 0},
				{Name: "lastError", Type: domain.PropText},
			},
		},
		{
			Kind:        "filter_mode",
			LabelProp:   "name",
			Plural:      "Filter Modes",
			Icon:        "⌕",
			Color:       "violet",
			Description: "First-class filter modes controlling match semantics and target fields across modals and pages.",
			Columns:     []string{"name", "targetKind", "matchType", "fields", "enabled"},
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropString, Default: "*"},
				{Name: "matchType", Type: domain.PropEnum, Options: []string{"fuzzy", "substring", "regex", "exact"}, Default: "fuzzy"},
				{Name: "fields", Type: domain.PropJSON},
				{Name: "badge", Type: domain.PropString},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "amber", "emerald", "blue", "rose", "magenta"}, Default: "violet"},
				{Name: "order", Type: domain.PropInt, Default: 50},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "attachment",
			LabelProp:   "title",
			Plural:      "Attachments",
			Icon:        "📎",
			Color:       "cyan",
			Description: "Clipboard images, files, and pasted attachments saved under the XDG attachments folder.",
			MinorMode:   "minor.attachment",
			Columns:     []string{"title", "mimeType", "sizeBytes", "source", "path", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "filename", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "mimeType", Type: domain.PropString},
				{Name: "sizeBytes", Type: domain.PropInt},
				{Name: "source", Type: domain.PropEnum, Options: []string{"clipboard_image", "clipboard_file", "clipboard_path", "clipboard_text"}, Default: "clipboard_image"},
				{Name: "sha256", Type: domain.PropString},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			},
		},
		{
			Kind:        "scope",
			LabelProp:   "title",
			Plural:      "Scopes",
			Icon:        "◎",
			Color:       "violet",
			Description: "First-class workspace scopes binding projects, tasks, panes, side panes, tags, layout, filter query, and active page.",
			MinorMode:   "minor.scope",
			Columns:     []string{"title", "active", "pinned", "layout", "defaultPage"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "icon", Type: domain.PropString, Default: "◎"},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "emerald", "amber", "blue", "rose", "magenta", "pink"}, Default: "violet"},
				{Name: "projectIds", Type: domain.PropJSON},
				{Name: "taskIds", Type: domain.PropJSON},
				{Name: "paneIds", Type: domain.PropJSON},
				{Name: "sidePaneIds", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropJSON},
				{Name: "tagMatch", Type: domain.PropEnum, Options: []string{"any", "all"}, Default: "any"},
				{Name: "layout", Type: domain.PropEnum, Options: []string{"", "grid", "columns", "stack", "focus"}},
				{Name: "filterQuery", Type: domain.PropString},
				{Name: "defaultPage", Type: domain.PropString},
				{Name: "active", Type: domain.PropBool, Default: false},
				{Name: "pinned", Type: domain.PropBool, Default: false},
			},
		},
		{
			Kind:        "repo",
			LabelProp:   "title",
			Plural:      "Git Repos",
			Icon:        "⎇",
			Color:       "cyan",
			Description: "First-class Git repositories associated with worktrees, pipeline runs, and artifacts.",
			Columns:     []string{"title", "defaultBranch", "path", "remote"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "remote", Type: domain.PropString},
				{Name: "defaultBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "archived"}, Default: "active"},
			},
		},
		{
			Kind:        "worktree",
			LabelProp:   "title",
			Plural:      "Git Worktrees",
			Icon:        "⌥",
			Color:       "emerald",
			Description: "Isolated Git worktrees registered by pipeline runs, linked to repo, task, run, and artifacts with safe delayed auto-cleanup.",
			MinorMode:   "minor.worktree",
			Columns:     []string{"title", "branch", "status", "repoId", "path"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "path", Type: domain.PropPath},
				{Name: "branch", Type: domain.PropString},
				{Name: "baseBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "merged", "cleanup_scheduled", "removed"}, Default: "active"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "autoDelete", Type: domain.PropBool, Default: true},
				{Name: "deleteAfter", Type: domain.PropString},
			},
		},
		{
			Kind:        "question",
			LabelProp:   "title",
			Plural:      "My Questions",
			Icon:        "?",
			Color:       "amber",
			Description: "What you asked, in your own words, with the answer. What agents ask you is a decision.",
			MinorMode:   "minor.question",
			Columns:     []string{"title", "answer", "status", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "details", Type: domain.PropText},
				{Name: "questionKind", Type: domain.PropEnum, Options: []string{"for_me", "my_question"}, Default: "my_question"},
				{Name: "direction", Type: domain.PropEnum, Options: []string{"from_agent", "from_user"}, Default: "from_user"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"open", "answered", "dismissed"}, Default: "open"},
				{Name: "answer", Type: domain.PropText},
				{Name: "choices", Type: domain.PropJSON},
				{Name: "recommended", Type: domain.PropString},
				{Name: "groupId", Type: domain.PropString},
				{Name: "groupTitle", Type: domain.PropString},
				{Name: "batchId", Type: domain.PropString},
				{Name: "batchTitle", Type: domain.PropString},
				{Name: "batchIndex", Type: domain.PropInt},
				{Name: "batchTotal", Type: domain.PropInt},
				{Name: "prompt", Type: domain.PropText},
				{Name: "default", Type: domain.PropString},
				{Name: "required", Type: domain.PropBool, Default: false},
				{Name: "unread", Type: domain.PropBool, Default: false},
				{Name: "batchSubmittedAt", Type: domain.PropDateTime},
				{Name: "deliveredAt", Type: domain.PropDateTime},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
			},
		},
		{
			Kind:        "prompt",
			LabelProp:   "title",
			Plural:      "Saved Prompts",
			Icon:        "✦",
			Color:       "violet",
			Description: "Reusable prompt templates and summarization prompts organized by category, noun kind, and project.",
			Columns:     []string{"title", "category", "scopeKind", "targetKind", "model"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "category", Type: domain.PropEnum, Options: []string{"summarize", "review", "general"}, Default: "general"},
				{Name: "scopeKind", Type: domain.PropEnum, Options: []string{"general", "kind", "project", "category"}, Default: "general"},
				{Name: "group", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropRef, TargetKind: "noun"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "model", Type: domain.PropString},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "body", Type: domain.PropText},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "verb",
			LabelProp:   "title",
			Plural:      "Composed Verbs",
			Icon:        "λ",
			Color:       "magenta",
			Description: "User-defined composed verbs stored as live data records, executed through the unified step runner and exposed live to MCP, CLI, and Command Palette.",
			MinorMode:   "minor.verb",
			Columns:     []string{"title", "actionId", "enabled", "mode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "actionId", Type: domain.PropString},
				{Name: "noun", Type: domain.PropString},
				{Name: "verb", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "tier", Type: domain.PropEnum, Options: []string{"atomic", "mid", "high"}, Default: "high"},
				{Name: "mode", Type: domain.PropString, Default: "normal"},
				{Name: "when", Type: domain.PropString},
				{Name: "shortLabel", Type: domain.PropString},
				{Name: "defaultKey", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "destructive", Type: domain.PropBool, Default: false}, {Name: "answers", Type: domain.PropBool, Default: false, Description: "What it returns is what you run it for: Bright shows that on a page."}, {Name: "single", Type: domain.PropBool, Default: false, Description: "It runs on one record at a time, not on a selection."}, {Name: "sends", Type: domain.PropBool, Default: false, Description: "It gives work or words to somebody: for several records Bright asks first."},
				{Name: "params", Type: domain.PropJSON},
				{Name: "steps", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropTags},
			},
		},
		{
			Kind:        "rule",
			LabelProp:   "title",
			Plural:      "Rules",
			Icon:        "⚡",
			Color:       "amber",
			Description: "Opt-in property-transition automation rules that run catalog actions before or after record property changes.",
			MinorMode:   "minor.rule",
			Columns:     []string{"title", "enabled", "targetKind", "property", "toValue", "action"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "enabled", Type: domain.PropBool, Default: false},
				{Name: "targetKind", Type: domain.PropString, Default: "task"},
				{Name: "property", Type: domain.PropString, Default: "status"},
				{Name: "fromValue", Type: domain.PropString},
				{Name: "toValue", Type: domain.PropString},
				{Name: "phase", Type: domain.PropEnum, Options: []string{"after", "before"}, Default: "after"},
				{Name: "action", Type: domain.PropString},
				{Name: "actionArgs", Type: domain.PropJSON},
				{Name: "priority", Type: domain.PropInt, Default: 50},
				{Name: "stopOnError", Type: domain.PropBool, Default: false},
				{Name: "lastTriggeredAt", Type: domain.PropDateTime},
				{Name: "triggerCount", Type: domain.PropInt, Default: 0},
				{Name: "lastError", Type: domain.PropText},
			},
		},
		{
			Kind:        "filter_mode",
			LabelProp:   "name",
			Plural:      "Filter Modes",
			Icon:        "⌕",
			Color:       "violet",
			Description: "First-class filter modes controlling match semantics and target fields across modals and pages.",
			Columns:     []string{"name", "targetKind", "matchType", "fields", "enabled"},
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropString, Default: "*"},
				{Name: "matchType", Type: domain.PropEnum, Options: []string{"fuzzy", "substring", "regex", "exact"}, Default: "fuzzy"},
				{Name: "fields", Type: domain.PropJSON},
				{Name: "badge", Type: domain.PropString},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "amber", "emerald", "blue", "rose", "magenta"}, Default: "violet"},
				{Name: "order", Type: domain.PropInt, Default: 50},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "attachment",
			LabelProp:   "title",
			Plural:      "Attachments",
			Icon:        "📎",
			Color:       "cyan",
			Description: "Clipboard images, files, and pasted attachments saved under the XDG attachments folder.",
			MinorMode:   "minor.attachment",
			Columns:     []string{"title", "mimeType", "sizeBytes", "source", "path", "taskId", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "filename", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "mimeType", Type: domain.PropString},
				{Name: "sizeBytes", Type: domain.PropInt},
				{Name: "source", Type: domain.PropEnum, Options: []string{"clipboard_image", "clipboard_file", "clipboard_path", "clipboard_text"}, Default: "clipboard_image"},
				{Name: "sha256", Type: domain.PropString},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			},
		},
		{
			Kind:        "scope",
			LabelProp:   "title",
			Plural:      "Scopes",
			Icon:        "◎",
			Color:       "violet",
			Description: "First-class workspace scopes binding projects, tasks, panes, side panes, tags, layout, filter query, and active page.",
			MinorMode:   "minor.scope",
			Columns:     []string{"title", "active", "pinned", "layout", "defaultPage"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "icon", Type: domain.PropString, Default: "◎"},
				{Name: "color", Type: domain.PropEnum, Options: []string{"violet", "cyan", "emerald", "amber", "blue", "rose", "magenta", "pink"}, Default: "violet"},
				{Name: "projectIds", Type: domain.PropJSON},
				{Name: "taskIds", Type: domain.PropJSON},
				{Name: "paneIds", Type: domain.PropJSON},
				{Name: "sidePaneIds", Type: domain.PropJSON},
				{Name: "tags", Type: domain.PropJSON},
				{Name: "tagMatch", Type: domain.PropEnum, Options: []string{"any", "all"}, Default: "any"},
				{Name: "layout", Type: domain.PropEnum, Options: []string{"", "grid", "columns", "stack", "focus"}},
				{Name: "filterQuery", Type: domain.PropString},
				{Name: "defaultPage", Type: domain.PropString},
				{Name: "active", Type: domain.PropBool, Default: false},
				{Name: "pinned", Type: domain.PropBool, Default: false},
			},
		},
		{
			Kind:        "repo",
			LabelProp:   "title",
			Plural:      "Git Repos",
			Icon:        "⎇",
			Color:       "cyan",
			Description: "First-class Git repositories associated with worktrees, pipeline runs, and artifacts.",
			Columns:     []string{"title", "defaultBranch", "path", "remote"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "remote", Type: domain.PropString},
				{Name: "defaultBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "archived"}, Default: "active"},
			},
		},
		{
			Kind:        "worktree",
			LabelProp:   "title",
			Plural:      "Git Worktrees",
			Icon:        "⌥",
			Color:       "emerald",
			Description: "Isolated Git worktrees registered by pipeline runs, linked to repo, task, run, and artifacts with safe delayed auto-cleanup.",
			MinorMode:   "minor.worktree",
			Columns:     []string{"title", "branch", "status", "repoId", "path"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "path", Type: domain.PropPath},
				{Name: "branch", Type: domain.PropString},
				{Name: "baseBranch", Type: domain.PropString, Default: "main"},
				{Name: "status", Type: domain.PropEnum, Options: []string{"active", "merged", "cleanup_scheduled", "removed"}, Default: "active"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "autoDelete", Type: domain.PropBool, Default: true},
				{Name: "deleteAfter", Type: domain.PropString},
			},
		},
		{
			Kind:        "profile",
			LabelProp:   "title",
			Plural:      "Model Profiles",
			Icon:        "◈",
			Color:       "cyan",
			Description: "Configurable agent+model+effort+permission presets selectable from Feed & Agents.",
			Columns:     []string{"title", "harness", "model", "effort", "permissionMode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "model", Type: domain.PropString},
				{Name: "effort", Type: domain.PropEnum, Options: []string{"low", "medium", "high", "max"}, Default: "high"},
				{Name: "permissionMode", Type: domain.PropEnum, Options: []string{"default", "auto", "plan", "bypass"}, Default: "default"},
				{Name: "extraArgs", Type: domain.PropString},
				{Name: "cwd", Type: domain.PropPath},
			},
		},
		{
			Kind:        "schedule",
			LabelProp:   "title",
			Plural:      "Schedules & Loops",
			Icon:        "⏱",
			Color:       "cyan",
			Description: "Customizable recurring timers, reminders, and agent prompt loops invoking any catalog action.",
			MinorMode:   "minor.schedule",
			Columns:     []string{"title", "enabled", "everySeconds", "action", "runCount"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "everySeconds", Type: domain.PropInt, Default: 300},
				{Name: "maxRuns", Type: domain.PropInt, Default: 0},
				{Name: "runCount", Type: domain.PropInt, Default: 0},
				{Name: "action", Type: domain.PropString, Default: "pane.spawn"},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "prompt", Type: domain.PropText},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "args", Type: domain.PropJSON},
				{Name: "nextRunAt", Type: domain.PropDateTime},
				{Name: "lastStatus", Type: domain.PropString},
			},
		},
		{
			Kind:        "pomodoro",
			LabelProp:   "title",
			Plural:      "Pomodoros",
			Icon:        "◉",
			Color:       "rose",
			Description: "First-class focus/break timers that dynamically tint UI background & accent colors while running.",
			MinorMode:   "minor.pomodoro",
			Columns:     []string{"title", "state", "remainingSec", "cyclesCompleted", "taskId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "state", Type: domain.PropEnum, Options: []string{"stopped", "focus", "break", "paused"}, Default: "stopped"},
				{Name: "focusMinutes", Type: domain.PropInt, Default: 25},
				{Name: "breakMinutes", Type: domain.PropInt, Default: 5},
				{Name: "remainingSec", Type: domain.PropInt, Default: 1500},
				{Name: "cyclesCompleted", Type: domain.PropInt, Default: 0},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "focusBg", Type: domain.PropColor, Default: "#0F1B17"},
				{Name: "focusAccent", Type: domain.PropColor, Default: "#34D399"},
				{Name: "breakBg", Type: domain.PropColor, Default: "#1D1610"},
				{Name: "breakAccent", Type: domain.PropColor, Default: "#F59E0B"},
				{Name: "pausedBg", Type: domain.PropColor, Default: "#191523"},
				{Name: "onCompleteAction", Type: domain.PropString},
			},
		},
		{
			Kind:        "pr",
			LabelProp:   "title",
			Plural:      "Pull Requests",
			Icon:        "⎇",
			Color:       "magenta",
			Description: "GitHub pull requests with custom PR minor-mode actions (diff, review, checkout, merge).",
			MinorMode:   "minor.pr",
			Columns:     []string{"title", "repo", "number", "status", "checks"},
			Properties: append([]domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "repo", Type: domain.PropString},
				{Name: "number", Type: domain.PropInt},
				{Name: "branch", Type: domain.PropString},
				{Name: "status", Type: domain.PropEnum, Options: []string{"draft", "open", "approved", "merged", "closed"}, Default: "open"},
				{Name: "checks", Type: domain.PropEnum, Options: []string{"pending", "passing", "failing"}, Default: "pending"},
				{Name: "url", Type: domain.PropURL},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			}, pullProperties()...),
		},
		{
			Kind:        "slack_message",
			LabelProp:   "title",
			Plural:      "Slack Messages",
			Icon:        "#",
			Color:       "blue",
			Description: "Slack threads and alerts with dedicated minor-mode actions (reply, promote to task, summarize).",
			MinorMode:   "minor.slack_message",
			Columns:     []string{"title", "channel", "author", "status", "unread"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "channel", Type: domain.PropString},
				{Name: "author", Type: domain.PropString},
				{Name: "body", Type: domain.PropText},
				{Name: "status", Type: domain.PropEnum, Options: []string{"open", "replied", "resolved"}, Default: "open"},
				{Name: "unread", Type: domain.PropBool, Default: true},
				{Name: "url", Type: domain.PropURL},
			},
		},
		{
			Kind:        "video",
			LabelProp:   "title",
			Plural:      "Videos",
			Icon:        "▶",
			Color:       "rose",
			Description: "Video files and recordings with media minor-mode actions (play, extract frames, transcribe, clip).",
			MinorMode:   "minor.video",
			Columns:     []string{"title", "duration", "resolution", "path", "status"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "duration", Type: domain.PropString},
				{Name: "resolution", Type: domain.PropString},
				{Name: "status", Type: domain.PropEnum, Options: []string{"raw", "transcribed", "clipped", "published"}, Default: "raw"},
				{Name: "transcript", Type: domain.PropText},
			},
		},
		{
			Kind:        "link",
			LabelProp:   "title",
			Plural:      "Links",
			Icon:        "↗",
			Color:       "cyan",
			Description: "Web links, docs, and references with link minor-mode actions (open, fetch, summarize, attach).",
			MinorMode:   "minor.link",
			Columns:     []string{"title", "url", "topic", "status"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "url", Type: domain.PropURL},
				{Name: "topic", Type: domain.PropString},
				{Name: "status", Type: domain.PropEnum, Options: []string{"saved", "fetched", "summarized"}, Default: "saved"},
				{Name: "summary", Type: domain.PropText},
			},
		},
		{
			Kind:        "page",
			LabelProp:   "title",
			Plural:      "Custom Pages",
			Icon:        "▤",
			Color:       "violet",
			Description: "Agent-authored and user-authored custom TUI pages (Markdown or declarative JSON blocks with live record queries).",
			MinorMode:   "minor.page",
			Columns:     []string{"title", "pageKind", "summary", "pinned", "taskId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "slug", Type: domain.PropString},
				{Name: "pageKind", Type: domain.PropEnum, Options: []string{"markdown", "blocks"}, Default: "markdown"},
				{Name: "summary", Type: domain.PropString},
				{Name: "body", Type: domain.PropText},
				{Name: "blocks", Type: domain.PropJSON},
				{Name: "pinned", Type: domain.PropBool, Default: false},
				{Name: "unread", Type: domain.PropBool, Default: true},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "showView", Type: domain.PropRef, TargetKind: "view", Description: "Optional Show view override for records opened from this page."},
				{Name: "showViews", Type: domain.PropJSON, Description: "Optional per-noun Show view overrides from this page, e.g. {\"task\": \"record.show\"}."},
			},
		},
		{
			Kind:        "service",
			LabelProp:   "title",
			Plural:      "Running Services",
			Icon:        "⚡",
			Color:       "emerald",
			Description: "Local dev servers and background services started by agent panes, tracked across turns with URL, port, PID, and stop controls.",
			MinorMode:   "minor.service",
			Columns:     []string{"title", "status", "url", "port", "paneId"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "url", Type: domain.PropURL},
				{Name: "port", Type: domain.PropInt},
				{Name: "pid", Type: domain.PropInt},
				{Name: "command", Type: domain.PropString},
				{Name: "status", Type: domain.PropEnum, Options: []string{"running", "stopped", "failed"}, Default: "running"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			},
		},
		{
			Kind:        "summary_report",
			LabelProp:   "title",
			Plural:      "Summary Reports",
			Icon:        "◈",
			Color:       "cyan",
			Description: "Low-cognitive-load status update reports grouped by Project -> Task -> Pane/PR, with unread update-in-place and freeze-on-read lifecycle.",
			MinorMode:   "minor.summary_report",
			Columns:     []string{"title", "sourceKind", "read", "turnCount", "serviceCount"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "sourceKind", Type: domain.PropEnum, Options: []string{"pane", "pr", "task", "project", "decision", "question", "document", "link", "service", "other"}, Default: "pane"},
				{Name: "sourceId", Type: domain.PropString},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "read", Type: domain.PropBool, Default: false},
				{Name: "readAt", Type: domain.PropDateTime},
				{Name: "outline", Type: domain.PropText},
				{Name: "body", Type: domain.PropText},
				{Name: "turnIds", Type: domain.PropJSON},
				{Name: "turnCount", Type: domain.PropInt},
				{Name: "docCount", Type: domain.PropInt},
				{Name: "linkCount", Type: domain.PropInt},
				{Name: "serviceCount", Type: domain.PropInt},
				{Name: "links", Type: domain.PropJSON},
				{Name: "updatedCount", Type: domain.PropInt, Default: 1},
				{Name: "status", Type: domain.PropEnum, Options: []string{"queued", "running", "done", "failed"}, Default: "done"},
				{Name: "scope", Type: domain.PropEnum, Options: []string{"turn", "pane", "task", "project"}, Default: "pane"},
				{Name: "targetKind", Type: domain.PropString},
				{Name: "targetId", Type: domain.PropString},
				{Name: "targetRef", Type: domain.PropString},
				{Name: "mode", Type: domain.PropEnum, Options: []string{"agent", "heuristic"}},
				{Name: "harness", Type: domain.PropString},
				{Name: "model", Type: domain.PropString},
				{Name: "writeMode", Type: domain.PropEnum, Options: []string{"json", "mcp"}, Default: "json"},
				{Name: "durationMs", Type: domain.PropInt},
				{Name: "promptId", Type: domain.PropRef, TargetKind: "prompt"},
				{Name: "headline", Type: domain.PropString},
				{Name: "summary", Type: domain.PropText},
				{Name: "bullets", Type: domain.PropJSON},
				{Name: "nextStep", Type: domain.PropString},
				{Name: "highlights", Type: domain.PropJSON},
				{Name: "fallback", Type: domain.PropBool, Default: false},
				{Name: "error", Type: domain.PropText},
			},
		},
		{
			Kind:        "tag",
			LabelProp:   "name",
			Plural:      "Tags",
			Icon:        "#",
			Color:       "pink",
			Description: "Universal first-class tags attachable to any record for filtering, queues, and tag-driven batch actions.",
			MinorMode:   "minor.tag",
			Columns:     []string{"name", "color", "defaultPipelineId", "description"},
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString},
				{Name: "color", Type: domain.PropEnum, Options: []string{"pink", "cyan", "emerald", "amber", "violet", "blue", "rose", "muted"}, Default: "pink"},
				{Name: "defaultPipelineId", Type: domain.PropRef, TargetKind: "pipeline"},
				{Name: "defaultAction", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "harness",
			LabelProp:   "title",
			Plural:      "Agent Harnesses",
			Icon:        "⚙",
			Color:       "violet",
			Description: "Configured CLI AI agent runners (claude, codex, antigravity, omp, shell).",
			Columns:     []string{"title", "binary", "model", "effort", "mode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "binary", Type: domain.PropString},
				{Name: "model", Type: domain.PropString},
				{Name: "effort", Type: domain.PropString},
				{Name: "mode", Type: domain.PropString},
				{Name: "interactiveArgs", Type: domain.PropString},
				{Name: "batchArgs", Type: domain.PropString},
			},
		},
		{
			Kind:        "mode",
			LabelProp:   "title",
			Plural:      "Minor Modes",
			Icon:        "λ",
			Color:       "emerald",
			Description: "Emacs-like stackable minor modes attaching contextual keybindings to focused element kinds.",
			Columns:     []string{"title", "targetKind", "enabled", "priority"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "targetKind", Type: domain.PropString},
				{Name: "when", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "priority", Type: domain.PropInt, Default: 50},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "binding",
			LabelProp:   "label",
			Plural:      "Keybindings",
			Icon:        "⌘",
			Color:       "amber",
			Description: "Data-driven keybinding rows overriding or extending major and minor modes.",
			Columns:     []string{"label", "key", "mode", "action", "when", "enabled"},
			Properties: []domain.PropertySpec{
				{Name: "key", Type: domain.PropString},
				{Name: "mode", Type: domain.PropString},
				{Name: "action", Type: domain.PropString},
				{Name: "when", Type: domain.PropString},
				{Name: "label", Type: domain.PropString},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "priority", Type: domain.PropInt, Default: 0},
				{Name: "builtin", Type: domain.PropBool, Default: false},
				{Name: "args", Type: domain.PropJSON},
			},
		},
		{
			Kind:        "theme",
			LabelProp:   "title",
			Plural:      "Themes",
			Icon:        "◐",
			Color:       "magenta",
			Description: "Live-editable UI color token themes; editing repaints immediately.",
			Columns:     []string{"title", "bg", "surface", "accent", "focus"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "bg", Type: domain.PropColor},
				{Name: "surface", Type: domain.PropColor},
				{Name: "accent", Type: domain.PropColor},
				{Name: "focus", Type: domain.PropColor},
				{Name: "text", Type: domain.PropColor},
				{Name: "muted", Type: domain.PropColor},
			},
		},
		{
			Kind:        "setting",
			LabelProp:   "title",
			Plural:      "Settings",
			Icon:        "≡",
			Color:       "blue",
			Description: "App configuration settings stored as ordinary inspectable records.",
			Columns:     []string{"title", "value", "category", "description"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "value", Type: domain.PropString},
				{Name: "category", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
			},
		},
		{
			Kind:        "noun",
			LabelProp:   "title",
			Plural:      "Noun Schemas",
			Icon:        "◈",
			Color:       "violet",
			Description: "First-class metadata defining every entity type in bright — create new nouns on the fly.",
			Columns:     []string{"title", "plural", "icon", "color", "minorMode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "labelProp", Type: domain.PropString},
				{Name: "plural", Type: domain.PropString},
				{Name: "icon", Type: domain.PropString},
				{Name: "color", Type: domain.PropString},
				{Name: "minorMode", Type: domain.PropString},
				{Name: "parentProp", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "columns", Type: domain.PropJSON},
				{Name: "properties", Type: domain.PropJSON},
				{Name: "showView", Type: domain.PropRef, TargetKind: "view", Description: "Default Show view record for this noun (e.g. task.show). Overridable per active view."},
				{Name: "views", Type: domain.PropJSON, Description: "Per-shape and per-view overrides for this noun, e.g. {\"show\": \"task.show\", \"show:data\": \"record.show\"}."},
			},
		},
		{
			Kind:        "view",
			LabelProp:   "title",
			Plural:      "Views",
			Icon:        "▦",
			Color:       "violet",
			Description: "Layouts as data: which value goes in which spot. One renderer draws every view, and any view can draw any record.",
			Columns:     []string{"title", "noun", "shape", "builtin"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "noun", Type: domain.PropRef, TargetKind: "noun", Description: "The noun it was made for. A label for sorting pickers, never a limit."},
				{Name: "shape", Type: domain.PropString, Description: "Where it is meant to go: show, row, card, part, or a word of your own."},
				{Name: "layout", Type: domain.PropJSON, Description: "One node. See docs/spec-view-record.md."},
				{Name: "description", Type: domain.PropText},
				{Name: "builtin", Type: domain.PropBool, Default: false},
				{Name: "nounDefault", Type: domain.PropBool, Default: false, Description: "A built-in that became its noun's view for its shape when it was first installed."},
				{Name: "seeded", Type: domain.PropString, Description: "The mark of the built-in content this record was last seeded with."},
			},
		},
		{
			Kind:        "provider_usage",
			LabelProp:   "title",
			Plural:      "Provider Usage",
			Icon:        "◔",
			Color:       "cyan",
			Description: "Live local AI provider quota, token, cost, and session usage tracking across Google, Anthropic, and OpenAI.",
			MinorMode:   "minor.provider_usage",
			Columns:     []string{"title", "provider", "status", "dailyUsedPct", "weeklyUsedPct", "sessionUsedPct", "tokensUsed"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "provider", Type: domain.PropEnum, Options: []string{"google", "anthropic", "openai"}, Default: "google"},
				{Name: "accountLabel", Type: domain.PropString},
				{Name: "plan", Type: domain.PropString},
				{Name: "status", Type: domain.PropEnum, Options: []string{"ok", "warning", "exhausted", "unknown"}, Default: "unknown"},
				{Name: "dailyUsedPct", Type: domain.PropInt, Default: 0},
				{Name: "weeklyUsedPct", Type: domain.PropInt, Default: 0},
				{Name: "sessionUsedPct", Type: domain.PropInt, Default: 0},
				{Name: "tokensUsed", Type: domain.PropInt, Default: 0},
				{Name: "costUsd", Type: domain.PropString},
				{Name: "resetAt", Type: domain.PropDateTime},
				{Name: "source", Type: domain.PropString},
				{Name: "checkedAt", Type: domain.PropDateTime},
				{Name: "notes", Type: domain.PropText},
			},
		},
		{
			Kind:        "integration",
			LabelProp:   "title",
			Plural:      "Integrations",
			Icon:        "⇄",
			Color:       "violet",
			Description: "Opt-in external service integrations (Runlayer, Slack, GitHub, Webhooks) referencing env vars with zero raw secrets stored.",
			MinorMode:   "minor.integration",
			Columns:     []string{"title", "provider", "enabled", "status", "authKind", "envVar"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "provider", Type: domain.PropEnum, Options: []string{"runlayer", "slack", "github", "webhook", "custom"}, Default: "custom"},
				{Name: "enabled", Type: domain.PropBool, Default: false},
				{Name: "endpoint", Type: domain.PropURL},
				{Name: "authKind", Type: domain.PropEnum, Options: []string{"env", "oauth", "mcp", "token"}, Default: "env"},
				{Name: "envVar", Type: domain.PropString},
				{Name: "channelOrScope", Type: domain.PropString},
				{Name: "syncIntervalSec", Type: domain.PropInt, Default: 300},
				{Name: "lastSyncAt", Type: domain.PropDateTime},
				{Name: "status", Type: domain.PropEnum, Options: []string{"configured", "disconnected", "error", "disabled"}, Default: "disabled"},
				{Name: "notes", Type: domain.PropText},
			},
		},
		{
			Kind:        "seed",
			LabelProp:   "title",
			Plural:      "Seed Batches",
			Icon:        "✦",
			Color:       "emerald",
			Description: "One-time idempotent seed batch markers tracking applied default data batches so user edits and deletions are never overwritten.",
			Columns:     []string{"title", "version", "appliedAt", "appliedCount", "id"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "version", Type: domain.PropString},
				{Name: "appliedAt", Type: domain.PropDateTime},
				{Name: "appliedCount", Type: domain.PropInt, Default: 0},
			},
		},
		{
			Kind:        "extension",
			LabelProp:   "title",
			Plural:      "Extensions",
			Icon:        "⊕",
			Color:       "cyan",
			Description: "Discovered bright-* CLI extensions on PATH exposing catalog actions across CLI, MCP, and Command Palette.",
			MinorMode:   "minor.extension",
			Columns:     []string{"title", "binary", "enabled", "actionCount", "status"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "name", Type: domain.PropString},
				{Name: "binary", Type: domain.PropString},
				{Name: "path", Type: domain.PropPath},
				{Name: "version", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "actionCount", Type: domain.PropInt, Default: 0},
				{Name: "status", Type: domain.PropEnum, Options: []string{"ready", "disabled", "error", "missing"}, Default: "ready"},
				{Name: "actions", Type: domain.PropJSON},
				{Name: "lastDiscoveredAt", Type: domain.PropDateTime},
				{Name: "lastError", Type: domain.PropText},
			},
		},
		{
			Kind:        "cli_action",
			LabelProp:   "title",
			Plural:      "CLI Actions",
			Icon:        "⌘",
			Color:       "amber",
			Description: "User-defined and extension-synced CLI actions with typed params, $arg command templates, and configurable output modes.",
			MinorMode:   "minor.cli_action",
			Columns:     []string{"title", "actionId", "command", "enabled", "outputMode"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "actionId", Type: domain.PropString},
				{Name: "command", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "enabled", Type: domain.PropBool, Default: true},
				{Name: "outputMode", Type: domain.PropEnum, Options: []string{"capture", "interactive", "snippet"}, Default: "capture"},
				{Name: "cwd", Type: domain.PropPath},
				{Name: "timeoutSeconds", Type: domain.PropInt, Default: 30}, {Name: "answers", Type: domain.PropBool, Default: false, Description: "What it returns is what you run it for: Bright shows that on a page."}, {Name: "single", Type: domain.PropBool, Default: false, Description: "It runs on one record at a time, not on a selection."}, {Name: "sends", Type: domain.PropBool, Default: false, Description: "It gives work or words to somebody: for several records Bright asks first."},
				{Name: "extensionId", Type: domain.PropRef, TargetKind: "extension"},
				{Name: "extensionAction", Type: domain.PropString},
				{Name: "params", Type: domain.PropJSON, Description: "JSON array of typed parameter specs for CLI, MCP, and the typed form builder."},
				{Name: "tags", Type: domain.PropTags},
			},
		},
	}
}

func defaultHarnesses() map[string]map[string]any {
	return map[string]map[string]any{
		"claude": {
			"title":           "Claude Code",
			"binary":          "claude",
			"model":           "default",
			"effort":          "high",
			"mode":            "pty",
			"interactiveArgs": "",
			"batchArgs":       "-p --output-format text",
			"description":     "Anthropic Claude Code CLI agent",
		},
		"codex": {
			"title":           "OpenAI Codex",
			"binary":          "codex",
			"model":           "default",
			"effort":          "high",
			"mode":            "pty",
			"interactiveArgs": "",
			"batchArgs":       "exec",
			"description":     "OpenAI Codex CLI coding agent",
		},
		"antigravity": {
			"title":           "Antigravity (agy)",
			"binary":          "agy",
			"model":           "default",
			"effort":          "high",
			"mode":            "pty",
			"interactiveArgs": "",
			"batchArgs":       "-p --output-format text",
			"description":     "Google Antigravity CLI agent",
		},
		"omp": {
			"title":           "Oh My Pi (omp)",
			"binary":          "omp",
			"model":           "default",
			"effort":          "high",
			"mode":            "pty",
			"interactiveArgs": "",
			"batchArgs":       "-p",
			"description":     "Oh My Pi multi-model CLI agent",
		},
		"shell": {
			"title":           "Interactive Shell",
			"binary":          "zsh",
			"model":           "local",
			"effort":          "none",
			"mode":            "pty",
			"interactiveArgs": "-l",
			"batchArgs":       "-lc",
			"description":     "Local interactive shell pane",
		},
	}
}

func defaultMinorModes() map[string]map[string]any {
	return map[string]map[string]any{
		"minor.scope": {
			"title":       "Scope Mode",
			"targetKind":  "scope",
			"enabled":     true,
			"priority":    65,
			"description": "Workspace scope controls: switch active scope, bind/unbind projects, tasks, and panes, or clear back to global view.",
		},
		"minor.project": {
			"title":       "Project Mode",
			"targetKind":  "project",
			"enabled":     true,
			"priority":    65,
			"description": "Project controls: filter views by project, attach tasks/links/docs/artifacts many-to-many, apply project theme.",
		},
		"minor.lane": {
			"title":       "Lane Mode",
			"targetKind":  "lane",
			"enabled":     true,
			"priority":    65,
			"description": "Contextual actions for tracked workstream lanes linked to tasks, panes, and worktrees.",
		},
		"minor.task": {
			"title":       "Task Mode",
			"targetKind":  "task",
			"enabled":     true,
			"priority":    60,
			"description": "Contextual actions for task trees: dispatch agent, run pipeline, cycle status, add child task.",
		},
		"minor.pane": {
			"title":       "Agent Pane Mode",
			"targetKind":  "pane",
			"when":        "!liveAttach",
			"enabled":     true,
			"priority":    60,
			"description": "Regular (non-live) multiplexer pane controls: attach live PTY, zoom (z), prompt pane, assign task, stop/restart, change layout.",
		},
		"minor.pane.live": {
			"title":       "Live Pane Mode",
			"targetKind":  "",
			"when":        "liveAttach",
			"enabled":     true,
			"priority":    75,
			"description": "Live PTY passthrough mode controls via ctrl+a prefix: ctrl+a z zoom/unzoom toggle, ctrl+a d detach, ctrl+a ctrl+a send literal.",
		},
		"minor.turn": {
			"title":       "Feed Turn Mode",
			"targetKind":  "turn",
			"enabled":     true,
			"priority":    60,
			"description": "Feed card controls: reply to turn, toggle read/star/pin, assign to task, summarize.",
		},
		"minor.card.collapsed": {
			"title":       "Collapsed Card Mode",
			"targetKind":  "turn",
			"when":        "page==feed && !overlayOpen",
			"enabled":     true,
			"priority":    62,
			"description": "Collapsed inline Feed card mode: 2 views only (Summary / Turns, zero PTY pane preview), h/l turn paging, space expand.",
		},
		"minor.card.expanded": {
			"title":       "Expanded Card Mode",
			"targetKind":  "",
			"when":        "overlayKind==card",
			"enabled":     true,
			"priority":    72,
			"description": "Expanded 70%x70% card modal mode: 3 views (Summary / Turns / Liveable PTY), scroll, linked dots, z zoom, space collapse.",
		},
		"minor.pipeline": {
			"title":       "Pipeline Mode",
			"targetKind":  "pipeline",
			"enabled":     true,
			"priority":    60,
			"description": "Automation controls: run deterministic+AI pipeline, inspect last run, add step.",
		},
		"minor.tag": {
			"title":       "Tag Mode",
			"targetKind":  "tag",
			"enabled":     true,
			"priority":    65,
			"description": "Tag & queue controls: list tagged records, run tag-driven actions or unload queue pipeline.",
		},
		"minor.pr": {
			"title":       "Pull Request Mode",
			"targetKind":  "pr",
			"enabled":     true,
			"priority":    70,
			"description": "Custom PR actions: diff, review with AI agent, checkout branch, mark approved, open URL.",
		},
		"minor.slack_message": {
			"title":       "Slack Message Mode",
			"targetKind":  "slack_message",
			"enabled":     true,
			"priority":    70,
			"description": "Custom Slack actions: reply, promote message to task, summarize with agent, mark resolved.",
		},
		"minor.video": {
			"title":       "Video Media Mode",
			"targetKind":  "video",
			"enabled":     true,
			"priority":    70,
			"description": "Custom video actions: play, extract keyframes, transcribe, create clip task.",
		},
		"minor.command": {
			"title":       "CLI Command Mode",
			"targetKind":  "command",
			"enabled":     true,
			"priority":    55,
			"description": "Saved CLI command actions: run in a new interactive zsh shell (r), star (*) for universal g ! modal.",
		},
		"minor.link": {
			"title":       "Link Reference Mode",
			"targetKind":  "link",
			"enabled":     true,
			"priority":    70,
			"description": "Custom link actions: open in browser, fetch metadata, summarize with agent, attach to task.",
		},
		"minor.document": {
			"title":       "Document & Artifact Mode",
			"targetKind":  "document",
			"enabled":     true,
			"priority":    70,
			"description": "Artifact actions: open in MTM Web / default app, attach to task, inspect.",
		},
		"minor.snippet": {
			"title":       "Code Snippet Mode",
			"targetKind":  "snippet",
			"enabled":     true,
			"priority":    70,
			"description": "Snippet actions: copy to clipboard, send to agent pane, attach to task.",
		},
		"minor.question": {
			"title":       "Question & Q&A Mode",
			"targetKind":  "question",
			"enabled":     true,
			"priority":    75,
			"description": "Question actions: answer (forwards reply to waiting agent PTY), dismiss, promote to task.",
		},
		"minor.step": {
			"title":       "Pipeline Step Mode",
			"targetKind":  "step",
			"enabled":     true,
			"priority":    70,
			"description": "Edit pipeline step fields inline, add step above/below, reorder, delete.",
		},
		"minor.schedule": {
			"title":       "Schedule & Loop Mode",
			"targetKind":  "schedule",
			"enabled":     true,
			"priority":    70,
			"description": "Toggle recurring agent loops/reminders on/off, trigger immediately, customize interval & action.",
		},
		"minor.pomodoro": {
			"title":       "Pomodoro Timer Mode",
			"targetKind":  "pomodoro",
			"enabled":     true,
			"priority":    75,
			"description": "Start/pause/stop/reset focus timers that dynamically tint UI theme colors.",
		},
		"minor.page": {
			"title":       "Custom Page Mode",
			"targetKind":  "page",
			"enabled":     true,
			"priority":    72,
			"description": "Open, scroll, edit, or pin agent-authored and user-authored custom TUI pages.",
		},
		"minor.side_tabs": {
			"title":       "Side Tabs Mode",
			"when":        "sideTabs==keys && !dotFocused",
			"enabled":     true,
			"priority":    90,
			"description": "The keys are in the list of pages: enter opens, J and K move a page, N starts a group and e names it, - hides, + shows what is hidden, u takes your last change back, p pins, x closes the tab, space opens or closes a group, esc goes back. In the line at the top h and l go and H and L move.",
		},
		"minor.service": {
			"title":       "Running Service Mode",
			"targetKind":  "service",
			"enabled":     true,
			"priority":    72,
			"description": "Manage agent-started local services: open URL (o), stop directly (x), or ask owning agent to stop (X).",
		},
		"minor.summary_report": {
			"title":       "Summary Report Mode",
			"targetKind":  "summary_report",
			"enabled":     true,
			"priority":    72,
			"description": "Status report controls: space preview modal, enter deep-link to Feed/target, U mark read/unread, D mark type don't care.",
		},
		"minor.today": {
			"title":       "Today Mode",
			"targetKind":  "",
			"when":        "page==today",
			"enabled":     true,
			"priority":    70,
			"description": "Today mode controls: browse today & past days (h/l), rollover tasks (R), open detailed action checklist (enter), run sweep (S).",
		},
		"minor.worktree": {
			"title":       "Git Worktree Mode",
			"targetKind":  "worktree",
			"enabled":     true,
			"priority":    70,
			"description": "Register or safely clean up isolated git worktrees linked to pipeline runs and repos.",
		},
		"minor.dir": {
			"title":       "Directory Mode",
			"targetKind":  "dir",
			"enabled":     true,
			"priority":    68,
			"description": "Working directory records assigned to projects.",
		},
		"minor.context": {
			"title":       "Context Item Mode",
			"targetKind":  "context",
			"enabled":     true,
			"priority":    68,
			"description": "Saved project and task context items fetched by agents.",
		},
		"minor.rule": {
			"title":       "Rule Mode",
			"targetKind":  "rule",
			"enabled":     true,
			"priority":    68,
			"description": "Opt-in property-transition rules that execute catalog actions on property changes.",
		},
		"minor.provider_usage": {
			"title":       "Provider Usage Mode",
			"targetKind":  "provider_usage",
			"enabled":     true,
			"priority":    68,
			"description": "Refresh and inspect local quota and token usage across Google, Anthropic, and OpenAI.",
		},
		"minor.integration": {
			"title":       "Integration Mode",
			"targetKind":  "integration",
			"enabled":     true,
			"priority":    68,
			"description": "Verify and manage opt-in external service integrations (Runlayer, Slack, GitHub, Webhooks).",
		},
	}
}

func defaultProfiles() map[string]map[string]any {
	return map[string]map[string]any{
		"claude-opus": {
			"title":          "Claude · Opus (high)",
			"harness":        "claude",
			"model":          "opus",
			"effort":         "high",
			"permissionMode": "default",
			"extraArgs":      "",
		},
		"claude-sonnet": {
			"title":          "Claude · Sonnet (med)",
			"harness":        "claude",
			"model":          "sonnet",
			"effort":         "medium",
			"permissionMode": "auto",
			"extraArgs":      "",
		},
		"codex-high": {
			"title":          "Codex · Default (high)",
			"harness":        "codex",
			"model":          "default",
			"effort":         "high",
			"permissionMode": "auto",
			"extraArgs":      "",
		},
		"agy-neon": {
			"title":          "Antigravity · Neon (high)",
			"harness":        "antigravity",
			"model":          "default",
			"effort":         "high",
			"permissionMode": "auto",
			"extraArgs":      "--effort high",
		},
		"omp-auto": {
			"title":          "OMP · Auto (high)",
			"harness":        "omp",
			"model":          "auto",
			"effort":         "high",
			"permissionMode": "default",
			"extraArgs":      "",
		},
		"shell-local": {
			"title":          "Local Shell (zsh)",
			"harness":        "shell",
			"model":          "local",
			"effort":         "low",
			"permissionMode": "default",
			"extraArgs":      "",
		},
	}
}

func defaultThemes() map[string]map[string]any {
	return map[string]map[string]any{
		"obsidian": {
			"title":   "Obsidian Violet",
			"bg":      "#11111B",
			"surface": "#181825",
			"accent":  "#A78BFA",
			"focus":   "#FF2E97",
			"focusBg": "#361433",
			"text":    "#E2E8F0",
			"muted":   "#64748B",
		},
		"midnight": {
			"title":   "Midnight Cyan",
			"bg":      "#0B1120",
			"surface": "#131C31",
			"accent":  "#38BDF8",
			"focus":   "#FF2E97",
			"focusBg": "#341433",
			"text":    "#F1F5F9",
			"muted":   "#64748B",
		},
		"emerald": {
			"title":   "Emerald Terminal",
			"bg":      "#0B1312",
			"surface": "#121E1C",
			"accent":  "#34D399",
			"focus":   "#FF2E97",
			"focusBg": "#341430",
			"text":    "#ECFDF5",
			"muted":   "#6B7280",
		},
	}
}

func defaultSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"ui.theme": {
			"title":       "Active Theme",
			"value":       "obsidian",
			"valueType":   "ref",
			"targetKind":  "theme",
			"category":    "appearance",
			"description": "Name of active theme record (obsidian, midnight, emerald).",
		},
		"ui.project_theme": {
			"title":       "Apply Active Project Theme",
			"value":       true,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "When scoping to or viewing a project with a themeId, apply that project's color theme.",
		},
		"project.active": {
			"title":       "Active Default Project",
			"value":       "",
			"valueType":   "ref",
			"targetKind":  "project",
			"category":    "projects",
			"description": "Optional default project inherited by newly created tasks, panes, documents, context items, and other records.",
		},
		"project.inherit_pane_cwd": {
			"title":       "Inherit Pane Working Directories Into Project",
			"value":       true,
			"valueType":   "bool",
			"category":    "projects",
			"description": "Automatically assign a pane's working directory (cwd) to its project when spawning or assigning panes.",
		},
		"ui.dot_style": {
			"title": "Dot Strip Style", "value": "blocks", "valueType": "enum",
			"options": []string{"blocks", "labels", "off"}, "category": "appearance",
			"description": "Display links as status blocks or labels, or turn off the strip.",
		},
		"ui.dot_props": {
			"title": "Dot Reference Properties", "value": strings.Join(domain.DefaultDotProps(), ","), "valueType": "string",
			"category": "appearance", "description": "Reference properties to show first, separated by commas or spaces.",
		},
		"ui.dot_max": {
			"title": "Max Dots Per Row", "value": 8, "valueType": "int",
			"category": "appearance", "description": "Maximum visible dots per row (1 to 24).",
		},
		"ui.dot_scroll_margin": {
			"title":       "Dot Stepper Scroll Margin",
			"value":       3,
			"valueType":   "int",
			"category":    "ui",
			"description": "Visible dots remaining toward the edge before the stepper viewport shifts (default 3)",
		},
		"ui.pinned_pages": {
			"title":       "Pinned Top-Bar Pages",
			"value":       "",
			"valueType":   "string",
			"category":    "ui",
			"description": "Comma-separated page IDs or page:<id> refs pinned permanently to the top bar",
		},
		"ui.enum_widget": {
			"title":       "Enum Field Style",
			"value":       "radio",
			"valueType":   "enum",
			"options":     []string{"radio", "dropdown", "multiselect"},
			"category":    "appearance",
			"description": "How enum fields render in forms: radio (inline multiple choice), dropdown (fuzzy autocomplete), or multiselect.",
		},
		"ui.tasks_hub_split": {
			"title": "Show Tasks Hub", "value": true, "valueType": "bool", "category": "layout",
			"description": "Show the task hub beside the outliner when there is room.",
		},
		"ui.tasks_active_in_progress_only": {
			"title": "Active View: In Progress Only", "value": true, "valueType": "bool", "category": "layout",
			"description": "The Active view of Tasks shows tasks in progress, tasks just done, and the focused task. Off: every task that is not done.",
		},
		"ui.tasks_active_done_minutes": {
			"title": "Active View: Keep Done Tasks (minutes)", "value": 30, "valueType": "int", "category": "layout",
			"description": "How long a done task stays in the Active view after it was finished or last focused (0 = it leaves at once, unless focused).",
		},
		"ui.tasks_lane_strip": {
			"title": "Show task lane progress", "value": true, "valueType": "bool", "category": "layout",
			"description": "Show a lane progress strip under each task with linked work.",
		},
		"ui.tasks_tree_folding": {
			"title": "Fold task trees", "value": true, "valueType": "bool", "category": "layout",
			"description": "Allow collapsing and expanding task subtrees in the Tasks outliner and modal.",
		},
		"ui.tasks_hub_page_size": {
			"title": "Task Hub Page Size", "value": 10, "valueType": "int", "category": "layout",
			"description": "How many artifacts or threads a page of the task hub shows, below the pinned ones. 0 shows them all.",
		},
		"ui.tasks_hub_filter_bar": {
			"title": "Show Task Hub Filters", "value": true, "valueType": "bool", "category": "layout",
			"description": "Show the pane filter above a task's threads and the types above its artifacts.",
		},
		"ui.tasks_hub_style": {
			"title": "Task Hub Style", "value": "modern", "valueType": "enum",
			"options": []string{"modern", "classic"}, "category": "layout",
			"description": "How the task hub looks: modern (aligned columns, NEEDS YOU first, chat threads, one-line composer) or classic.",
		},
		"ui.inspector": {
			"title":       "Show Inspector Drawer",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Display live right-hand Inspector showing Top Actions and editable Properties.",
		},
		"ui.relate_top_nouns": {
			"title":       "Relate Picker Top Nouns",
			"value":       "task,project,pane,lane,document,pr,question,command",
			"valueType":   "string",
			"category":    "layout",
			"description": "Comma-separated list of top nouns pinned first in the Relate To (g r) modal.",
		},
		"ui.tasks_stay_on_spawn": {
			"title":       "Stay on Tasks When Spawning Panes",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Keep focus on the Tasks page/thread instead of jumping to Agents or Pipelines when dispatching an agent, running a shell command, or starting a pipeline from Tasks.",
		},
		"ui.confirm_destructive": {
			"title":       "Confirm Destructive Actions",
			"value":       true,
			"valueType":   "bool",
			"category":    "safety",
			"description": "Show a confirmation dialog before archiving/deleting records, stopping panes, cancelling runs, or cleaning up worktrees.",
		},
		"ui.show_archived": {
			"title":       "Show Archived Records",
			"value":       false,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Include archived records across lists and Data Explorer so you can inspect or restore them.",
		},
		"ui.show_2hop": {
			"title":       "Show 2-Hop Connected Graph",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Include 2-hop indirect neighbor records on every Record Show page.",
		},
		"ui.command_target": {
			"title":       "Command List Shows Its Target",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "In the command and action lists, name the record the selected command will act on (the selected one or its nearest parent that fits), or what it will ask for.",
		},
		"ui.command_keys_first": {
			"title":       "Command List Shows Keys First",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "In the command and action lists, show the key, then the name, then the ID. Turn it off to show the ID first and the key last.",
		},
		"ui.actions_group_by_scope": {
			"title":       "Contextual Actions Ordered by Scope",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "In the ; contextual actions list, order and label actions as this noun, then this page, then global. Turn it off for plain catalog order.",
		},
		"ui.actions_show_global": {
			"title":       "Contextual Actions Include Global",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Include global actions after this noun and this page in the ; contextual actions list. Turn it off to show only actions for this noun and this page.",
		},
		"ui.reply_slide": {
			"title":       "Slide the Reply Box Out",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Animate the reply box that opens below a thread. Turn it off to open it at once.",
		},
		"ui.modal_width_pct": {
			"title":       "Modal Width (%)",
			"value":       60,
			"valueType":   "int",
			"category":    "layout",
			"description": "Percentage of terminal width used by modal dialogs, pickers, and forms (30–95).",
		},
		"ui.modal_height_pct": {
			"title":       "Modal Height (%)",
			"value":       60,
			"valueType":   "int",
			"category":    "layout",
			"description": "Percentage of terminal height used by modal dialogs, pickers, and forms (30–95).",
		},
		"ui.expand_modal_width_pct": {
			"title":       "Expanded Card Modal Width (%)",
			"value":       70,
			"valueType":   "int",
			"category":    "layout",
			"description": "Percentage of terminal width used when expanding a Feed card or pane modal (40–95).",
		},
		"ui.expand_modal_height_pct": {
			"title":       "Expanded Card Modal Height (%)",
			"value":       70,
			"valueType":   "int",
			"category":    "layout",
			"description": "Percentage of terminal height used when expanding a Feed card or pane modal (40–95).",
		},
		"ui.feed_layout": {
			"title":       "Feed Card Layout",
			"value":       "columns",
			"valueType":   "enum",
			"options":     []string{"columns", "stacked"},
			"category":    "layout",
			"description": "Feed row layout: columns (gutter + 40% card + side-shell + extra-pane dots) or stacked.",
		},
		"ui.modal_filter_mode": {
			"title":       "Modal Filter Mode",
			"value":       "fuzzy",
			"valueType":   "enum",
			"options":     []string{"fuzzy", "substring", "regex"},
			"category":    "appearance",
			"description": "How searches and dialogs match until you change it with ctrl+r: fuzzy, substring, or regex.",
		},
		"feed.summary_debounce_sec": {
			"title":       "Feed Summary Debounce (sec)",
			"value":       30,
			"valueType":   "int",
			"category":    "performance",
			"description": "Seconds a finished turn must stay unchanged before its summary is written.",
		},
		"feed.hide_exited_panes": {
			"title":       "Hide Exited Panes in Feed",
			"value":       false,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Default the Feed Live-only filter (F l) on startup so panes whose process exited are hidden.",
		},
		"summary.ignored_types": {
			"title":       "Summary Don't-Care Types",
			"value":       "",
			"valueType":   "string",
			"category":    "summary",
			"description": "Comma-separated record kinds marked don't-care and excluded from Status Update summary reports (e.g. link,document).",
		},
		"summary.ignored_sources": {
			"title":       "Summary Don't-Care Sources",
			"value":       "",
			"valueType":   "string",
			"category":    "summary",
			"description": "Comma-separated specific kind:id sources marked don't-care and excluded from Status Update summary reports.",
		},
		"ui.questions_grouped": {
			"title":       "Group Questions on Questions Page",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Organize questions into batch groups on Questions so you can answer a whole set together.",
		},
		"ui.questions_split_sections": {
			"title":       "Split Questions into For Me & My Questions",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Separate Questions into two sections: Questions for Me (agent decisions) and My Questions (owner Q&A log). Disable for one combined list.",
		},
		"ui.activity_page": {
			"title":       "Enable Activity & Background History Page",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Enable the unified chronological Activity timeline (g x) aggregating summary reports, pipeline runs, agent turns, and captured signals.",
		},
		"ui.prompts_page": {
			"title":       "Saved Prompts Nested Navigation",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Use hierarchical folder drill-down and right-hand preview pane on the Saved Prompts page (false = flat list).",
		},
		"ui.fps_cap": {
			"title":       "Frame Rate Cap (Hz)",
			"value":       60,
			"valueType":   "int",
			"category":    "performance",
			"description": "Maximum coalesced PTY redraw frequency to guarantee zero terminal lag.",
		},
		"mux.layout": {
			"title":       "Multiplexer Layout",
			"value":       "grid",
			"valueType":   "enum",
			"options":     []string{"grid", "columns", "stack", "focus"},
			"category":    "multiplexer",
			"description": "Default multi-agent terminal layout (grid, columns, stack, focus).",
		},
		"mux.leader": {
			"title":       "Terminal Leader Key",
			"value":       "ctrl+a",
			"valueType":   "enum",
			"options":     []string{"ctrl+a", "ctrl+b", "ctrl+g", "ctrl+space"},
			"category":    "multiplexer",
			"description": "Leader prefix inside live PTY passthrough mode that mirrors outside keys.",
		},
		"agent.default_harness": {
			"title":       "Default Agent Harness",
			"value":       "claude",
			"valueType":   "ref",
			"targetKind":  "harness",
			"category":    "agents",
			"description": "Default harness when composing new prompts (claude, codex, antigravity, omp).",
		},
		"agent.lane_soft_warnings": {
			"title":       "Lane Tracking Soft Warnings",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Emit non-blocking soft warnings when lanes or spawned panes omit paneId, orchestratorPaneId, or laneId.",
		},
		"input.chord_timeout_ms": {
			"title":       "Chord Sequence Timeout (ms)",
			"value":       0,
			"valueType":   "int",
			"category":    "input",
			"description": "Milliseconds before an in-progress key chord cancels (0 = no timer; press Esc to cancel).",
		},
		"ui.mouse": {
			"title":       "Mouse Support (Click & Scroll)",
			"value":       true,
			"valueType":   "bool",
			"category":    "input",
			"description": "Enable SGR mouse clicking to move focus across top-bar pages, navs, lists, and terminals, plus mouse-wheel scrolling.",
		},
		"task.cascade_done": {
			"title":       "Cascade Done to Subtasks",
			"value":       true,
			"valueType":   "bool",
			"category":    "tasks",
			"description": "When a parent task is marked done, automatically mark all of its descendant subtasks done too.",
		},
		"pipeline.worktree_cleanup_delay_sec": {
			"title":       "Worktree Auto-Cleanup Delay (sec)",
			"value":       300,
			"valueType":   "int",
			"category":    "pipelines",
			"description": "Seconds to wait after a pipeline run passes before auto-removing its clean, merged worktree (0 disables auto-delete).",
		},
		"pipeline.auto_worktree": {
			"title":       "Auto-Isolate Pipeline Runs in Git Worktree",
			"value":       true,
			"valueType":   "bool",
			"category":    "pipelines",
			"description": "Automatically isolate pipeline runs into a git worktree when not already running inside one.",
		},
		"ui.tasks_modal_width_pct": {
			"title":       "Tasks Modal Width (%)",
			"value":       86,
			"valueType":   "int",
			"category":    "ui",
			"description": "Width percentage of the Tasks modal (50-95).",
		},
		"ui.tasks_layout": {
			"title": "Tasks Page Layout", "value": "lanes", "valueType": "enum", "options": []string{"lanes", "split"}, "category": "layout", "description": "Tasks page: lanes (one-line rows in columns over the whole page; enter opens the task drawer) or split (tree and hub side by side).",
		},
		"ui.tasks_drawer_width_pct": {
			"title": "Tasks Drawer Width (%)", "value": 42, "valueType": "int", "category": "ui",
			"description": "Share of the Tasks page left to the task list beside the hub or its drawer (25-70; resize with - / +).",
		},
		"ui.agents_focus_strip": {
			"title":       "Agents Focus Strip",
			"value":       "dots",
			"valueType":   "enum",
			"options":     []string{"dots", "list", "off"},
			"category":    "agents",
			"description": "Show a compact pane list or dot strip on Agents in focus/zoom mode.",
		},
		"ui.agents_pipeline_single_slot": {
			"title":       "Collapse Pipeline Panes to Single Slot",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Collapse all panes belonging to the same pipeline run into a single tile slot on Agents with a stage switcher.",
		},
		"ui.pane_on_exit": {
			"title":       "Pane Exit Behavior",
			"value":       "remove",
			"valueType":   "enum",
			"options":     []string{"remove", "detach"},
			"category":    "agents",
			"description": "When a terminal or agent process exits: remove (auto-detach, close/hide pane, focus next) or detach (auto-detach and keep visible).",
		},
		"ui.artifacts_by_kind": {
			"title":       "Separate Artifact Sections by Type",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Break artifacts and questions into separate per-type sections with independent pagers (hides empty types). Disable to use one combined Artifacts section.",
		},
		"ui.data_tree_default": {
			"title":       "Default Hierarchical Nouns to Tree View",
			"value":       false,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Default any noun with a parent property (such as lane or task) to Tree view on the Data page instead of Table view (press f to cycle Table/Tree).",
		},
		"ui.pipelines_lanes_first": {
			"title":       "Pipelines Page Lanes-First Accordion",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the expandable Lanes accordion tree with segmented status progress bars as the main section of the Pipelines page.",
		},
		"ui.data_cell_focus": {
			"title":       "Cell-First Focus on Data Tables",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Default the Data Explorer table to cell-level focus instead of row-level focus (press m to cycle cell/row/column).",
		},
		"ui.readline_wrap": {
			"title":       "Wrap Readline List Navigation",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Wrap ctrl+n/ctrl+p around top/bottom of lists, pickers, and panes",
		},
		"ui.about_changelog": {
			"title":       "What's New in About",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the What's new list in About, with what an update brings on top. Off: only the versions, in sections.",
		},
		"ui.changelog_rich_terms": {
			"title":       "Style Key Terms in Changelog",
			"value":       true,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "Highlight key concepts (Cyan underline), setting IDs (Violet), and keybindings (Amber) distinctly in What's new and About.",
		},
		"ui.feed_side_focus": {
			"title":       "Feed Interactive Side Terminals",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Enable column focus, promotion, and direct terminal attach on Feed side-shell cards and extra side-pane dots.",
		},
		"ui.multiline_compact_fields": {
			"title":       "Compact Multi-Line Text Fields",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Start text fields as 1 compact line and expand on insert/configured mode, showing a (+NL) line-count indicator when collapsed. Disable to keep multi-line fields always expanded.",
		},
		"ui.attachment_pills": {
			"title":       "Compact Attachment Pills",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Display @<abs_path> attachment mentions in Composer, Input, and Form text fields as compact [📎 filename] pills while keeping exact paths in the buffer. Disable to render raw paths.",
		},
		"ui.scrolloff": {
			"title":       "Scrolloff Margin",
			"value":       3,
			"valueType":   "int",
			"category":    "ui",
			"description": "Minimum rows kept ahead of the cursor before scrolling lists (Vim scrolloff; 0 disables).",
		},
		"ui.noun_default_show_view": {
			"title":       "Use Per-Noun Default Show View",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Use each noun schema's default Show view (showView / views.show) and per-view overrides when opening records. Turn off to always use the generic record.show page.",
		},
		"ui.tasks_wrap": {
			"title":       "Wrap Tasks Without Ellipsis",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Wrap task titles without ellipsis overflow whenever a task has no body property.",
		},
		"ui.tasks_expand_max_lines": {
			"title":       "Focused Task Max Lines",
			"value":       8,
			"valueType":   "int",
			"category":    "layout",
			"description": "Maximum lines an inline-focused task expands to in the Tasks outliner and modal. 0 removes the cap.",
		},
		"ui.tasks_detail_right": {
			"title":       "Show Full Task Body in Right Column",
			"value":       false,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Keep left-tree task rows compact when focused and show the full title and body in the right detail column.",
		},
		"ui.tasks_tree_layout": {
			"title":       "Tasks Tree Layout",
			"value":       "classic",
			"valueType":   "enum",
			"options":     []string{"classic", "outline"},
			"category":    "layout",
			"description": "Tasks tree style: classic (indented tree) or outline (low-indent Markdown H1/H2 headings with bulleted leaves).",
		},
		"ui.tasks_root_spacing": {
			"title":       "Tasks Root Whitespace",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Keep at least 1 blank line above non-first root-level tasks in the Tasks outliner and modal.",
		},
		"ui.tasks_sticky_ancestors": {
			"title":       "Sticky Task Ancestor Headers",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Pin scrolled-off ancestor tasks (up to 3 levels) at the top of the Tasks viewport while scrolling deep trees.",
		},
		"ui.scope_enabled": {
			"title":       "Enable Workspace Scopes",
			"value":       true,
			"valueType":   "bool",
			"category":    "workspace",
			"description": "Enable first-class workspace scopes (g w) across Feed, Agents, Tasks, and Data.",
		},
		"scope.active": {
			"title":       "Active Workspace Scope",
			"value":       "",
			"valueType":   "ref",
			"targetKind":  "scope",
			"category":    "workspace",
			"description": "Currently active workspace scope record ID (empty for global unscoped view).",
		},
		"ui.dot_noun_glyphs": {
			"title":       "Dot Noun Glyphs & Colors",
			"value":       true,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "Use each noun's schema glyph and color for plain dot links; override color only when a record conveys active, alert, unread, or task completion state.",
		},
		"ui.dot_excluded_kinds": {
			"title":       "Excluded Dot Noun Kinds",
			"value":       "",
			"valueType":   "string",
			"category":    "appearance",
			"description": "Comma-separated noun kinds excluded from dot strips and dot.list (e.g. pane,harness,turn). Leave empty to follow view defaults.",
		},
		"ui.dot_container_focus": {
			"title":       "Directional Container Focus",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Allow directional motion into containers such as dot bars and filter bars, using enter to browse inside and esc to leave.",
		},
		"ui.indicators_help": {
			"title":       "Rendered Indicators Help Modal",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Enable the Rendered Indicators Help modal (g ?) showing live on-screen indicator counts, meanings, and owner highlighting.",
		},
		"ui.tasks_thread_cards": {
			"title":       "Tasks > Threads Boxed Cards",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Render Tasks > Threads as 1 boxed thread card per pane with horizontal turn edges, taller prompt/response preview, and dots (disable for per-turn pages).",
		},
		"ui.tasks_active_panes_dock": {
			"title":       "Tasks Active Panes Dock",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the collapsible Active Panes dock at the bottom of the Tasks page (one line per live pane with last prompt summary and running time; ctrl+w j/k to focus, g h d to hide).",
		},
		"ui.tasks_lane_grouping": {
			"title":       "Tasks > Lanes Grouping Mode",
			"value":       "auto",
			"valueType":   "enum",
			"options":     []string{"auto", "wave", "feature", "both", "tree"},
			"category":    "ui",
			"description": "Default parent grouping on Tasks > Lanes: auto picks wave whenever any lane is running, else tree (cycle live with v).",
		},
		"ui.custom_tag_views": {
			"title":       "Tasks Custom Multi-Tag Views",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show saved tag-based scope records as custom ANY-match views in the Tasks view bar and view cycler.",
		},
		"signals.coalesce_continuations": {
			"title":       "Coalesce Rapid Signal Continuations",
			"value":       true,
			"valueType":   "bool",
			"category":    "signals",
			"description": "Update recent artifacts from the same pane in place during rapid typing or streaming instead of creating duplicate records.",
		},
		"ui.dynamic_verbs": {
			"title":       "Expose Live Composed Verbs",
			"value":       true,
			"valueType":   "bool",
			"category":    "automation",
			"description": "Dynamically project enabled kind=verb records into MCP tools/list, CLI commands, and the Command Palette without restarting.",
		},
		"ui.filter_highlight": {
			"title":       "Highlight Filter Matches",
			"value":       true,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "Highlight matching query spans in filtered lists, tables, and config views using a semantic non-Focus color.",
		},
		"ui.contextual_settings": {
			"title":       "Scope Contextual Settings Modal (g ,)",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Scope the g , settings modal to settings relevant to the active page plus global ui.* settings (disable to show all settings by default).",
		},
		"rules.enabled": {
			"title":       "Enable Property-Transition Rules",
			"value":       true,
			"valueType":   "bool",
			"category":    "automation",
			"description": "Globally enable or disable execution of enabled opt-in property-transition rules.",
		},
		"ui.tasks_gutter_styling": {
			"title":       "Tasks Gutter & Priority Styling",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Style task rows and left gutter distinctly by priority and status.",
		},
		"ui.tasks_keep_spacers": {
			"title":       "Keep Tasks Blank Spacers",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Keep blank spacer lines created in the Tasks tree editor while trimming a trailing blank line on Escape.",
		},
		"ui.inline_autotag": {
			"title":       "Inline #tag Auto-Extraction",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Automatically extract inline #tag tokens from titles and bodies onto record tags.",
		},
		"ui.copy_mode_inline": {
			"title":       "Inline Terminal Copy Mode",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Render terminal copy mode inline inside the pane viewport while preserving ANSI/VT colors.",
		},
		"usage.providers_enabled": {
			"title":       "Tracked Usage Providers",
			"value":       "google,anthropic,openai",
			"valueType":   "string",
			"category":    "agents",
			"description": "Comma-separated AI providers tracked by usage.refresh.",
		},
		"ui.files_page_default_view": {
			"title":       "Files Page Default View",
			"value":       "tree",
			"valueType":   "enum",
			"options":     []string{"tree", "miller", "telescope", "commander", "grid"},
			"category":    "ui",
			"description": "Default view layout when opening the Files page (g f).",
		},
		"ui.files_modal_default_view": {
			"title":       "File Picker Modal Default View",
			"value":       "commander",
			"valueType":   "enum",
			"options":     []string{"commander", "telescope", "miller", "tree", "grid"},
			"category":    "ui",
			"description": "Default view layout when opening the File Picker modal.",
		},
		"ui.prototypes_rich_theme": {
			"title":       "Prototypes Rich Theme",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Enable tasteful color accents, breathing whitespace, and switchable template navigation on the Prototypes showcase.",
		},
		"ui.tasks_cmd_strip": {
			"title":       "Tasks Command Strip",
			"value":       "focused",
			"valueType":   "enum",
			"options":     []string{"focused", "always", "off"},
			"category":    "ui",
			"description": "Show project-styled running pane icons, lane progress squares, and focused noun-count icons under Tasks rows.",
		},
		"ui.agents_side_dock": {
			"title":       "Agents Side-Pane Dock",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show the toggleable companion side-pane dock on Agents when a pane has child shells or editors.",
		},
		"ui.pane_safe_archive_sec": {
			"title":       "Pane Safe Archive Delay (sec)",
			"value":       10,
			"valueType":   "int",
			"category":    "agents",
			"description": "Seconds to delay killing a live pane after archiving on Agents so u can undo (0 kills immediately).",
		},
		"ui.bulk_marks_enabled": {
			"title":       "Enable Universal Bulk Marks",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Enable universal record marking and bulk actions on marked sets.",
		},
		"ui.sys_stats": {
			"title":       "Status Bar System Stats",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show non-blocking CPU, RAM, and Disk usage (Bright vs System / Total) in the bottom-left status bar.",
		},
		"ui.sys_stats_warn_pct": {
			"title":       "System Stats Warning Threshold (%)",
			"value":       80,
			"valueType":   "int",
			"category":    "ui",
			"description": "System resource percentage at which bottom-left stats highlight Amber.",
		},
		"ui.sys_stats_error_pct": {
			"title":       "System Stats Error Threshold (%)",
			"value":       92,
			"valueType":   "int",
			"category":    "ui",
			"description": "System resource percentage at which bottom-left stats highlight Rose.",
		},
		"ui.tag_filter_active_only": {
			"title":       "Filter Tag Pickers to Active Tags",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Only show tags that currently have at least one active record in tag filter pickers.",
		},
		"shell.default_output_mode": {
			"title":       "Default Shell Output Mode",
			"value":       "interactive",
			"valueType":   "enum",
			"options":     []string{"interactive", "temp_artifact", "prompt_save"},
			"category":    "agents",
			"description": "Default output mode for shell.run (interactive pane, temporary snippet artifact, or saved command).",
		},
		"extensions.enabled": {
			"title":       "Enable CLI Extensions & Actions",
			"value":       true,
			"valueType":   "bool",
			"category":    "automation",
			"description": "Enable bright-* PATH extension discovery and execution of extension and cli_action commands.",
		},
	}
}

func seedDefaultRules(ctx context.Context, s *Store) (int, error) {
	rules := []struct {
		id    string
		props map[string]any
	}{
		{
			id: "rule-done-summarize",
			props: map[string]any{
				"title":        "Summarize task when done",
				"description":  "Opt-in starter rule: refresh summary report when task.status transitions to done.",
				"enabled":      false,
				"targetKind":   "task",
				"property":     "status",
				"fromValue":    "",
				"toValue":      "done",
				"phase":        domain.RulePhaseAfter,
				"action":       "summary.refresh",
				"actionArgs":   map[string]any{"taskId": "$id"},
				"priority":     50,
				"stopOnError":  false,
				"triggerCount": 0,
			},
		},
		{
			id: "rule-lane-review-tag",
			props: map[string]any{
				"title":        "Summarize lane when entering review",
				"description":  "Opt-in starter rule: refresh lane summary report when lane.laneStatus transitions to review.",
				"enabled":      false,
				"targetKind":   "lane",
				"property":     "laneStatus",
				"fromValue":    "",
				"toValue":      "review",
				"phase":        domain.RulePhaseAfter,
				"action":       "summary.refresh",
				"actionArgs":   map[string]any{"laneId": "$id"},
				"priority":     50,
				"stopOnError":  false,
				"triggerCount": 0,
			},
		},
		{
			id: "rule-blocked-priority",
			props: map[string]any{
				"title":        "Escalate blocked task to P0",
				"description":  "Opt-in starter rule: set task.priority to p0 when task.status transitions to blocked.",
				"enabled":      false,
				"targetKind":   "task",
				"property":     "status",
				"fromValue":    "",
				"toValue":      "blocked",
				"phase":        domain.RulePhaseAfter,
				"action":       "record.set",
				"actionArgs":   map[string]any{"kind": "$kind", "id": "$id", "key": "priority", "value": "p0"},
				"priority":     60,
				"stopOnError":  false,
				"triggerCount": 0,
			},
		},
	}
	created := 0
	for _, r := range rules {
		added, err := ensureCounted(ctx, s, "rule", r.id, r.props)
		if err != nil {
			return created, err
		}
		if added {
			created++
		}
	}
	return created, nil
}

func seedDefaultProviderUsageAndIntegrations(ctx context.Context, s *Store) (int, error) {
	usages := []struct {
		id    string
		props map[string]any
	}{
		{
			id: "usage-google",
			props: map[string]any{
				"title":          domain.ProviderDisplayTitle(domain.ProviderGoogle),
				"provider":       domain.ProviderGoogle,
				"accountLabel":   "",
				"plan":           "",
				"status":         domain.UsageStatusUnknown,
				"dailyUsedPct":   0,
				"weeklyUsedPct":  0,
				"sessionUsedPct": 0,
				"tokensUsed":     0,
				"costUsd":        0,
				"resetAt":        "",
				"source":         "uninitialized",
				"checkedAt":      "",
				"notes":          "Run usage.refresh to inspect local Antigravity / Gemini quota & Bright activity.",
			},
		},
		{
			id: "usage-anthropic",
			props: map[string]any{
				"title":          domain.ProviderDisplayTitle(domain.ProviderAnthropic),
				"provider":       domain.ProviderAnthropic,
				"accountLabel":   "",
				"plan":           "",
				"status":         domain.UsageStatusUnknown,
				"dailyUsedPct":   0,
				"weeklyUsedPct":  0,
				"sessionUsedPct": 0,
				"tokensUsed":     0,
				"costUsd":        0,
				"resetAt":        "",
				"source":         "uninitialized",
				"checkedAt":      "",
				"notes":          "Run usage.refresh to inspect local ~/.claude stats & Bright activity.",
			},
		},
		{
			id: "usage-openai",
			props: map[string]any{
				"title":          domain.ProviderDisplayTitle(domain.ProviderOpenAI),
				"provider":       domain.ProviderOpenAI,
				"accountLabel":   "",
				"plan":           "",
				"status":         domain.UsageStatusUnknown,
				"dailyUsedPct":   0,
				"weeklyUsedPct":  0,
				"sessionUsedPct": 0,
				"tokensUsed":     0,
				"costUsd":        0,
				"resetAt":        "",
				"source":         "uninitialized",
				"checkedAt":      "",
				"notes":          "Run usage.refresh to inspect local ~/.codex session rate limits & Bright activity.",
			},
		},
	}
	created := 0
	for _, u := range usages {
		added, err := ensureCounted(ctx, s, "provider_usage", u.id, u.props)
		if err != nil {
			return created, err
		}
		if added {
			created++
		}
	}

	integrations := []struct {
		id    string
		props map[string]any
	}{
		{
			id: "int-runlayer",
			props: map[string]any{
				"title":           "Runlayer",
				"provider":        "runlayer",
				"enabled":         false,
				"endpoint":        "",
				"authKind":        "env",
				"envVar":          "RUNLAYER_API_KEY",
				"channelOrScope":  "",
				"syncIntervalSec": 300,
				"lastSyncAt":      "",
				"status":          domain.IntegrationStatusDisabled,
				"notes":           "Opt-in Runlayer integration template. Set RUNLAYER_API_KEY in your environment and toggle enabled=true.",
			},
		},
		{
			id: "int-slack",
			props: map[string]any{
				"title":           "Slack",
				"provider":        "slack",
				"enabled":         false,
				"endpoint":        "",
				"authKind":        "env",
				"envVar":          "SLACK_BOT_TOKEN",
				"channelOrScope":  "",
				"syncIntervalSec": 300,
				"lastSyncAt":      "",
				"status":          domain.IntegrationStatusDisabled,
				"notes":           "Opt-in Slack integration template. Set SLACK_BOT_TOKEN in your environment, set channelOrScope, and toggle enabled=true.",
			},
		},
	}
	for _, item := range integrations {
		added, err := ensureCounted(ctx, s, "integration", item.id, item.props)
		if err != nil {
			return created, err
		}
		if added {
			created++
		}
	}
	return created, nil
}

func seedDefaultPrompts(ctx context.Context, s *Store) error {
	defaults := []struct {
		id         string
		targetNoun string
		props      map[string]any
	}{
		{
			id:         "prompt-summary-task",
			targetNoun: "task",
			props: map[string]any{
				"title":      "Task Progress Summary",
				"category":   "summarize",
				"scopeKind":  "kind",
				"group":      "daily",
				"targetKind": "task",
				"body":       "Summarize the current task state, completed work, blockers, and concrete next step in 3 concise bullets.",
				"tags":       []string{"summarize", "daily"},
			},
		},
		{
			id:         "prompt-summary-pane",
			targetNoun: "pane",
			props: map[string]any{
				"title":      "Agent Pane Turn Digest",
				"category":   "summarize",
				"scopeKind":  "kind",
				"group":      "digest",
				"targetKind": "pane",
				"body":       "Summarize what the agent pane changed, tests run, and any open questions or failures.",
				"tags":       []string{"summarize", "digest"},
			},
		},
		{
			id:         "prompt-summary-turn",
			targetNoun: "turn",
			props: map[string]any{
				"title":      "Single Turn One-Line Summary",
				"category":   "summarize",
				"scopeKind":  "kind",
				"group":      "digest",
				"targetKind": "turn",
				"body":       "Write a crisp 1-line outcome summary of this turn focused on observable results.",
				"tags":       []string{"summarize", "digest"},
			},
		},
		{
			id: "prompt-general-review",
			props: map[string]any{
				"title":     "Code Diff Review",
				"category":  "review",
				"scopeKind": "general",
				"body":      "Review the diff for correctness bugs, race conditions, security issues, and encapsulation leaks.",
				"tags":      []string{"review"},
			},
		},
	}
	for _, p := range defaults {
		if err := ensure(ctx, s, "prompt", p.id, p.props); err != nil {
			return err
		}
		if p.targetNoun != "" {
			_, err := s.Relate(ctx,
				domain.Ref{Kind: "noun", ID: p.targetNoun},
				"summary_prompt",
				domain.Ref{Kind: "prompt", ID: p.id},
				nil,
			)
			if lockedOut(err) != nil {
				return err
			}
		}
	}
	return nil
}
