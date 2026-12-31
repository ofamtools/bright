package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func refTestApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	a, st := newClipboardTestApp(t, nil)
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"task", "task-aaaa1111", map[string]any{"title": "Target zebra", "status": "todo"}},
		{"task", "task-bbbb2222", map[string]any{"title": "Look at /ref:task-aaaa1111 now", "status": "todo"}},
	} {
		if _, err := st.Create(context.Background(), r.kind, r.id, r.props); err != nil {
			t.Fatal(err)
		}
	}
	a.reloadCache()
	return a, st
}

func inputText(t *testing.T, a *App) string {
	t.Helper()
	ip, ok := a.over.activeInputPage()
	if !ok {
		t.Fatalf("no input is open, but %q", a.ui.currentOverlay())
	}
	return ip.Text()
}

func TestRefOpensANestedPickerAndInsertsAReference(t *testing.T) {
	for _, key := range []string{"tab", "enter", "ctrl+i", "ctrl+m"} {
		a, _ := refTestApp(t)
		a.openInput(input.Prompt{Title: "Notes"}, false, nil, nil)
		typeString(a, "see /ref")
		press(a, key)
		if a.ui.currentOverlay() != overlayPicker {
			t.Fatalf("%s opened %q", key, a.ui.currentOverlay())
		}
		typeString(a, "task")
		pickFocused(a)
		if !a.ui.overlayInsert { // a short list starts in normal mode, where e edits
			press(a, "i")
		}
		typeString(a, "zebra")
		pickFocused(a)
		if got := inputText(t, a); got != "see /ref:task:task-aaaa1111 " {
			t.Errorf("%s: the text is %q", key, got)
		}
	}
	a, _ := refTestApp(t)
	a.openInput(input.Prompt{Title: "Notes"}, false, nil, nil)
	typeString(a, "/ref more")
	if got := inputText(t, a); got != "/ref more" || a.ui.currentOverlay() != overlayInput {
		t.Errorf("a space must not open the picker: %q", got)
	}
}

func TestATypedReferenceIsCompleted(t *testing.T) {
	a, _ := refTestApp(t)
	labels := func(query string) (out []string) {
		for _, it := range a.refPrefixCandidates(query) {
			out = append(out, it.label)
		}
		return out
	}
	if got := labels("task:zeb"); !slices.Equal(got, []string{"Target zebra"}) {
		t.Errorf("records for task:zeb are %q", got)
	}
	if got := labels("task-aaaa"); !slices.Contains(got, "Target zebra") {
		t.Errorf("records for an ID are %q", got)
	}
	if got := labels("task-aaaa1111"); got != nil {
		t.Errorf("a whole reference still offers %q", got)
	}
}

func TestATypedSlashListsTheFolder(t *testing.T) {
	a, _ := refTestApp(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "notes", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes/b.md", "notes/a.md", "notes/.hidden"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	for query, want := range map[string][]string{
		"notes/":           {"a.md", "b.md", "deep/"},
		"./notes/":         {"a.md", "b.md", "deep/"},
		"~/notes/":         {"a.md", "b.md", "deep/"},
		dir + "/notes/":    {"a.md", "b.md", "deep/"},
		dir + "/notes/b":   {"b.md"},
		dir + "/notes/.hi": {".hidden"},
	} {
		var got []string
		for _, it := range a.folderCandidates(query) {
			got = append(got, it.label)
		}
		if !slices.Equal(got, want) {
			t.Errorf("@%s lists %q, want %q", query, got, want)
		}
	}
	a.openInput(input.Prompt{Title: "Notes"}, false, nil, nil)
	typeString(a, "@~/no")
	press(a, "tab")
	if got := inputText(t, a); got != "@~/notes/" || !a.prefixes.isActive() {
		t.Errorf("tab on a folder wrote %q, open %v", got, a.prefixes.isActive())
	}
}

func TestReferencesInATaskAreDotsAndPills(t *testing.T) {
	a, st := refTestApp(t)
	target := domain.Ref{Kind: "task", ID: "task-aaaa1111"}
	from, _ := a.lookupDot(domain.Ref{Kind: "task", ID: "task-bbbb2222"})
	linked := func() bool {
		return slices.ContainsFunc(a.dotsForRecord(from), func(d domain.DotSpec) bool { return d.Ref == target })
	}
	if !linked() {
		t.Error("the mentioned task is no dot")
	}
	a.switchPage(pageTasks)
	var sink strings.Builder
	a.RenderFrame(&sink)
	if text := screenText(a); strings.Contains(text, "/ref:task-aaaa1111") {
		t.Errorf("the reference is still written out:\n%s", text)
	}
	if !a.clickRefPill([]render.HitZone{{Scope: "page", Kind: refpill.HitKind, ID: target.String()}}) {
		t.Error("the click on a pill did nothing")
	}

	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: refPillsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	if _, found := newPageSnapshot(a).FindRef("", target.ID); found || linked() {
		t.Error("the setting is off, and there are still pills")
	}
}

func TestTheOutputOfACommandGoesToTheCursor(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	a, _ := refTestApp(t)
	wait := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !a.calls.waiting(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the command did not end")
			}
		}
		a.followRun()
	}
	run := func(command string) {
		press(a, "ctrl+x", "!")
		typeString(a, command)
		press(a, "enter")
	}
	a.openInput(input.Prompt{Title: "Notes", Text: "got "}, false, nil, nil)
	run("printf 'a\\nb\\n'")
	wait()
	if got := inputText(t, a); got != "got a\nb" {
		t.Errorf("the text is %q", got)
	}
	run("echo part; exit 2")
	wait()
	if got := inputText(t, a); got != "got a\nb" || !strings.Contains(a.ui.statusMsg, "exit code 2") {
		t.Errorf("after a failure the text is %q, the status %q", got, a.ui.statusMsg)
	}
	run("echo late")
	a.closeModal()
	wait()
	if reg, ok := a.registerBank().Get(domain.RegUnnamed); !ok || reg.Text != "late" {
		t.Errorf("without the text field the output is not in the register: %+v", reg)
	}
}
