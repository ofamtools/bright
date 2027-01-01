package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// VerbActionID returns the canonical action identifier for a kind="verb" record.
func VerbActionID(rec domain.Record) string {
	if id := strings.TrimSpace(rec.StringProp("actionId")); id != "" {
		return id
	}
	noun := strings.TrimSpace(rec.StringProp("noun"))
	verb := strings.TrimSpace(rec.StringProp("verb"))
	if noun != "" && verb != "" {
		return noun + "." + verb
	}
	if verb != "" {
		return "verb." + verb
	}
	rawID := strings.TrimSpace(rec.ID)
	if rawID == "" {
		return ""
	}
	if strings.Contains(rawID, ".") {
		return rawID
	}
	return "verb." + rawID
}

// IsVerbActive reports whether a kind="verb" record is enabled and not archived.
func IsVerbActive(rec domain.Record) bool {
	if rec.Kind != "verb" {
		return false
	}
	if rec.BoolProp("archived") {
		return false
	}
	if st := strings.ToLower(strings.TrimSpace(rec.StringProp("status"))); st == "disabled" || st == "archived" {
		return false
	}
	if raw, exists := rec.Props["enabled"]; exists && raw != nil {
		return rec.BoolProp("enabled")
	}
	return true
}

// ParseVerbParams decodes a verb record's `params` property into typed catalog.ParamSpecs.
func ParseVerbParams(raw any) []catalog.ParamSpec {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var decoded any
		if err := json.Unmarshal([]byte(s), &decoded); err != nil {
			return nil
		}
		raw = decoded
	}
	if m, ok := raw.(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]catalog.ParamSpec, 0, len(keys))
		for _, k := range keys {
			p := catalog.ParamSpec{Name: k, Type: "string"}
			if typ, ok := m[k].(string); ok && strings.TrimSpace(typ) != "" {
				p.Type = strings.TrimSpace(typ)
			}
			out = append(out, p)
		}
		return out
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []catalog.ParamSpec
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	for i := range out {
		if strings.TrimSpace(out[i].Type) == "" {
			out[i].Type = "string"
		}
	}
	return out
}

// VerbRecordSteps loads executable pipeline.StepSpecs from a kind="verb" record,
// supporting attached `has_step` records, inline `steps`, and `composes` aliases.
func VerbRecordSteps(ctx context.Context, st *store.Store, rec domain.Record) []pipeline.StepSpec {
	if st != nil {
		if recs, err := pipeline.LoadStepRecords(ctx, st, rec); err == nil && len(recs) > 0 {
			return pipeline.StepSpecs(recs)
		}
	}
	if steps := parseStepsProp(rec.Props["steps"]); len(steps) > 0 {
		return steps
	}
	if rawComp, ok := rec.Props["composes"]; ok && rawComp != nil {
		if comp := parseCompositionSteps(rawComp); len(comp) > 0 {
			return compositionToStepSpecs(comp)
		}
	}
	return nil
}

// VerbRecordToSpec projects a live kind="verb" store record into a catalog.ActionSpec
// usable identically across MCP tools/list, CLI subcommands, and the Command Palette.
func VerbRecordToSpec(rec domain.Record) catalog.ActionSpec {
	id := VerbActionID(rec)
	noun := strings.TrimSpace(rec.StringProp("noun"))
	verb := strings.TrimSpace(rec.StringProp("verb"))
	if parts := strings.SplitN(id, ".", 2); len(parts) == 2 {
		if noun == "" {
			noun = parts[0]
		}
		if verb == "" {
			verb = parts[1]
		}
	}
	if noun == "" {
		noun = "verb"
	}
	if verb == "" {
		verb = id
	}
	title := cmp.Or(strings.TrimSpace(rec.StringProp("title")), id)
	desc := cmp.Or(strings.TrimSpace(rec.StringProp("description")), "Composed verb: "+title)
	tier := cmp.Or(strings.TrimSpace(rec.StringProp("tier")), "high")
	mode := cmp.Or(strings.TrimSpace(rec.StringProp("mode")), "normal")
	shortLabel := cmp.Or(strings.TrimSpace(rec.StringProp("shortLabel")), title)

	spec := catalog.ActionSpec{
		ID:          id,
		Noun:        noun,
		Verb:        verb,
		Title:       title,
		Description: desc,
		Tier:        tier,
		Mode:        mode,
		DefaultKey:  strings.TrimSpace(rec.StringProp("defaultKey")),
		ShortLabel:  shortLabel,
		When:        strings.TrimSpace(rec.StringProp("when")),
		Params:      ParseVerbParams(rec.Props["params"]),
		Destructive: rec.BoolProp("destructive"),
		Single:      rec.BoolProp("single"),
		Sends:       rec.BoolProp("sends"),
	}
	if eff := catalog.ActionEffect(strings.TrimSpace(rec.StringProp("effect"))); eff != "" && eff.Valid() {
		spec.Effect = eff
	}
	steps := parseStepsProp(rec.Props["steps"])
	for _, st := range steps {
		if strings.TrimSpace(st.Action) != "" {
			spec.Composes = append(spec.Composes, catalog.CompositionStep{
				Action: st.Action,
				Args:   st.Args,
			})
		}
	}
	return spec
}

