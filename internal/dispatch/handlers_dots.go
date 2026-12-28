package dispatch

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"bright/internal/domain"
)

func filterExcludedDots(dots []domain.DotSpec, raw string) []domain.DotSpec {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(parts) == 0 {
		return dots
	}
	excluded := make(map[string]bool, len(parts))
	for _, p := range parts {
		if k := strings.ToLower(strings.TrimSpace(p)); k != "" {
			excluded[k] = true
		}
	}
	if len(excluded) == 0 {
		return dots
	}
	out := make([]domain.DotSpec, 0, len(dots))
	for _, d := range dots {
		if !excluded[strings.ToLower(strings.TrimSpace(d.Kind))] {
			out = append(out, d)
		}
	}
	return out
}

func (d *Dispatcher) dispatchDotAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
	res := Result{ActionID: actionID}
	switch actionID {
	case "dot.list", "dot.cycle_style":
		styleRef := domain.Ref{Kind: "setting", ID: "ui.dot_style"}
		setting, err := d.store.Get(ctx, styleRef)
		if err != nil {
			return Result{}, err
		}
		style := domain.ParseDotStyle(setting.StringProp("value"))
		if actionID == "dot.cycle_style" {
			if raw := strArg(args, "style"); raw != "" {
				style = domain.ParseDotStyle(raw)
			} else {
				style = domain.NextDotStyle(style)
			}
			if _, err := d.store.SetProperty(ctx, styleRef, "value", string(style)); err != nil {
				return Result{}, err
			}
			res.Done = map[string]any{"style": style}
			res.Message = "Dot style → " + string(style)
			return res, nil
		}
		props, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_props"})
		if err != nil {
			return Result{}, err
		}
		propNames := domain.ParseDotProps(props.StringProp("value"))
		dots, err := d.store.ResolveDots(ctx, ref, propNames)
		if err != nil {
			return Result{}, fmt.Errorf("resolve dots for %s: %w", ref, err)
		}
		if excl, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_excluded_kinds"}); err == nil {
			dots = filterExcludedDots(dots, excl.StringProp("value"))
		}
		order := domain.DotOrderQtyAsc
		if ordRec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_order"}); err == nil {
			order = domain.ParseDotOrder(ordRec.StringProp("value"))
		}
		layout := domain.DotLayoutByType
		if layRec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_layout"}); err == nil {
			layout = domain.ParseDotLayout(layRec.StringProp("value"))
		}
		if owner, err := d.store.Get(ctx, ref); err == nil {
			var ownerSchema domain.NounSchema
			if nounRec, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: owner.Kind}); err == nil {
				ownerSchema = nounRec.NounSchema()
			}
			pinned := domain.CountLeadingPropertyDots(owner, ownerSchema, propNames, dots)
			domain.OrderDotSpecs(dots, pinned, order)
		}
		notAlways := d.nounsNotAlwaysDots(ctx, dots)
		res.Data = map[string]any{"owner": ref, "style": style, "layout": layout, "order": order, "dots": dots, "count": len(dots), "showInDotBar": notAlways}
		res.Message = fmt.Sprintf("%d linked dots", len(dots))
		for _, kind := range slices.Sorted(maps.Keys(notAlways)) {
			res.Message += fmt.Sprintf(" · %s: %s on screen", kind, notAlways[kind])
		}
		return res, nil
	}
	if r, handled, err := d.askWindow(ctx, actionID, args); handled || err != nil {
		return r, err
	}
	if actionID == "dot.open" {
		if ref.Kind == "" || ref.ID == "" {
			return Result{}, fmt.Errorf("dot.open requires kind and id outside the TUI")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, fmt.Errorf("open dot %s: %w", ref, err)
		}
		res.Done = map[string]any{"opened": ref, "record": rec}
		res.Message = "Opened " + rec.Title()
	} else {
		res.Message = actionID + " is an interactive TUI focus action"
	}
	return res, nil
}

// nounsNotAlwaysDots are the nouns among dots that the strip on screen shows only while they
// run, or never. The list itself has them all.
func (d *Dispatcher) nounsNotAlwaysDots(ctx context.Context, dots []domain.DotSpec) map[string]string {
	out := map[string]string{}
	asked := map[string]bool{}
	for _, dot := range dots {
		if asked[dot.Kind] {
			continue
		}
		asked[dot.Kind] = true
		noun, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: dot.Kind})
		if err != nil {
			continue
		}
		if mode := noun.NounSchema().DotBar(); mode != domain.DotBarAlways {
			out[dot.Kind] = mode
		}
	}
	return out
}

// relatePaneArtifact connects a newly created artifact (custom page, context, PR, etc.)
// to the producing pane's active lane and newest turn so direct relationship dots reflect it.
func (d *Dispatcher) relatePaneArtifact(ctx context.Context, paneID string, target domain.Ref) {
	paneID = strings.TrimSpace(paneID)
	if d.store == nil || paneID == "" || target.IsZero() {
		return
	}
	if paneRec, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
		if laneID := strings.TrimSpace(paneRec.StringProp("laneId")); laneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "lane", ID: laneID}, EdgeHasArtifact, target, nil)
		}
	}
	turns, err := d.store.List(ctx, domain.Query{
		Kind:    "turn",
		Filters: map[string]string{"paneId": paneID},
		SortBy:  "createdAt",
		Desc:    true,
		Limit:   1,
	})
	if err == nil && len(turns) > 0 && target.Kind != "turn" {
		_, _ = d.store.Relate(ctx, turns[0].Ref(), EdgeHasArtifact, target, nil)
	}
}
