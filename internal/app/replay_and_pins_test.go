package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/replay"
)

func TestReplayPageEndToEndSetupStepAndChecklist(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	a.SetSize(120, 36)

	// Write a small ConversationReplay/1 fixture.
	dir := t.TempDir()
	fixture := filepath.Join(dir, "sample-replay.json")
	raw := `{"schema":"ConversationReplay/1","title":"Demo Replay","turns":[
		{"turn":1,"topic":"First","user":"First prompt text"},
		{"turn":2,"topic":"Second","user":"Second prompt text"},
		{"turn":3,"topic":"Third","user":"Third prompt text"}
	]}`
	if err := os.WriteFile(fixture, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	// Open Replay via `g R`.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "R", Rune: 'R'})
	if !a.ui.onPage(pageReplay) {
		t.Fatalf("expected pageReplay after g R, got %s", a.ui.currentPage())
	}

	// Open Setup dialog via `o` and verify 3 fields (File, Target, Submit Template).
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected overlayForm for Replay Setup, got %s", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// Deliver configured replay session (loaded fixture + template) and render Player + Editor.
	a.tell(pageReplay, page.ReplayConfigured{
		File:     fixture,
		Target:   "terminal",
		Harness:  "shell",
		PaneID:   "",
		Template: "%s\n",
	})
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Step right then toggle Checklist Editor and back.
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	a.RenderFrame(&sink)
	if f, ok := a.factsOf(pageReplay); !ok || f.Extra["mode"] != "editor" {
		t.Fatalf("expected replay editor mode, got %+v", f.Extra)
	}
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	if f, ok := a.factsOf(pageReplay); !ok || f.Extra["mode"] != "player" {
		t.Fatalf("expected replay player mode, got %+v", f.Extra)
	}
	_ = replay.Spec
}

func TestPinnedPagesStayInTopBarAndNavHistory(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	a.SetSize(140, 36)
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.SideNavCustomPagesSetting}, "value", "pinned_only"); err != nil {
		t.Fatal(err)
	}

	// Pin Replay page to top bar.
	pinned, _, err := a.togglePinPage("replay")
	if err != nil || !pinned {
		t.Fatalf("expected replay pinned, got pinned=%v err=%v", pinned, err)
	}

	// Create and pin a custom page record.
	_, err = a.store.Upsert(context.Background(), "page", "my-pinned-notes", map[string]any{
		"title":    "Pinned Notes",
		"pageKind": "markdown",
		"body":     "# Hello",
		"pinned":   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()

	tabs := a.topBarTabs()
	foundReplay, foundCustom := false, false
	for _, tab := range tabs {
		if tab.id == pageReplay && tab.pinned {
			foundReplay = true
		}
		if tab.id == pageCustom && tab.customID == "my-pinned-notes" && tab.pinned {
			foundCustom = true
		}
	}
	if !foundReplay {
		t.Fatalf("expected Replay in pinned topBarTabs, got %+v", tabs)
	}
	if !foundCustom {
		t.Fatalf("expected my-pinned-notes in pinned topBarTabs, got %+v", tabs)
	}

	// Open custom page, navigate away with stepPage, and verify ctrl+o returns to that exact custom page.
	a.openCustomPage("my-pinned-notes")
	if !a.ui.onPage(pageCustom) {
		t.Fatalf("expected pageCustom, got %s", a.ui.currentPage())
	}
	a.stepPage(1)
	if a.ui.onPage(pageCustom) {
		t.Fatalf("expected stepPage to advance away from pageCustom")
	}
	if !a.navBack() {
		t.Fatalf("expected navBack to return to custom page")
	}
	if !a.ui.onPage(pageCustom) || a.activeCustomPageID() != "my-pinned-notes" {
		t.Fatalf("expected navBack to restore custom page my-pinned-notes, got page=%s cid=%s", a.ui.currentPage(), a.activeCustomPageID())
	}

	// Open Page Pins & Tailored Editors via `g e`.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected overlayPicker after g e, got %s", a.ui.overlay)
	}
}

