package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/picker/flow"
)

// A picker of records opens the form of a new one on top of itself, filled with the filter
// text, and picks what was saved.
func TestPickerCreatesThroughTheRecordForm(t *testing.T) {
	h := newUI(t)
	var picked string
	h.a.openPicker("Pick a task", "", h.a.taskPickerItems(false), func(it picker.Item) { picked = it.ID })
	if !h.a.ui.overlayInsert {
		h.press("i")
	}
	h.text("Sail around")
	h.press("esc", "n")
	h.wantForm()
	h.submit()
	made := h.find("task", "title", "Sail around")
	if picked != made.ID || h.a.ui.overlay != overlayNone {
		t.Fatalf("picked %q, want %q, overlay %q", picked, made.ID, h.a.ui.overlay)
	}
}

// e edits the focused row's record on top of the list, and closing the form returns to it.
func TestPickerEditReturnsToTheList(t *testing.T) {
	h := newUI(t)
	h.a.openPicker("Pick a task", "", h.a.taskPickerItems(false), nil)
	if h.a.ui.overlayInsert {
		h.press("esc")
	}
	h.press("e")
	h.wantForm()
	h.press("esc")
	if h.a.ui.overlay != overlayPicker {
		t.Fatalf("overlay %q, want the picker", h.a.ui.overlay)
	}
}

func TestPickerInlineCrudOff(t *testing.T) {
	h := newUI(t)
	h.setSetting(flow.Setting, false)
	h.a.openPicker("Pick a task", "", h.a.taskPickerItems(false), nil)
	before := h.st.Epoch()
	if h.a.ui.overlayInsert {
		h.press("esc")
	}
	h.press("n", "e")
	if h.a.ui.overlay != overlayPicker || h.st.Epoch() != before {
		t.Fatalf("overlay %q: off, n and e do nothing", h.a.ui.overlay)
	}
}
