package metaactions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/settings"
	"ofam.dev/mabuchii/internal/store"
)

func runSettingToggle(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("setting.toggle", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return Outcome{}, err
	}
	spec, view := domain.SettingValueView(rec, nil)
	if spec.Type != domain.PropBool {
		return Outcome{}, fmt.Errorf("setting.toggle: setting %q has type %q, not bool", id, spec.Type)
	}
	prev := view.Now == "on"
	updated, err := st.SetProperty(ctx, rec.Ref(), "value", !prev)
	return Outcome{Message: fmt.Sprintf("%s -> %v", id, !prev), Done: updated, Data: map[string]any{"id": id, "previous": prev, "value": !prev}}, err
}

func runSettingReset(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	id, err := reqArg("setting.reset", args, "id")
	if err != nil {
		return Outcome{}, err
	}
	ref := domain.Ref{Kind: "setting", ID: id}
	def, ok := store.Default(ref)
	if !ok {
		return Outcome{}, fmt.Errorf("setting.reset: no built-in default for setting %q", id)
	}
	updated, err := st.SetProperty(ctx, ref, "value", def.Value)
	return Outcome{Message: fmt.Sprintf("Reset %s -> %s", id, domain.FormatValue(def.Value)), Done: updated, Data: map[string]any{"id": id, "value": def.Value}}, err
}

func changedSettings(ctx context.Context, st *store.Store, catFilter string) ([]domain.Record, map[string]domain.Builtin, error) {
	recs, err := st.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	if err != nil {
		return nil, nil, err
	}
	var out []domain.Record
	defs := map[string]domain.Builtin{}
	for _, rec := range recs {
		if catFilter != "" && domain.SettingCategoryID(rec.StringProp("category")) != domain.SettingCategoryID(catFilter) {
			continue
		}
		if def, ok := store.Default(rec.Ref()); ok {
			if _, view := domain.SettingValueView(rec, def.Value); view.Changed() {
				out, defs[rec.ID] = append(out, rec), def
			}
		}
	}
	return out, defs, nil
}

func runSettingResetAll(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	cat := strings.ToLower(strArg(args, "category"))
	changed, defs, err := changedSettings(ctx, st, cat)
	if err != nil {
		return Outcome{}, err
	}
	ids := make([]string, 0, len(changed))
	for _, rec := range changed {
		if _, err := st.SetProperty(ctx, rec.Ref(), "value", defs[rec.ID].Value); err != nil {
			return Outcome{}, err
		}
		ids = append(ids, rec.ID)
	}
	return Outcome{Message: fmt.Sprintf("Reset %d setting(s) in %s", len(ids), cmp.Or(cat, "all categories")), Done: ids, Data: map[string]any{"category": cat, "count": len(ids), "reset": ids}}, nil
}

func runSettingDiff(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	changed, defs, err := changedSettings(ctx, st, strings.ToLower(strArg(args, "category")))
	if err != nil {
		return Outcome{}, err
	}
	rows := make([]map[string]any, len(changed))
	for i, rec := range changed {
		rows[i] = map[string]any{"id": rec.ID, "title": rec.Title(), "category": rec.StringProp("category"), "current": rec.Props["value"], "default": defs[rec.ID].Value}
	}
	return Outcome{Message: fmt.Sprintf("%d setting(s) differ from built-in defaults", len(rows)), Data: listing{map[string]any{"count": len(rows), "settings": rows}, cells(rows, "id", "category", "current", "default", "title")}}, nil
}

func runSettingForPage(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	pageID, err := reqArg("setting.for_page", args, "page")
	if err != nil {
		return Outcome{}, err
	}
	recs, err := st.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	if err != nil {
		return Outcome{}, err
	}
	scoped, total := settings.ForPage(recs, pageID, strArg(args, "focusedKind"), domain.Truthy(args["all"]))
	rows := make([]map[string]any, len(scoped))
	for i, cs := range scoped {
		rows[i] = map[string]any{"id": cs.Record.ID, "title": cs.Record.Title(), "category": cs.Record.StringProp("category"), "scope": cs.Scope, "priority": cs.Priority, "value": cs.Record.Props["value"], "pages": slices.Clone(domain.SettingDeclaredPages(cs.Record))}
	}
	return Outcome{Message: fmt.Sprintf("%d contextual setting(s) for page %s (%d total)", len(rows), pageID, total), Data: listing{map[string]any{"page": pageID, "count": len(rows), "total": total, "settings": rows}, cells(rows, "id", "scope", "category", "value", "title")}}, nil
}
