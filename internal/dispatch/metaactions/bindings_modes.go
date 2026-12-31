package metaactions

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

func resolvedBindings(ctx context.Context, st *store.Store, cat *catalog.Catalog) ([]keymap.Binding, error) {
	saved, err := st.List(ctx, domain.Query{Kind: "binding"})
	if err != nil {
		return nil, err
	}
	return keymap.NewResolver(cat, saved).AllBindings(), nil
}

// boundTo reports whether rec is saved for this key in this mode, as keymap.Resolver reads it.
func boundTo(rec domain.Record, key, mode string) bool {
	return cmp.Or(rec.StringProp("mode"), "normal") == mode && slices.Equal(strings.Fields(rec.StringProp("key")), strings.Fields(key))
}

func termkeyWarningsEnabled(ctx context.Context, st *store.Store) bool {
	if st == nil {
		return true
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.BindingsTermkeyWarningsSetting})
	if err != nil {
		return true
	}
	v, ok := rec.Prop("value")
	if !ok {
		return true
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return !strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), "false")
}

func termkeyBindWarnings(ctx context.Context, st *store.Store, key string) []string {
	if !termkeyWarningsEnabled(ctx, st) {
		return nil
	}
	if warn := keymap.TermKeyWarning(key, keymap.ReservedTermKeys()); warn != "" {
		return []string{warn}
	}
	return nil
}

func runBindingBind(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	key, action := strArg(args, "key"), strArg(args, "action")
	if key == "" || action == "" {
		return Outcome{}, fmt.Errorf("binding.bind: key and action are required")
	}
	mode, when, label := cmp.Or(strArg(args, "mode"), "normal"), strArg(args, "when"), strArg(args, "label")
	if label == "" && cat != nil {
		if sp, ok := cat.Get(action); ok {
			label = cmp.Or(sp.ShortLabel, sp.Title)
		}
	}
	prio, hasPrio := intArg(args, "priority")
	existing, err := st.List(ctx, domain.Query{Kind: "binding"})
	if err != nil {
		return Outcome{}, err
	}
	warnings := termkeyBindWarnings(ctx, st, key)
	for _, rec := range existing {
		if boundTo(rec, key, mode) && rec.StringProp("when") == when {
			patch := map[string]any{"action": action, "enabled": true}
			if label != "" {
				patch["label"] = label
			}
			if hasPrio {
				patch["priority"] = prio
			}
			updated, err := st.Patch(ctx, rec.Ref(), patch)
			if err != nil {
				return Outcome{}, err
			}
			return Outcome{Message: fmt.Sprintf("Updated binding %s: %s -> %s (%s)", updated.ID, key, action, mode), Done: updated, Data: updated, Warnings: warnings}, nil
		}
	}
	props := map[string]any{"key": key, "mode": mode, "action": action, "when": when, "label": cmp.Or(label, action), "enabled": true, "builtin": false}
	if hasPrio {
		props["priority"] = prio
	}
	created, err := st.Create(ctx, "binding", "", props)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Message: fmt.Sprintf("Bound %s -> %s in %s (%s)", key, action, mode, created.ID), Done: created, Data: created, Warnings: warnings}, nil
}

func runBindingUnbind(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	if id := strArg(args, "id"); id != "" {
		updated, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: id}, "enabled", false)
		return Outcome{Message: fmt.Sprintf("Disabled binding %s", id), Done: updated, Data: map[string]any{"disabled": []string{id}}}, err
	}
	key, mode := strArg(args, "key"), cmp.Or(strArg(args, "mode"), "normal")
	if key == "" {
		return Outcome{}, fmt.Errorf("binding.unbind: provide id or key")
	}
	saved, err := st.List(ctx, domain.Query{Kind: "binding"})
	if err != nil {
		return Outcome{}, err
	}
	var ids []string
	for _, rec := range saved {
		if enabled, ok := rec.Props["enabled"].(bool); boundTo(rec, key, mode) && (!ok || enabled) {
			if _, err := st.SetProperty(ctx, rec.Ref(), "enabled", false); err != nil {
				return Outcome{}, err
			}
			ids = append(ids, rec.ID)
		}
	}
	if len(ids) == 0 {
		return Outcome{}, fmt.Errorf("binding.unbind: no enabled binding for %q in mode %q", key, mode)
	}
	return Outcome{Message: fmt.Sprintf("Disabled %d binding(s) for %s in %s", len(ids), key, mode), Done: ids, Data: map[string]any{"disabled": ids}}, nil
}

