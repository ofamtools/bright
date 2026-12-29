package promptbank

import "testing"

func TestDeliveryOf(t *testing.T) {
	for _, tc := range []struct {
		name          string
		args          map[string]any
		focused       string
		textbox       bool
		toBox, toPane bool
		pane          string
		submit        bool
	}{
		{"focused textbox", nil, "p1", true, true, false, "p1", true},
		{"focused pane", nil, "p1", false, false, true, "p1", true},
		{"named pane before the textbox", map[string]any{"paneId": "p2", "target": "auto"}, "p1", true, false, true, "p2", true},
		{"focused was asked for", map[string]any{"paneId": "p2", "target": "focused"}, "p1", true, true, false, "p2", true},
		{"pane was asked for", map[string]any{"target": "pane"}, "p1", true, false, true, "p1", true},
		{"without enter", map[string]any{"submit": "false"}, "p1", false, false, true, "p1", false},
		{"nowhere", nil, "", false, false, false, "", true},
	} {
		d := DeliveryOf(tc.args, tc.focused, tc.textbox)
		if d.ToTextbox() != tc.toBox || d.ToPane() != tc.toPane || d.PaneID != tc.pane || d.Submit != tc.submit {
			t.Errorf("%s: %+v, textbox %v, pane %v", tc.name, d, d.ToTextbox(), d.ToPane())
		}
	}
}