// DynamicVerbsEnabled reports whether live kind="verb" projection is enabled
// (controlled by setting:ui.dynamic_verbs; defaults to true when unset).
func (d *Dispatcher) DynamicVerbsEnabled(ctx context.Context) bool {
	return d.store != nil && d.store.SettingBool(ctx, "ui.dynamic_verbs", true)
}

// DynamicActionSpecs returns all active, non-archived kind="verb" records projected
// into deterministic catalog.ActionSpecs (excluding built-in catalog IDs).
func (d *Dispatcher) DynamicActionSpecs(ctx context.Context) []catalog.ActionSpec {
	if !d.DynamicVerbsEnabled(ctx) {
		return nil
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "verb"})
	if err != nil || len(recs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]catalog.ActionSpec, 0, len(recs))
	for _, rec := range recs {
		if !IsVerbActive(rec) {
			continue
		}
		spec := VerbRecordToSpec(rec)
		if spec.ID == "" || seen[spec.ID] {
			continue
		}
		if d.catalog != nil {
			if _, builtin := d.catalog.Get(spec.ID); builtin {
				continue
			}
		}
		seen[spec.ID] = true
		out = append(out, spec)
	}
	slices.SortFunc(out, func(a, b catalog.ActionSpec) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// AllActionSpecs returns every static catalog ActionSpec followed by all live dynamic verbs.
func (d *Dispatcher) AllActionSpecs(ctx context.Context) []catalog.ActionSpec {
	var base []catalog.ActionSpec
	if d.catalog != nil {
		base = d.catalog.All()
	}
	dyn := d.DynamicActionSpecs(ctx)
	if len(dyn) == 0 {
		return base
	}
	out := make([]catalog.ActionSpec, 0, len(base)+len(dyn))
	out = append(out, base...)
	out = append(out, dyn...)
	return out
}

// ResolveActionSpec looks up an ActionSpec by ID across static catalog entries and live verbs.
func (d *Dispatcher) ResolveActionSpec(ctx context.Context, actionID string) (catalog.ActionSpec, bool) {
	if d.catalog != nil {
		if spec, ok := d.catalog.Get(actionID); ok {
			return spec, true
		}
	}
	spec, _, _, ok := d.lookupDynamicVerb(ctx, actionID)
	return spec, ok
}

// FindActionByNounVerb resolves a CLI noun+verb pair across static catalog entries and live verbs.
func (d *Dispatcher) FindActionByNounVerb(ctx context.Context, noun, verb string) (catalog.ActionSpec, bool) {
	if d.catalog != nil {
		if spec, ok := d.catalog.FindByNounVerb(noun, verb); ok {
			return spec, true
		}
	}
	targetID := noun + "." + verb
	for _, spec := range d.DynamicActionSpecs(ctx) {
		if spec.ID == targetID || (spec.Noun == noun && spec.Verb == verb) {
			return spec, true
		}
	}
	return catalog.ActionSpec{}, false
}

// SubscribeVerbs registers a callback invoked whenever a kind="verb" record or
// setting:ui.dynamic_verbs mutates in the backing store.
func (d *Dispatcher) SubscribeVerbs(fn func(domain.Event)) func() {
	if d.store == nil || fn == nil {
		return func() {}
	}
	return d.store.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind == "verb" || (ev.Ref.Kind == "setting" && ev.Ref.ID == "ui.dynamic_verbs") {
			fn(ev)
		}
	})
}

