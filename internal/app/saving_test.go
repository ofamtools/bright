package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func TestStarIsShownBeforeItIsSaved(t *testing.T) {
	for _, first := range []bool{true, false} {
		h := newUI(t)
		h.press("g", "4")
		if _, err := h.st.Upsert(context.Background(), "setting", optimisticWritesSetting, map[string]any{"value": first}); err != nil {
			t.Fatal(err)
		}
		h.screen()
		rec, ok := h.a.focusedRecord()
		if !ok {
			t.Fatal("nothing has the focus")
		}
		was := rec.BoolProp("starred")

		// The writer is busy, so nothing that goes in the background can be saved yet.
		hold := make(chan struct{})
		if _, err := h.st.Write(context.Background(), domain.Ref{Kind: "setting", ID: optimisticWritesSetting}, map[string]any{"note": "x"},
			func(context.Context) error { <-hold; return nil }, nil); err != nil {
			t.Fatal(err)
		}
		if !first {
			close(hold) // the action waits for what came before it
		}
		h.a.handleKey(keymap.Key{Name: "*", Rune: '*'})
		h.screen()
		shown, _ := h.a.focusedRecord()
		if shown.ID != rec.ID || shown.BoolProp("starred") == was {
			t.Errorf("setting %v: the window shows %s with %v", first, shown.ID, shown.BoolProp("starred"))
		}
		if isSaved := h.get(rec.Kind, rec.ID).BoolProp("starred") != was; isSaved == first {
			t.Errorf("setting %v: saved is %v", first, isSaved)
		}
		if first {
			close(hold)
		}
		h.a.savedFirst()
		if h.screen(); h.get(rec.Kind, rec.ID).BoolProp("starred") == was {
			t.Errorf("setting %v: it was never saved", first)
		}
	}
}

func TestStarThatIsNotSavedGoesBackAndSaysWhy(t *testing.T) {
	h := newUI(t)
	h.press("g", "4")
	h.screen()
	rec, _ := h.a.focusedRecord()
	hold := make(chan struct{})
	if _, err := h.st.Write(context.Background(), domain.Ref{Kind: "setting", ID: optimisticWritesSetting}, map[string]any{"note": "x"},
		func(context.Context) error { <-hold; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	h.a.handleKey(keymap.Key{Name: "*", Rune: '*'})
	if err := h.st.Delete(context.Background(), rec.Ref()); err != nil {
		t.Fatal(err)
	}
	close(hold)
	h.a.savedFirst()
	h.screen()
	if text, isErr := h.a.ui.status(); !isErr || !strings.HasPrefix(text, "Not saved: ") {
		t.Errorf("the status line says %q", text)
	}
	if open := h.st.Writes(); len(open) != 0 {
		t.Errorf("%d writes are left", len(open))
	}
}
