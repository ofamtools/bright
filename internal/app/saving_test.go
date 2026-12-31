package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/optimistic"
)

func TestStarIsShownBeforeItIsSaved(t *testing.T) {
	for _, first := range []bool{true, false} {
		h := newUI(t)
		h.a.savesLater = true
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

func TestStarThatIsNotSavedGoesBackAndAsks(t *testing.T) {
	h := newUI(t)
	h.a.savesLater = true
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
	if !h.a.refused(rec.Ref()) {
		t.Fatalf("the write is not kept to be asked about: %v", h.st.Writes())
	}
	clickHitCenter(h.a, findHitZone(t, h.a, "shell", "badge", "write.dismiss", -1))
	if open := h.st.Writes(); len(open) != 0 {
		t.Errorf("%d writes are left after it was given up", len(open))
	}
}

func TestNewTaskIsShownWhileTheWriterIsBusy(t *testing.T) {
	h := newUI(t)
	h.a.savesLater = true
	hold := make(chan struct{})
	free := sync.OnceFunc(func() { close(hold) })
	defer free()
	if _, err := h.st.Write(context.Background(), domain.Ref{Kind: "setting", ID: optimisticWritesSetting}, map[string]any{"note": "x"},
		func(context.Context) error { <-hold; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.a.runAction("task.create", map[string]any{"title": "Descale the kettle"}); err != nil {
		t.Fatal(err)
	}
	var made domain.Record
	for rec := range h.a.lib.cachedRecords("task") {
		if rec.Title() == "Descale the kettle" {
			made = rec
		}
	}
	if made.ID == "" {
		t.Fatal("the window does not show it")
	}
	if _, err := h.st.Get(context.Background(), made.Ref()); err == nil {
		t.Fatal("it is saved already")
	}
	if rec, err := h.a.stored(context.Background(), made.Ref()); err != nil || rec.Title() != made.Title() {
		t.Fatalf("who goes on with it gets %v, %v", rec, err)
	}
	free()
	h.a.savedFirst()
	if got := h.get("task", made.ID).Title(); got != made.Title() {
		t.Fatalf("saved is %q", got)
	}
}

func TestFailedWriteIsOnItsPageAndTheBannerCanBeOff(t *testing.T) {
	for _, on := range []bool{true, false} {
		h := newUI(t)
		if _, err := h.st.Upsert(context.Background(), "setting", failedBannerSetting, map[string]any{"value": on}); err != nil {
			t.Fatal(err)
		}
		h.press("g", "4")
		h.screen()
		rec, _ := h.a.focusedRecord()
		fails := errors.New("no room on the disk")
		h.a.saveSoon(optimistic.Setting(rec, map[string]any{"title": "Never kept"}), func(context.Context) error { return fails }, func(error) {})
		if shown := strings.Contains(h.screen(), "Not saved: "+h.a.propLabel(rec.Kind, "title")+" of "); !shown {
			t.Errorf("banner %v: the owner does not hear of it", on)
		}
		h.a.ui.setStatus("", false)
		if shown := strings.Contains(h.screen(), "Not saved: "); shown != on {
			t.Errorf("banner %v: it is shown: %v", on, shown)
		}
		if err := h.a.runAction("ui.page.writes", nil); err != nil {
			t.Fatal(err)
		}
		if text := h.screen(); !strings.Contains(text, "Never kept") || !strings.Contains(text, "no room on the disk") {
			t.Errorf("the page shows\n%s", text)
		}
		fails = nil
		clickHitCenter(h.a, findHitZone(t, h.a, "page", "retry", "", -1))
		h.a.savedFirst()
		if left := h.st.Writes(); len(left) != 0 {
			t.Errorf("%d writes are left after the retry", len(left))
		}
	}
}