func (d *Dispatcher) lookupDynamicVerb(ctx context.Context, actionID string) (catalog.ActionSpec, []pipeline.StepSpec, domain.Record, bool) {
	if !d.DynamicVerbsEnabled(ctx) {
		return catalog.ActionSpec{}, nil, domain.Record{}, false
	}
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return catalog.ActionSpec{}, nil, domain.Record{}, false
	}
	// Fast direct lookup when record ID equals actionID (or short ID after "verb.").
	directIDs := []string{actionID}
	if trimmed, ok := strings.CutPrefix(actionID, "verb."); ok && trimmed != "" {
		directIDs = append(directIDs, trimmed)
	}
	for _, id := range directIDs {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "verb", ID: id}); err == nil && IsVerbActive(rec) {
			if VerbActionID(rec) == actionID {
				return VerbRecordToSpec(rec), VerbRecordSteps(ctx, d.store, rec), rec, true
			}
		}
	}
	// Fallback scan for verbs whose actionId property differs from their record ID.
	recs, err := d.store.List(ctx, domain.Query{Kind: "verb"})
	if err != nil {
		return catalog.ActionSpec{}, nil, domain.Record{}, false
	}
	for _, rec := range recs {
		if !IsVerbActive(rec) {
			continue
		}
		if VerbActionID(rec) == actionID {
			return VerbRecordToSpec(rec), VerbRecordSteps(ctx, d.store, rec), rec, true
		}
	}
	// No verb has this action ID: a verb record's own ID names it too, as in verb.run.
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "verb", ID: actionID}); err == nil && IsVerbActive(rec) {
		return VerbRecordToSpec(rec), VerbRecordSteps(ctx, d.store, rec), rec, true
	}
	return catalog.ActionSpec{}, nil, domain.Record{}, false
}

func (d *Dispatcher) executeSteps(ctx context.Context, callerID, title string, spec catalog.ActionSpec, steps []pipeline.StepSpec, merged map[string]any, legacyInherit bool) (Result, error) {
	if len(steps) == 0 {
		return Result{}, fmt.Errorf("composed verb %q has no steps", callerID)
	}
	scope, cwd := d.buildStepScope(ctx, spec, merged)

	runSteps := make([]pipeline.StepSpec, len(steps))
	for i, st := range steps {
		cp := st
		if legacyInherit && (strings.TrimSpace(cp.Kind) == "" || strings.EqualFold(cp.Kind, "record")) {
			if len(cp.Args) == 0 || !pipeline.HasVarRef(cp.Args) {
				combined := make(map[string]any, len(merged)+len(cp.Args))
				maps.Copy(combined, merged)
				maps.Copy(combined, cp.Args)
				cp.Args = combined
			}
		}
		runSteps[i] = cp
	}

	var last Result // an answer of the last step is the answer of all
	var warned []string
	seqRes, err := pipeline.RunSequence(ctx, runSteps, pipeline.SequenceOptions{
		MayStart: mayStart,
		CallerID: callerID,
		Scope:    scope,
		Cwd:      cwd,
		Invoker: func(stepCtx context.Context, subAction string, stepArgs map[string]any) (any, error) {
			subRes, err := d.Execute(stepCtx, subAction, stepArgs)
			if err != nil {
				return nil, err
			}
			last = subRes
			warned = append(warned, subRes.Warnings...)
			if subRes.Data != nil {
				return subRes.Data, nil
			}
			return subRes.Message, nil
		},
	})
	if err != nil {
		return Result{}, err
	}
	res := Result{
		ActionID: callerID,
		Message:  fmt.Sprintf("Executed %s (%d steps)", cmp.Or(title, callerID), len(seqRes.Steps)),
		Data:     seqRes,
		Warnings: warned,
	}
	if _, answers := last.Answer(); !answers {
		res.Done = seqRes
	}
	return res, nil
}