func runBindingReset(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("binding.reset", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	def, ok := cat.DefaultBinding(id)
	if !ok {
		return Outcome{}, fmt.Errorf("binding.reset: no built-in default for binding %q", id)
	}
	rec, err := st.Upsert(ctx, "binding", id, def.Props())
	return Outcome{Message: fmt.Sprintf("Reset binding %s (%s -> %s)", id, def.Key, def.Action), Done: rec, Data: rec}, err
}

type overlapEntry struct {
	Key    string `json:"key"`
	ModeA  string `json:"modeA"`
	ActA   string `json:"actionA"`
	WhenA  string `json:"whenA,omitempty"`
	ModeB  string `json:"modeB"`
	ActB   string `json:"actionB"`
	WhenB  string `json:"whenB,omitempty"`
	Reason string `json:"reason"`
}

func classifyOverlaps(all []keymap.Binding, modeFilter string) (clashes, safe []overlapEntry) {
	byKey := map[string][]keymap.Binding{}
	for _, b := range all {
		byKey[b.Key] = append(byKey[b.Key], b)
	}
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		list := byKey[key]
		for i := range list {
			for j := i + 1; j < len(list); j++ {
				a, b := list[i], list[j]
				if modeFilter != "" && a.Mode != modeFilter && b.Mode != modeFilter {
					continue
				}
				e := overlapEntry{Key: key, ModeA: a.Mode, ActA: a.Action, WhenA: a.When, ModeB: b.Mode, ActB: b.Action, WhenB: b.When}
				switch {
				case a.Action == b.Action:
					e.Reason = "same action"
				case !keymap.CanMeet(keymap.Binding{Mode: a.Mode}, keymap.Binding{Mode: b.Mode}):
					e.Reason = "disjoint modes"
				case !keymap.CanMeet(a, b):
					e.Reason = "disjoint guards"
				case keymap.ShadowsCleanly(a, b):
					if keymap.IsPageMinorMode(a.Mode) && keymap.IsPageMinorMode(b.Mode) &&
						keymap.IsSubPageMinorMode(a.Mode) != keymap.IsSubPageMinorMode(b.Mode) {
						e.Reason = "sub-mode precedence"
					} else if keymap.IsTraitMinorMode(a.Mode) != keymap.IsTraitMinorMode(b.Mode) {
						e.Reason = "trait precedence"
					} else {
						e.Reason = "ring precedence"
					}
				default:
					e.Reason = "overlapping key in co-occurring modes"
					clashes = append(clashes, e)
					continue
				}
				safe = append(safe, e)
			}
		}
	}
	return clashes, safe
}

func overlapCells(verdict string, all []overlapEntry) (rows [][]string) {
	for _, e := range all {
		rows = append(rows, []string{verdict, e.Key, e.ModeA, e.ActA, e.WhenA, e.ModeB, e.ActB, e.WhenB, e.Reason})
	}
	return rows
}

var overlapHead = [][]string{{"", "KEY", "MODE A", "ACTION A", "WHEN A", "MODE B", "ACTION B", "WHEN B", "REASON"}}

func bindingCells(all []keymap.Binding) [][]string {
	rows := [][]string{{"KEY", "MODE", "ACTION", "WHEN", "LABEL", "ID"}}
	for _, b := range all {
		rows = append(rows, []string{b.Key, b.Mode, b.Action, b.When, b.Label, b.ID})
	}
	return rows
}

func runBindingConflicts(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	clashes, _ := classifyOverlaps(all, strArg(args, "mode"))
	gaps, rows := keymap.AnalyzeGaps(all), slices.Concat(overlapHead, overlapCells("clash", clashes))
	for _, p := range gaps.PrefixOcclusions {
		rows = append(rows, []string{"prefix", p.ShortKey, p.ShortMode, p.ShortAction, "", p.LongMode, p.LongAction, "", "begins " + p.LongKey})
	}
	return Outcome{
		Message: fmt.Sprintf("%d key conflict(s), %d prefix occlusion(s)", len(clashes), len(gaps.PrefixOcclusions)),
		Data:    listing{map[string]any{"count": len(clashes), "conflicts": clashes, "prefixOcclusions": gaps.PrefixOcclusions}, rows},
	}, nil
}

