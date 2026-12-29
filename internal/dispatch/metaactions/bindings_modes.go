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
	for _, rec := range existing {
		if rec.StringProp("mode") == mode && rec.StringProp("key") == key && rec.StringProp("when") == when {
			patch := map[string]any{"action": action, "enabled": true}
			if label != "" {
				patch["label"] = label
			}
			if hasPrio {
				patch["priority"] = prio
			}
			updated, err := st.Patch(ctx, rec.Ref(), patch)
			return Outcome{Message: fmt.Sprintf("Updated binding %s: %s -> %s (%s)", updated.ID, key, action, mode), Done: updated, Data: updated}, err
		}
	}
	props := map[string]any{"key": key, "mode": mode, "action": action, "when": when, "label": cmp.Or(label, action), "enabled": true, "builtin": false}
	if hasPrio {
		props["priority"] = prio
	}
	created, err := st.Create(ctx, "binding", "", props)
	return Outcome{Message: fmt.Sprintf("Bound %s -> %s in %s (%s)", key, action, mode, created.ID), Done: created, Data: created}, err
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
		if rec.StringProp("mode") == mode && rec.StringProp("key") == key && rec.BoolProp("enabled") {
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

func runBindingReset(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("binding.reset", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	def, ok := store.Default(domain.Ref{Kind: "binding", ID: id})
	if !ok {
		return Outcome{}, fmt.Errorf("binding.reset: no built-in default for binding %q", id)
	}
	rec, err := st.Upsert(ctx, "binding", id, map[string]any{"key": def.Key, "mode": def.Mode, "action": def.Action, "when": def.When, "label": def.Title, "enabled": true, "builtin": true})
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

func pageGuard(expr string) string {
	for _, tok := range strings.FieldsFunc(expr, func(r rune) bool { return strings.ContainsRune("&| ()", r) }) {
		if pg, ok := strings.CutPrefix(tok, "page=="); ok {
			return strings.Trim(pg, `"'`)
		}
	}
	return ""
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
				pgA, pgB := pageGuard(a.When), pageGuard(b.When)
				cooccur := a.Mode == b.Mode || a.Mode == "global" || b.Mode == "global" ||
					(a.Mode == "normal" && strings.HasPrefix(b.Mode, "minor.")) ||
					(b.Mode == "normal" && strings.HasPrefix(a.Mode, "minor."))
				switch {
				case a.Action == b.Action:
					e.Reason, safe = "same action", append(safe, e)
				case !cooccur:
					e.Reason, safe = "disjoint modes", append(safe, e)
				case pgA != "" && pgB != "" && pgA != pgB:
					e.Reason, safe = "disjoint page guards", append(safe, e)
				default:
					e.Reason, clashes = "overlapping key in co-occurring modes", append(clashes, e)
				}
			}
		}
	}
	return clashes, safe
}

func runBindingConflicts(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	all, err := resolvedBindings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	clashes, _ := classifyOverlaps(all, strArg(args, "mode"))
	gaps := keymap.AnalyzeGaps(all)
	return Outcome{
		Message: fmt.Sprintf("%d key conflict(s), %d prefix occlusion(s)", len(clashes), len(gaps.PrefixOcclusions)),
		Data:    map[string]any{"count": len(clashes), "conflicts": clashes, "prefixOcclusions": gaps.PrefixOcclusions},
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
	return Outcome{Message: fmt.Sprintf("%d matching binding(s)", len(hits)), Data: map[string]any{"count": len(hits), "bindings": hits}}, nil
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
	return Outcome{Message: fmt.Sprintf("%d mode(s)", len(rows)), Data: map[string]any{"count": len(rows), "modes": rows}}, nil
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
	return Outcome{Message: fmt.Sprintf("Mode %s · %d binding(s)", id, len(bindings)), Data: info}, nil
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
	return Outcome{Message: fmt.Sprintf("Mode audit: %d clash(es), %d safe disjoint overlap(s)", len(clashes), len(safe)), Data: map[string]any{"clashCount": len(clashes), "safeCount": len(safe), "clashes": clashes, "safeOverlaps": safe}}, nil
}
