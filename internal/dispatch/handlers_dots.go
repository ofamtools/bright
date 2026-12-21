package dispatch

import (
	"context"
	"fmt"

	"bright/internal/domain"
)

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