func (d *Dispatcher) buildStepScope(ctx context.Context, spec catalog.ActionSpec, merged map[string]any) (pipeline.Scope, string) {
	scope := pipeline.Scope{
		Args: merged,
	}
	cwd := strArg(merged, "cwd")

	// Resolve $focus (explicit override -> focusKind/focusId -> live focus provider).
	if rawFocus, ok := merged["$focus"]; ok && rawFocus != nil {
		scope.Focus = rawFocus
	} else if fKind, fID := strArg(merged, "focusKind"), strArg(merged, "focusId"); fKind != "" && fID != "" {
		if d.store != nil {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: fKind, ID: fID}); err == nil {
				scope.Focus = rec
			}
		}
		if scope.Focus == nil {
			scope.Focus = map[string]any{"kind": fKind, "id": fID}
		}
	} else if focus := d.focusSnapshot(ctx); focus != nil {
		scope.Focus = focus
	}

	// Resolve $task (explicit override -> taskId -> kind=="task"&id -> focused task).
	if rawTask, ok := merged["$task"]; ok && rawTask != nil {
		scope.Task = rawTask
	} else if d.store != nil {
		taskID := strArg(merged, "taskId")
		if taskID == "" && (strArg(merged, "kind") == "task" || spec.Noun == "task") {
			taskID = strArg(merged, "id")
		}
		if taskID != "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
				scope.Task = rec
				if cwd == "" {
					cwd = rec.StringProp("cwd")
				}
			}
		}
	}
	if scope.Task == nil {
		if fRec, ok := scope.Focus.(domain.Record); ok && fRec.Kind == "task" {
			scope.Task = fRec
			if cwd == "" {
				cwd = fRec.StringProp("cwd")
			}
		}
	}

	// Resolve $record (explicit override -> kind+id -> spec.Noun+id -> $task -> $focus).
	if rawRec, ok := merged["$record"]; ok && rawRec != nil {
		scope.Record = rawRec
	} else if d.store != nil {
		recKind := cmp.Or(strArg(merged, "kind"), spec.Noun)
		recID := strArg(merged, "id")
		if recKind != "" && recID != "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: recKind, ID: recID}); err == nil {
				scope.Record = rec
				if cwd == "" {
					cwd = rec.StringProp("cwd")
				}
			}
		}
	}
	if scope.Record == nil {
		if scope.Task != nil {
			scope.Record = scope.Task
		} else if scope.Focus != nil {
			scope.Record = scope.Focus
		}
	}
	return scope, cwd
}

