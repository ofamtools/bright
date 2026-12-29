package promptbank

import (
	"cmp"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Delivery says where a saved prompt or dictation goes.
type Delivery struct {
	Target  string // auto, focused, pane, clipboard or register
	PaneID  string // the pane that was named, else the focused one
	Textbox bool   // a textbox is focused, and no pane was named instead of it
	Submit  bool   // press enter after the text in a pane
}

// DeliveryOf reads the arguments of prompt.send. A pane that is named goes before a focused
// textbox, unless the target is "focused".
func DeliveryOf(args map[string]any, focusedPane string, textbox bool) Delivery {
	target := cmp.Or(strings.ToLower(strings.TrimSpace(domain.FormatValue(args["target"]))), "auto")
	named := strings.TrimSpace(domain.FormatValue(args["paneId"]))
	submit := args["submit"]
	return Delivery{
		Target: target, PaneID: cmp.Or(named, focusedPane),
		Textbox: textbox && (named == "" || target == "focused"),
		Submit:  submit == nil || domain.Truthy(submit),
	}
}

// ToTextbox is true when the text goes into the focused textbox.
func (d Delivery) ToTextbox() bool {
	return d.Textbox && (d.Target == "auto" || d.Target == "focused")
}

// ToPane is true when the text goes to a pane that is known already.
func (d Delivery) ToPane() bool {
	return !d.ToTextbox() && d.PaneID != "" && (d.Target == "auto" || d.Target == "pane")
}

// DictationArgs opens the Dictation modal for the same place.
func (d Delivery) DictationArgs() map[string]any {
	switch {
	case d.ToTextbox():
		return map[string]any{"route": domain.DictationRouteFocused}
	case d.ToPane():
		return map[string]any{"route": domain.DictationRoutePane, "paneId": d.PaneID}
	}
	return map[string]any{}
}

// LivePaneArgs names the pane that a key was pressed in, for the actions that send text to it:
// once the terminal is detached, another pane can be the focused one. What the binding says stays.
func LivePaneArgs(actionID string, bound map[string]any, paneID string) map[string]any {
	args := map[string]any{"paneId": paneID}
	switch actionID {
	case "dictation.open":
		args["route"] = domain.DictationRoutePane
	case "prompt.send":
	default:
		return bound
	}
	maps.Copy(args, bound)
	return args
}

// DictationID is the dictation that a record of the bank is, or was made from.
func DictationID(rec domain.Record) string {
	if rec.Kind == domain.DictationKind {
		return rec.ID
	}
	return strings.TrimSpace(rec.StringProp("dictationId"))
}
