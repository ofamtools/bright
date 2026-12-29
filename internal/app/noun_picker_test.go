package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

// o on a picker record opens that picker, and g : always opens the one of all nouns.
func TestKeysOnAFocusedPickerRecord(t *testing.T) {
	for _, tc := range []struct{ id, keys, overlay, title string }{
		{"picker.palette", "o", string(overlayPalette), ""},
		{"picker.actions", "o", string(overlayActions), ""},
		{"picker.help", "o", string(overlayHelp), ""},
		{"picker.records", "o", string(overlayPicker), "Nouns"},
		{"picker.palette", "g:", string(overlayPicker), "Nouns"},
	} {
		t.Run(tc.id+" "+tc.keys, func(t *testing.T) {
			a, _ := newRefCreateTestApp(t)
			a.openRecordShowWithView(domain.Ref{Kind: "picker", ID: tc.id}, "")
			if rec, ok := a.focusedRecord(); !ok || rec.ID != tc.id {
				t.Fatalf("the focus is on %q", rec.ID)
			}
			typeKeys(a, tc.keys)
			if got := string(a.ui.currentOverlay()); got != tc.overlay {
				t.Fatalf("opened %q, want %q", got, tc.overlay)
			}
			if title := dialogTitle(a); !strings.Contains(title, tc.title) {
				t.Errorf("opened the picker %q, want %q", title, tc.title)
			}
			if open, ok := a.over.activePickerPage(); ok && tc.keys == "g:" && open.PickerID() != "picker.nouns" {
				t.Errorf("opened %q", open.PickerID())
			}
		})
	}
}

// Relating from Now What? keeps the chosen record as the one the relation starts from.
func TestRelateFromNowWhatKeepsTheRecord(t *testing.T) {
	a, st := newRefCreateTestApp(t)
	from, err := st.Create(t.Context(), "project", "p-from", map[string]any{"title": "Source Project"})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	if _, _, err := a.pickerAction("picker.open", map[string]any{"targetKind": "project", "section": "records"}); err != nil {
		t.Fatal(err)
	}
	take := func(filter string) {
		t.Helper()
		if _, typing, _ := a.typedFilter(); !typing {
			a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
		}
		typeKeys(a, filter)
		pickFocused(a)
	}
	take("Source Project")
	take("ON Other Things")
	take("Relate to another")
	if a.ui.currentOverlay() != overlayPicker || !strings.Contains(dialogTitle(a), from.Title()) {
		t.Fatalf("opened %q %q, want the picker that relates %q", a.ui.currentOverlay(), dialogTitle(a), from.Title())
	}
}