func (d *Dispatcher) dispatchVerbAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, errors.New("store not configured")
	}
	switch actionID {
	case "verb.list":
		includeDisabled := boolArg(args, "includeDisabled", false)
		recs, err := d.store.List(ctx, domain.Query{Kind: "verb"})
		if err != nil {
			return Result{}, err
		}
		var out []domain.Record
		for _, rec := range recs {
			if !includeDisabled && !IsVerbActive(rec) {
				continue
			}
			out = append(out, rec)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d composed verb(s)", len(out)),
			Data:     out,
		}, nil

	case "verb.create":
		verbActionID := strArg(args, "actionId")
		title := strArg(args, "title")
		noun := strArg(args, "noun")
		verbName := strArg(args, "verb")
		if verbActionID == "" && noun != "" && verbName != "" {
			verbActionID = noun + "." + verbName
		}
		if verbActionID == "" {
			return Result{}, errors.New("actionId (or noun + verb) is required")
		}
		if d.catalog != nil {
			if _, builtin := d.catalog.Get(verbActionID); builtin {
				return Result{}, fmt.Errorf("actionId %q collides with a built-in catalog action", verbActionID)
			}
		}
		steps := parseStepsProp(args["steps"])
		if len(steps) == 0 {
			steps = compositionToStepSpecs(parseCompositionSteps(args["composes"]))
		}
		if issues := pipeline.ValidateVerbSteps(verbActionID, steps); len(issues) > 0 {
			return Result{}, fmt.Errorf("invalid verb steps: %s", issues[0].Message)
		}
		props := map[string]any{
			"title":       cmp.Or(title, verbActionID),
			"actionId":    verbActionID,
			"description": strArg(args, "description"),
			"tier":        cmp.Or(strArg(args, "tier"), "high"),
			"mode":        cmp.Or(strArg(args, "mode"), "normal"),
			"enabled":     boolArg(args, "enabled", true),
			"steps":       pipeline.StepsToProp(steps),
		}
		if noun != "" {
			props["noun"] = noun
		}
		if verbName != "" {
			props["verb"] = verbName
		}
		if params := ParseVerbParams(args["params"]); len(params) > 0 {
			props["params"] = params
		}
		if tags := parseTagListArg(args["tags"]); len(tags) > 0 {
			props["tags"] = tags
		}
		recID := strArg(args, "id")
		if recID == "" {
			recID = verbActionID
		}
		rec, err := d.store.Upsert(ctx, "verb", recID, props)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Created composed verb %s (%d steps)", verbActionID, len(steps)),
			Done:     rec,
		}, nil

	case "verb.run":
		target, callArgs, err := VerbRunTarget(ctx, d.store, args)
		if err != nil {
			return Result{}, err
		}
		return d.Execute(ctx, target, callArgs)

	case "verb.validate":
		target := cmp.Or(strArg(args, "actionId"), strArg(args, "id"))
		var steps []pipeline.StepSpec
		if rawSteps, ok := args["steps"]; ok && rawSteps != nil {
			steps = parseStepsProp(rawSteps)
		} else if target != "" {
			if spec, stps, _, ok := d.lookupDynamicVerb(ctx, target); ok {
				target = spec.ID
				steps = stps
			} else if rec, err := d.store.Get(ctx, domain.Ref{Kind: "verb", ID: target}); err == nil {
				target = VerbActionID(rec)
				steps = VerbRecordSteps(ctx, d.store, rec)
			} else {
				return Result{}, fmt.Errorf("unknown verb %q", target)
			}
		}
		issues := pipeline.ValidateVerbSteps(target, steps)
		valid := len(issues) == 0
		msg := fmt.Sprintf("Verb %s is valid (%d steps)", cmp.Or(target, "(inline)"), len(steps))
		if !valid {
			msg = fmt.Sprintf("Verb %s has %d validation issue(s)", cmp.Or(target, "(inline)"), len(issues))
		}
		return Result{
			ActionID: actionID,
			Message:  msg,
			Data: map[string]any{
				"valid":  valid,
				"issues": issues,
			},
		}, nil
	}
	return Result{}, fmt.Errorf("unknown verb action %q", actionID)
}

// VerbRunTarget is the action that verb.run runs with these arguments, and what it hands to it.
func VerbRunTarget(ctx context.Context, st *store.Store, args map[string]any) (target string, callArgs map[string]any, err error) {
	target = cmp.Or(strArg(args, "actionId"), strArg(args, "id"))
	if target == "" {
		return "", nil, errors.New("verb id or actionId is required")
	}
	// Resolve record ID -> canonical actionId when caller passed the record ID.
	if rec, err := st.Get(ctx, domain.Ref{Kind: "verb", ID: target}); err == nil {
		if !IsVerbActive(rec) {
			return "", nil, fmt.Errorf("verb %q is disabled or archived", target)
		}
		target = VerbActionID(rec)
	}
	callArgs = map[string]any{}
	maps.Copy(callArgs, jsonMapArg(args, "args"))
	for _, passthrough := range []string{"taskId", "kind", "cwd", "focusKind", "focusId", "$task", "$record", "$focus"} {
		if v, ok := args[passthrough]; ok && v != nil && v != "" {
			if _, set := callArgs[passthrough]; !set {
				callArgs[passthrough] = v
			}
		}
	}
	return target, callArgs, nil
}

func compositionToStepSpecs(comp []catalog.CompositionStep) []pipeline.StepSpec {
	out := make([]pipeline.StepSpec, 0, len(comp))
	for i, c := range comp {
		out = append(out, pipeline.StepSpec{
			ID:     fmt.Sprintf("step-%d", i+1),
			Name:   c.Action,
			Kind:   "record",
			Action: c.Action,
			Args:   c.Args,
		})
	}
	return out
}

func parseStepsProp(raw any) []pipeline.StepSpec {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var out []pipeline.StepSpec
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out
		}
		return nil
	}
	if typed, ok := raw.([]pipeline.StepSpec); ok {
		return slices.Clone(typed)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []pipeline.StepSpec
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

func parseCompositionSteps(raw any) []catalog.CompositionStep {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var out []catalog.CompositionStep
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out
		}
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []catalog.CompositionStep
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}
