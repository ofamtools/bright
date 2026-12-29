package dispatch

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

func (d *Dispatcher) dispatchTasksRenderAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "task.toggle_gradient_speed":
		res, err := d.toggleTasksGradientSpeed(ctx, args)
		return res, true, err
	case "task.toggle_gradient":
		res, err := d.toggleTasksBoolSetting(ctx, actionID, "ui.tasks_running_gradient", "Running-agent gradient", true, args)
		return res, true, err
	case "task.toggle_detail_right":
		res, err := d.toggleTasksBoolSetting(ctx, actionID, "ui.tasks_detail_right", "Right-pane full body mode", false, args)
		return res, true, err
	case "task.toggle_notes":
		res, err := d.toggleTasksBoolSetting(ctx, actionID, "ui.tasks_inline_notes", "Inline task notes", false, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) toggleTasksGradientSpeed(ctx context.Context, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: "setting", ID: "ui.tasks_gradient_speed"}
	next := strings.ToLower(strings.TrimSpace(strArg(args, "speed")))
	if next != "frame" && next != "half_sec" {
		cur := "frame"
		if rec, err := d.store.Get(ctx, ref); err == nil {
			if v := strings.ToLower(strings.TrimSpace(rec.StringProp("value"))); v == "half_sec" {
				cur = "half_sec"
			}
		}
		if cur == "frame" {
			next = "half_sec"
		} else {
			next = "frame"
		}
	}
	rec, err := d.store.SetProperty(ctx, ref, "value", next)
	if err != nil {
		return Result{}, err
	}
	label := "every frame"
	if next == "half_sec" {
		label = "0.5s tick"
	}
	return Result{
		ActionID: "task.toggle_gradient_speed",
		Message:  fmt.Sprintf("Tasks gradient speed: %s (%s)", next, label),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) toggleTasksBoolSetting(ctx context.Context, actionID, settingID, label string, fallback bool, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: "setting", ID: settingID}
	var next bool
	if _, has := args["enabled"]; has {
		next = boolArg(args, "enabled", fallback)
	} else {
		cur := fallback
		if rec, err := d.store.Get(ctx, ref); err == nil {
			if v, ok := rec.Prop("value"); ok {
				if b, ok := v.(bool); ok {
					cur = b
				} else if s := strings.ToLower(strings.TrimSpace(domain.FormatValue(v))); s == "true" || s == "false" {
					cur = s == "true"
				}
			}
		}
		next = !cur
	}
	rec, err := d.store.SetProperty(ctx, ref, "value", next)
	if err != nil {
		return Result{}, err
	}
	state := "off"
	if next {
		state = "on"
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("%s: %s", label, state),
		Done:     rec,
	}, nil
}
