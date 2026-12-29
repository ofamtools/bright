package metaactions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func runNounAddField(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	kind, name := strArg(args, "kind"), strArg(args, "name")
	if kind == "" || name == "" {
		return Outcome{}, fmt.Errorf("noun.add_field: kind and name are required")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return Outcome{}, err
	}
	sc := rec.NounSchema()
	if _, exists := sc.PropertySpec(name); exists {
		return Outcome{}, fmt.Errorf("noun.add_field: noun %q already has property %q", kind, name)
	}
	spec := domain.PropertySpec{Name: name, Label: strArg(args, "label"), Type: domain.PropertyType(cmp.Or(strArg(args, "type"), string(domain.PropString))), TargetKind: strArg(args, "targetKind"), Description: strArg(args, "description")}
	if rawOpts, ok := args["options"]; ok && rawOpts != nil {
		spec.Options = domain.Strings(rawOpts)
	}
	if strArg(args, "default") != "" {
		spec.Default = args["default"]
	}
	props := append(slices.Clone(sc.Properties), spec)
	updated, err := st.Patch(ctx, rec.Ref(), map[string]any{"properties": props})
	return Outcome{Message: fmt.Sprintf("Added field %s (%s) to noun %s", name, spec.Type, kind), Done: updated, Data: map[string]any{"kind": kind, "field": spec, "propertyCount": len(props)}}, err
}

func runNounRemoveField(ctx context.Context, st *store.Store, _ *catalog.Catalog, args map[string]any) (Outcome, error) {
	kind, name := strArg(args, "kind"), strArg(args, "name")
	if kind == "" || name == "" {
		return Outcome{}, fmt.Errorf("noun.remove_field: kind and name are required")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return Outcome{}, err
	}
	sc := rec.NounSchema()
	kept := slices.DeleteFunc(slices.Clone(sc.Properties), func(ps domain.PropertySpec) bool { return ps.Name == name })
	if len(kept) == len(sc.Properties) {
		return Outcome{}, fmt.Errorf("noun.remove_field: noun %q has no property %q", kind, name)
	}
	updated, err := st.Patch(ctx, rec.Ref(), map[string]any{"properties": kept})
	return Outcome{Message: fmt.Sprintf("Removed field %s from noun %s", name, kind), Done: updated, Data: map[string]any{"kind": kind, "removed": name, "remainingCount": len(kept)}}, err
}

func runNounInspect(ctx context.Context, st *store.Store, cat *catalog.Catalog, args map[string]any) (Outcome, error) {
	kind := strArg(args, "kind")
	if kind == "" {
		return Outcome{}, fmt.Errorf("noun.inspect: kind is required")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return Outcome{}, err
	}
	sc := rec.NounSchema()
	counts, _ := st.CountByKind(ctx)
	var actions, views []string
	if cat != nil {
		for _, sp := range cat.All() {
			if sp.Noun == kind {
				actions = append(actions, sp.ID)
			}
		}
	}
	if allViews, err := st.List(ctx, domain.Query{Kind: "view", SortBy: "id"}); err == nil {
		for _, v := range allViews {
			if v.StringProp("noun") == kind || v.ID == sc.ShowView {
				views = append(views, v.ID)
			}
		}
	}
	info := map[string]any{"kind": sc.Kind, "plural": sc.Plural, "icon": sc.Icon, "color": sc.Color, "description": sc.Description, "minorMode": sc.MinorMode, "parentProp": sc.ParentProp, "labelProp": sc.EffectiveLabelProp(), "also": sc.Also, "columns": sc.Columns, "recordCount": counts[kind], "properties": sc.Properties, "actions": actions, "views": views}
	table := [][]string{{"FIELD", "TYPE", "TARGET", "LABEL"}}
	for _, p := range sc.Properties {
		table = append(table, []string{p.Name, string(p.Type), cmp.Or(p.TargetKind, p.ListOf), p.Label})
	}
	table = append(table, nil, []string{"ACTIONS", strings.Join(actions, ", ")}, []string{"VIEWS", strings.Join(views, ", ")})
	return Outcome{Message: fmt.Sprintf("Noun %s · %d fields · %d actions · %d views · %d record(s)", kind, len(sc.Properties), len(actions), len(views), counts[kind]), Data: listing{info, table}}, nil
}
