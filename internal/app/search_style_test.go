package app

import (
	"testing"

	"bright/internal/page/picker"
)

func (h *uiHarness) cursorRow() int { return motionTargetPos(h.a.motionTarget(h.a.baseFacts())) }

// Wherever a filter is typed, enter only leaves it: what is open, its text and its cursor stay.
func TestEnterOnlyLeavesTheFilter(t *testing.T) {
	for name, open := range map[string]func(h *uiHarness){
		"page":     func(h *uiHarness) { h.a.ui.page = pageTasks; h.press("/") },
		"picker":   func(h *uiHarness) { h.press("g", "j") },
		"palette":  func(h *uiHarness) { h.press(":") },
		"dropdown": func(h *uiHarness) { h.focus("task", "task-01"); h.press("#") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newUI(t)
			open(h)
			h.text("a")
			if name != "page" {
				h.press("ctrl+n")
			}
			h.screen()
			overlay, row, epoch := h.a.ui.currentOverlay(), h.cursorRow(), h.st.Epoch()
			if _, typing, on := h.a.typedFilter(); !on || !typing {
				t.Fatal("no filter is being typed")
			}
			h.press("enter")
			text, typing, on := h.a.typedFilter()
			if !on || typing || text != "a" {
				t.Fatalf("after enter: filter %v, typing %v, text %q", on, typing, text)
			}
			if got := h.a.ui.currentOverlay(); got != overlay || h.cursorRow() != row || h.st.Epoch() != epoch {
				t.Fatalf("enter did more than leave the filter: overlay %q, row %d, want %q and %d", got, h.cursorRow(), overlay, row)
			}
		})
	}
}

// As a search the list keeps its rows, and n and N go round through the matches.
func TestSearchStepsThroughTheMatches(t *testing.T) {
	h := newUI(t)
	h.a.openPicker("Pick", "", []picker.Item{
		{ID: "1", Label: "One"}, {ID: "2", Label: "Two"}, {ID: "3", Label: "Six"}, {ID: "4", Label: "Two more"},
	}, nil)
	h.text("two")
	if got := len(h.choices()); got != 2 {
		t.Fatalf("the filter leaves %d rows, want 2", got)
	}
	h.press("alt+/")
	if got := len(h.choices()); got != 4 {
		t.Fatalf("the search leaves %d rows, want all 4", got)
	}
	h.press("enter")
	for _, step := range []struct {
		key string
		row int
	}{{"n", 1}, {"n", 3}, {"n", 1}, {"N", 3}} {
		h.press(step.key)
		if got := pickerCursor(h.a); got != step.row {
			t.Fatalf("%s goes to row %d, want %d", step.key, got, step.row)
		}
	}
}