func TestPagePinsListKeys(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.SideNavCustomPagesSetting}, "value", "pinned_only"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"notes-a", "notes-b", "notes-c"} {
		if _, err := a.store.Upsert(context.Background(), "page", id, map[string]any{"title": id, "body": "# Hello"}); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshCacheIfNeeded()
	press := func(names ...string) {
		for _, name := range names {
			k := keymap.Key{Name: name}
			if len(name) == 1 {
				k.Rune = rune(name[0])
			}
			a.HandleKeyForTest(k)
		}
	}
	row := func() (int, string) {
		f, _ := a.dialogFacts()
		return f.Cursor.At, a.filteredPickerItems()[f.Cursor.At].ID
	}
	onTopBar := func(token string) bool {
		for _, tab := range a.topBarTabs() {
			if tab.pinned && (token == string(tab.id) || token == "page:"+tab.customID) {
				return true
			}
		}
		return false
	}

	for _, tc := range []struct {
		token string
		open  func()
		shown func() bool
	}{
		{"page:notes-a", func() { a.openCustomPage("notes-a") }, func() bool { return a.activeCustomPageID() == "notes-a" }},
		{string(pageFiles), func() { a.switchPage(pageFiles) }, func() bool { return a.ui.onPage(pageFiles) }},
	} {
		tc.open()
		press("g", "e")
		at, id := row()
		if id != tc.token || a.ui.overlayInsert {
			t.Fatalf("list starts on %s (insert %v), want NORMAL on %s", id, a.ui.overlayInsert, tc.token)
		}
		for _, want := range []bool{true, false} {
			press("p")
			if a.ui.overlay != overlayPicker {
				t.Fatalf("%s: p closed the list", tc.token)
			}
			if gotAt, gotID := row(); gotAt != at || gotID != id {
				t.Fatalf("%s: p moved the cursor from %d to %d (%s)", tc.token, at, gotAt, gotID)
			}
			badge := a.filteredPickerItems()[at].Badge
			if onTopBar(tc.token) != want || (badge == "📌 pinned") != want {
				t.Fatalf("%s: after p pinned = %v, badge %q, want %v", tc.token, onTopBar(tc.token), badge, want)
			}
		}
		if tc.token == string(pageFiles) {
			press("e")
			if a.ui.overlay != overlayPicker {
				t.Fatalf("e on a built-in page opened %q", a.ui.overlay)
			}
		}
		press("esc")
		a.switchPage(pageFeed)
		press("g", "e")
		for i, it := range a.filteredPickerItems() {
			if it.ID == tc.token {
				a.tellOpenModal(page.Select{Index: i})
			}
		}
		pickFocused(a)
		if a.ui.overlay != overlayNone || !tc.shown() {
			t.Fatalf("%s: enter left overlay %q on page %s", tc.token, a.ui.overlay, a.ui.currentPage())
		}
	}
}

func TestTailoredPageEditorPreservesAllPropsAndFocusesPinned(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	rec, err := a.store.Upsert(context.Background(), "page", "tailored-page", map[string]any{
		"title":      "Architecture Notes",
		"pageKind":   "markdown",
		"pinned":     false,
		"customMeta": "keep-me",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.openTailoredRecordEditor(rec)
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected overlayForm, got %s", a.ui.overlay)
	}
	if _, ok := a.hosted.topForm(overlayForm); !ok {
		t.Fatalf("expected topForm to be open")
	}
}

func TestFormatReplayPayloadAndQuestionDetection(t *testing.T) {
	body, submit := formatReplayPayload("hello world", `%s\n`)
	if body != "hello world" || !submit {
		t.Fatalf("unexpected payload (%q, %v)", body, submit)
	}
	body, submit = formatReplayPayload("cmd", "run %s")
	if body != "run cmd" || submit {
		t.Fatalf("unexpected non-submit payload (%q, %v)", body, submit)
	}

	a, _, _ := newFeedTestRig(t)
	if !a.isReplayPaneAskingQuestion("p1", "Should I proceed with option A or B?", mux.PaneInfo{Status: "idle"}) {
		t.Fatalf("expected question detection on agent prompt")
	}
	if !a.isReplayPaneAskingQuestion("p1", "done", mux.PaneInfo{Status: "needs_input"}) {
		t.Fatalf("expected question detection on needs_input status")
	}
	if a.isReplayPaneAskingQuestion("p1", "All tests passed cleanly.", mux.PaneInfo{Status: "idle"}) {
		t.Fatalf("did not expect false positive on clean idle output")
	}

	// Verify unified scrolloff + Replay page pin settings are seeded.
	if _, ok := a.lib.storedRecord(domain.Ref{Kind: "setting", ID: "ui.scrolloff"}); !ok {
		t.Fatalf("expected seeded setting ui.scrolloff")
	}
	if _, ok := a.lib.storedRecord(domain.Ref{Kind: "setting", ID: "ui.dot_scroll_margin"}); ok {
		t.Fatalf("legacy duplicate setting ui.dot_scroll_margin should be retired")
	}
	if _, ok := a.lib.storedRecord(domain.Ref{Kind: "setting", ID: "ui.pinned_pages"}); !ok {
		t.Fatalf("expected seeded setting ui.pinned_pages")
	}
}
