package dispatch

import (
	"cmp"
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// toggleActivePanes writes the settings by which every list of panes shows all or the active ones.
func (d *Dispatcher) toggleActivePanes(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	set := func(id string, value any) error {
		_, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: id}, "value", value)
		return err
	}
	window := strArg(args, "window")
	if window != "" {
		if err := set(domain.ActivePanesWindowSetting, window); err != nil {
			return Result{}, err
		}
	}
	on := boolArg(args, "on", !settingBool(ctx, d.store, domain.ActivePanesOnlySetting, false))
	if err := set(domain.ActivePanesOnlySetting, on); err != nil {
		return Result{}, err
	}
	if !on {
		return Result{ActionID: actionID, Message: "Showing all panes", Data: map[string]any{"on": false}}, nil
	}
	if window == "" {
		rec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.ActivePanesWindowSetting})
		window = cmp.Or(rec.StringProp("value"), domain.DefaultActivePanesWindow)
	}
	return Result{ActionID: actionID, Message: "Showing only active panes (window: " + window + ")", Data: map[string]any{"on": true, "window": window}}, nil
}
