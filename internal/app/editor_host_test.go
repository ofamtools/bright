package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
)

func editorRig(t *testing.T, name, text string) (*App, string, func(keys ...string)) {
	t.Helper()
	a, _, _ := newFeedTestRig(t)
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a.openFileEditor(path)
	press := func(keys ...string) {
		for _, k := range keys {
			key := keymap.Key{Name: k}
			if r := []rune(k); len(r) == 1 {
				key.Rune = r[0]
			}
			a.HandleKeyForTest(key)
			var sink bytes.Buffer
			a.RenderFrame(&sink)
		}
	}
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	return a, path, press
}

func onDisk(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestEditorTypesAndSavesText(t *testing.T) {
	a, path, press := editorRig(t, "a.txt", "one two\n")
	press("d", "w", "i", "h", "i", "ctrl+w", "g", "o", " ", "esc", "ctrl+s")
	if got := onDisk(t, path); got != "go two\n" {
		t.Fatalf("saved %q", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("saving changed the mode to %v", info.Mode())
	}
	if a.ui.majorMode != "normal" {
		t.Fatalf("esc leaves insert mode, not %s", a.ui.majorMode)
	}
}

func TestEditorLeavesTheKeysOfMabuchiiAlone(t *testing.T) {
	a, _, press := editorRig(t, "a.txt", "one\ntwo\n")
	press("g", "f")
	if a.ui.page != pageFiles {
		t.Fatalf("g f goes to Files from the editor too, not to %s", a.ui.page)
	}
	a.switchPage(pageEditor)
	press("G", "?")
	if a.ui.overlay == overlayNone {
		t.Fatal("? opens the help")
	}
}

func TestEditorPutsAPasteInAsText(t *testing.T) {
	a, path, press := editorRig(t, "a.txt", "\n")
	a.HandleKeyForTest(keymap.Key{Name: "paste_start"})
	press("d", "d", "enter", "x")
	a.HandleKeyForTest(keymap.Key{Name: "paste_end"})
	press("ctrl+s")
	if got := onDisk(t, path); got != "dd\nx\n" {
		t.Fatalf("saved %q", got)
	}
}

func TestEditorAsksBeforeItSavesOverSomebodyElse(t *testing.T) {
	a, path, press := editorRig(t, "a.txt", "one\n")
	press("x")
	if err := os.WriteFile(path, []byte("other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	press("ctrl+s")
	if got := onDisk(t, path); got != "other\n" || a.ui.overlay == overlayNone {
		t.Fatalf("the file is %q, and overlay %v", got, a.ui.overlay)
	}
	press("down", "enter", "enter")
	if got := onDisk(t, path); got != "ne\n" {
		t.Fatalf("after the answer the file is %q", got)
	}
}

func TestEditorChangesACellThroughTheDialog(t *testing.T) {
	_, path, press := editorRig(t, "a.csv", "name,city\nAda,Rome\n")
	press("l", "enter", "ctrl+u", "O", "s", "l", "o", "enter", "ctrl+s")
	if got := onDisk(t, path); got != "name,city\nAda,Oslo\n" {
		t.Fatalf("saved %q", got)
	}
}

func TestEditorRefusesWhatIsNoText(t *testing.T) {
	a, path, _ := editorRig(t, "a.txt", "one\n")
	if err := os.WriteFile(path, []byte("a\x00b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := a.lib.readForEditor(path); got.Err == nil || !strings.Contains(got.Err.Error(), "UTF-8") {
		t.Fatalf("a binary file was read: %+v", got)
	}
	if got := a.lib.readForEditor(path + ".new"); got.Err != nil || got.Stamp != "" {
		t.Fatalf("a file that is not there is a new one: %+v", got)
	}
}

func TestDraftIsOnlyForItsOwner(t *testing.T) {
	at := filepath.Join(t.TempDir(), "drafts", "one.json")
	if err := writeDraft(at, fileDraft{Path: "/a", Text: "secret", Of: "x"}); err != nil {
		t.Fatal(err)
	}
	file, _ := os.Stat(at)
	dir, _ := os.Stat(filepath.Dir(at))
	if file.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Fatalf("a draft can be read by others: %v in %v", file.Mode(), dir.Mode())
	}
}

func TestEditorKeepsWhatSomebodyElseSavedWhenJSONIsBroken(t *testing.T) {
	a, path, press := editorRig(t, "a.json", "{}\n")
	a.tell(pageEditor, page.Command{Name: "next_view"}) // to the text, if the tree is first
	for a.factsNow(t, pageEditor).Extra["view"] != "text" {
		a.tell(pageEditor, page.Command{Name: "next_view"})
	}
	press("x")
	if err := os.WriteFile(path, []byte("other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.tell(pageEditor, page.Command{Name: "command_line", Arg: "wq"})
	press("down", "enter") // save it as it is
	if got := onDisk(t, path); got != "other\n" || a.ui.overlay == overlayNone || a.ui.page != pageEditor {
		t.Fatalf("the file is %q, overlay %v, page %s", got, a.ui.overlay, a.ui.page)
	}
	press("down", "enter") // and over the other one
	if got := onDisk(t, path); got != "}\n" || a.ui.page == pageEditor {
		t.Fatalf("after both answers the file is %q on page %s", got, a.ui.page)
	}
}

func (a *App) factsNow(t *testing.T, id pageID) page.Facts {
	t.Helper()
	f, ok := a.factsOf(id)
	if !ok {
		t.Fatalf("no page %s", id)
	}
	return f
}

func TestEditorTakesAPasteAndACompletedPrefix(t *testing.T) {
	a, path, press := editorRig(t, "a.md", "one\ntwo é #ne\n")
	press("j", "A")
	tgt, ok := a.activeTextTarget(false)
	if !ok || tgt.beforeCaret() != "two é #ne" {
		t.Fatalf("the caret is after %q", tgt.beforeCaret())
	}
	if m, ok := tgt.tokenPrefixBeforeCaret(); !ok || m.Kind != domain.PrefixTag {
		t.Fatalf("#ne is the beginning of a tag: %+v", m)
	}
	tgt.replaceToken(3, "#neon ", false)
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "a\nb"}, nil
	})
	defer restore()
	press("ctrl+v", "esc", "ctrl+s")
	if got := onDisk(t, path); got != "one\ntwo é #neon a\nb\n" {
		t.Fatalf("saved %q", got)
	}
	press("u", "ctrl+s")
	if got := onDisk(t, path); got != "one\ntwo é #ne\n" {
		t.Fatalf("one undo takes the typing back: %q", got)
	}
}