func runBindingWhereIs(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	act, key, mode := strArg(args, "action"), strArg(args, "key"), strArg(args, "mode")
	if act == "" && key == "" {
		return Outcome{}, fmt.Errorf("binding.where_is: provide action or key")
	}
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	var hits []keymap.Binding
	for _, b := range all {
		if (mode == "" || b.Mode == mode) && (act == "" || b.Action == act) && (key == "" || b.Key == key) {
			hits = append(hits, b)
		}
	}
	return Outcome{Message: fmt.Sprintf("%d matching binding(s)", len(hits)), Data: listing{map[string]any{"count": len(hits), "bindings": hits}, bindingCells(hits)}}, nil
}

func modeKind(id string) string {
	if strings.HasPrefix(id, "minor.") {
		return "minor"
	}
	return "major"
}

func runModeList(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	counts := map[string]int{}
	for _, b := range all {
		counts[cmp.Or(b.Mode, "normal")]++
	}
	stored, err := st.List(ctx, domain.Query{Kind: "mode", SortBy: "id"})
	if err != nil {
		return Outcome{}, err
	}
	byID := map[string]map[string]any{}
	for m, n := range counts {
		byID[m] = map[string]any{"id": m, "title": m, "kind": modeKind(m), "enabled": true, "bindingCount": n}
	}
	for _, rec := range stored {
		byID[rec.ID] = map[string]any{"id": rec.ID, "title": cmp.Or(rec.Title(), rec.ID), "kind": modeKind(rec.ID), "targetKind": rec.StringProp("targetKind"), "enabled": rec.BoolProp("enabled"), "priority": rec.IntProp("priority"), "bindingCount": counts[rec.ID], "description": rec.StringProp("description")}
	}
	kindFilter := strings.ToLower(strArg(args, "kind"))
	var rows []map[string]any
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		if kindFilter == "" || byID[id]["kind"] == kindFilter {
			rows = append(rows, byID[id])
		}
	}
	return Outcome{Message: fmt.Sprintf("%d mode(s)", len(rows)), Data: listing{map[string]any{"count": len(rows), "modes": rows}, cells(rows, "id", "kind", "targetKind", "enabled", "priority", "bindingCount", "title")}}, nil
}

func runModeInspect(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("mode.inspect", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	var bindings []keymap.Binding
	for _, b := range all {
		if cmp.Or(b.Mode, "normal") == id {
			bindings = append(bindings, b)
		}
	}
	info := map[string]any{"id": id, "kind": modeKind(id), "enabled": true, "bindingCount": len(bindings), "bindings": bindings}
	if modeKind(id) == "minor" {
		info["parent"] = "normal"
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id}); err == nil {
		info["title"], info["targetKind"], info["when"], info["enabled"], info["priority"], info["description"] = rec.Title(), rec.StringProp("targetKind"), rec.StringProp("when"), rec.BoolProp("enabled"), rec.IntProp("priority"), rec.StringProp("description")
	} else if len(bindings) == 0 {
		return Outcome{}, fmt.Errorf("mode.inspect: mode %q not found", id)
	}
	return Outcome{Message: fmt.Sprintf("Mode %s · %d binding(s)", id, len(bindings)), Data: listing{info, slices.Concat(cells([]map[string]any{info}, "id", "kind", "targetKind", "when", "enabled", "priority"), [][]string{nil}, bindingCells(bindings))}}, nil
}

func runModeToggle(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("mode.toggle", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id})
	if err != nil {
		return Outcome{}, err
	}
	prev, next := rec.BoolProp("enabled"), !rec.BoolProp("enabled")
	if strArg(args, "enabled") != "" {
		next = domain.Truthy(args["enabled"])
	}
	updated, err := st.SetProperty(ctx, rec.Ref(), "enabled", next)
	return Outcome{Message: fmt.Sprintf("Mode %s -> enabled=%v", id, next), Done: updated, Data: map[string]any{"id": id, "previous": prev, "enabled": next}}, err
}

func runModeAuditOverlaps(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	clashes, safe := classifyOverlaps(all, strArg(args, "mode"))
	return Outcome{Message: fmt.Sprintf("Mode audit: %d clash(es), %d safe disjoint overlap(s)", len(clashes), len(safe)), Data: listing{map[string]any{"clashCount": len(clashes), "safeCount": len(safe), "clashes": clashes, "safeOverlaps": safe}, slices.Concat(overlapHead, overlapCells("clash", clashes), overlapCells("safe", safe))}}, nil
}
