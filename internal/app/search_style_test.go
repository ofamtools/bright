package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/result"
	"ofam.dev/mabuchii/internal/render"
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
			if _, typing, on := h.a.typedFilter(); on && !typing {
				h.press("/")
			}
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
	h.press("/")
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

// The files window is a dialog with a search box of its own: enter leaves it too, and n and N
// step through what it finds.
func TestFilesWindowIsSearched(t *testing.T) {
	h := newUI(t)
	h.a.lookForFile(fileTree(t))
	h.press("/")
	h.text("beta")
	h.press("alt+/")
	h.press("enter")
	if text, typing, on := h.a.typedFilter(); !on || typing || text != "beta" || h.a.ui.currentOverlay() != overlayFiles {
		t.Fatalf("after enter: filter %v, typing %v, text %q, overlay %q", on, typing, text, h.a.ui.currentOverlay())
	}
	h.press("n")
	if p := h.a.hosted.dialogs.open[0].page().(*files.Page); filepath.Base(p.FocusedPath()) != "beta" {
		t.Errorf("n goes to %q: %s", p.FocusedPath(), h.a.ui.statusMsg)
	}
}

// The palette finds an action by the key that it has now, not by the one it was made with.
func TestPaletteSearchKnowsTheKeysInUse(t *testing.T) {
	h := newUI(t)
	h.press(":")
	for i, e := range h.a.overlayActionItems(h.a.currentFacts()) {
		if e.key == "" || e.key == e.spec.DefaultKey {
			continue
		}
		matcher := domain.CompileFilterMode(domain.FilterModeSpec{ID: "substring", MatchType: "substring"}, e.key)
		if rows, _ := h.a.matchingRows(matcher); !slices.Contains(rows, i) {
			t.Errorf("%s is not found by its key %q", e.spec.ID, e.key)
		}
		return
	}
	t.Fatal("no action has another key than its first one")
}

func TestResultTextIsSearched(t *testing.T) {
	for _, style := range []string{styleFilter, styleSearch} {
		h := newUI(t)
		h.a.runSearchStyle(map[string]any{"style": style})
		p := result.Spec().New()
		text := strings.Repeat("nothing\n", 60) + "zebra\n" + strings.Repeat("nothing\n", 60)
		s := newPageSnapshot(h.a)
		p.Do(page.Settle{W: 100, H: 20}, s)
		p.Do(page.Answered{Answer: page.Answer{Title: "Read", Action: "x", Data: text, Shown: true}}, s)
		for _, r := range "zebra" {
			p.Do(page.Search{Rune: r}, s)
		}
		h.a.screen.Clear(render.DefaultPalette().Bg)
		p.Draw(page.Canvas{Screen: h.a.screen, Area: render.Rect{W: 100, H: 20}, Palette: render.DefaultPalette()}, s)
		if !strings.Contains(screenText(h.a), "zebra") {
			t.Errorf("%s does not go to the line:\n%s", style, screenText(h.a))
		}
	}
}

// The bank of dictations is searched as every list is. The other parts of its page are not, so n
// stays the next track there.
func TestDictationBankIsSearched(t *testing.T) {
	h := newUI(t)
	for id, text := range map[string]string{"d1": "call the bank", "d2": "buy milk", "d3": "bank holiday"} {
		if _, err := h.st.Create(t.Context(), domain.DictationKind, id, map[string]any{"title": id, "transcript": text}); err != nil {
			t.Fatal(err)
		}
	}
	h.a.refreshCacheIfNeeded()
	h.a.openAudio(domain.AudioPartBank)
	h.screen()
	h.press("/")
	h.text("bank")
	size := func() int { return h.a.motionTarget(h.a.baseFacts()).size }
	if got := size(); got != 2 {
		t.Fatalf("the filter leaves %d rows, want 2", got)
	}
	h.press("alt+/", "enter")
	if got := size(); got != 3 {
		t.Fatalf("the search leaves %d rows, want all 3", got)
	}
	for range 3 {
		h.press("n")
		if f, _ := h.a.hostedFacts(); f.Focused.ID == "d2" {
			t.Error("n stops at a dictation that does not match")
		}
	}
	h.a.openAudio(domain.AudioPartMedia)
	if h.a.finding() {
		t.Error("n searches among the media, where it is the next track")
	}
}

func TestPaletteFilterEnterPutsCaretAtEndForEveryKey(t *testing.T) {
	for _, key := range []string{"i", "a", "A", "/"} {
		for _, leave := range []string{"esc", "enter"} {
			h := newUI(t)
			h.press(":")
			h.text("alp")
			h.press(leave)
			if h.a.ui.isOverlayInsert() {
				t.Fatalf("leave=%s: expected normal mode", leave)
			}
			h.press(key)
			if !h.a.ui.isOverlayInsert() {
				t.Fatalf("leave=%s key=%s: expected insert mode", leave, key)
			}
			f, ok := h.a.dialogFacts()
			if !ok || f.Caret != len("alp") {
				t.Fatalf("leave=%s key=%s: caret=%d, want %d (ok=%v)", leave, key, f.Caret, len("alp"), ok)
			}
			h.text("h")
			if f, ok := h.a.dialogFacts(); !ok || f.EditText != "alph" {
				t.Fatalf("leave=%s key=%s: text=%q, want %q (ok=%v)", leave, key, f.EditText, "alph", ok)
			}
		}
	}
}
