package dispatch

import (
	"context"
	"fmt"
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
			res.Data = map[string]any{"style": style}
			res.Message = "Dot style → " + string(style)
			return res, nil
		}
		props, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_props"})
		if err != nil {
			return Result{}, err
		}
		dots, err := d.store.ResolveDots(ctx, ref, domain.ParseDotProps(props.StringProp("value")))
		if err != nil {
			return Result{}, fmt.Errorf("resolve dots for %s: %w", ref, err)
		}
		if excl, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_excluded_kinds"}); err == nil {
			dots = filterExcludedDots(dots, excl.StringProp("value"))
		}
		res.Data = map[string]any{"owner": ref, "style": style, "dots": dots, "count": len(dots)}
		res.Message = fmt.Sprintf("%d linked dots", len(dots))
		return res, nil
	}
	d.mu.RLock()
	hook := d.uiHook
	d.mu.RUnlock()
	if hook != nil {
		if r, handled, err := hook(actionID, args); handled || err != nil {
			r.ActionID = actionID
			return r, err
		}
	}
	if actionID == "dot.open" {
		if ref.Kind == "" || ref.ID == "" {
			return Result{}, fmt.Errorf("dot.open requires kind and id outside the TUI")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, fmt.Errorf("open dot %s: %w", ref, err)
		}
		res.Data = map[string]any{"opened": ref, "record": rec}
		res.Message = "Opened " + rec.Title()
	} else {
		res.Message = actionID + " is an interactive TUI focus action"
	}
	return res, nil
}
