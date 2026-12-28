package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page/files"
	"bright/internal/store"
)

func pressAll(a *App, names ...string) {
	for _, name := range names {
		k := keymap.Key{Name: name}
		if len(name) == 1 {
			k.Rune = rune(name[0])
		}
		a.HandleKeyForTest(k)
	}
}

func fileTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"alpha/data.json": `{"name":"bright","list":[{"id":1,"who":"ann"},{"id":2,"who":"bo"}]}`,
		"beta/notes.md":   "# Notes\nhello\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func openFormOn(t *testing.T, a *App, st *store.Store, kind string, props map[string]any, field string) domain.Ref {
	t.Helper()
	rec, err := st.Create(a.ctxBG(), kind, "", props)
	if err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.openRecordForm(rec)
	fp, ok := a.over.activeFormPage()
	if !ok {
		t.Fatal("no form")
	}
	for i, f := range fp.Fields() {
		if f.Name == field {
			a.selectIndex(a.motionTarget(a.baseFacts()), i)
			return rec.Ref()
		}
	}
	t.Fatalf("the form has no %s", field)
	return domain.Ref{}
}

func stored(t *testing.T, a *App, st *store.Store, ref domain.Ref, prop string) string {
	t.Helper()
	rec, err := st.Get(a.ctxBG(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return rec.StringProp(prop)
}

func TestFolderFieldIsFilledFromThePicker(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	ref := openFormOn(t, a, st, "project", map[string]any{"title": "P", "cwd": filepath.Join(root, "alpha")}, "cwd")

	pressAll(a, "f")
	p, ok := a.hosted.modal(a.ui.overlay)
	picker, isPicker := p.(*files.Page)
	if !ok || !isPicker || a.ui.overlay != overlayFiles {
		t.Fatalf("f opened %T", p)
	}
	if picker.FocusedPath() != filepath.Join(root, "alpha") {
		t.Fatalf("the picker stands on %s", picker.FocusedPath())
	}
	pressAll(a, "j", "enter")
	if _, ok := a.over.activeFormPage(); !ok {
		t.Fatalf("the form is not back: %s", a.ui.overlay)
	}
	if got := stored(t, a, st, ref, "cwd"); got != filepath.Join(root, "beta") {
		t.Errorf("cwd is %q", got)
	}

	pressAll(a, "f", "l") // into beta, where there is no folder
	if picker := a.hosted.dialogs.open[1].page().(*files.Page); picker.FocusedPath() != "" {
		t.Errorf("a file is offered as a folder: %s", picker.FocusedPath())
	}
	pressAll(a, "esc")
	if got := stored(t, a, st, ref, "cwd"); got != filepath.Join(root, "beta") {
		t.Errorf("esc changed cwd to %q", got)
	}
}

func TestFileFieldTakesAFileAndTheSettingSaysHow(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	ref := openFormOn(t, a, st, "document", map[string]any{"title": "D", "path": filepath.Join(root, "alpha", "gone.md")}, "path")
	pressAll(a, "enter")
	if fp, ok := a.over.activeFormPage(); !ok || !fp.EditingText() {
		t.Fatal("enter types as before, unless the setting says so")
	}
	pressAll(a, "esc")

	setPicker := func(how string) {
		if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.path_picker", "key": "value", "value": how}); err != nil {
			t.Fatal(err)
		}
		a.reloadCache()
	}
	setPicker("off")
	pressAll(a, "f")
	if a.ui.overlay != overlayForm {
		t.Fatalf("off opened %s", a.ui.overlay)
	}
	setPicker("enter")
	pressAll(a, "enter")
	if a.ui.overlay != overlayFiles {
		t.Fatalf("enter opened %s", a.ui.overlay)
	}
	pressAll(a, "enter")
	if got := stored(t, a, st, ref, "path"); got != filepath.Join(root, "alpha", "data.json") {
		t.Errorf("path is %q", got)
	}
}

func TestFolderListGetsAPickedFolder(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	ref := openFormOn(t, a, st, "project", map[string]any{"title": "P", "cwd": filepath.Join(root, "alpha"), "dirs": []any{filepath.Join(root, "alpha")}}, "dirs")
	pressAll(a, "enter")
	pressAll(a, "esc", "enter") // the first entry
	fp, ok := a.over.activeFormPage()
	if !ok || !fp.IsDraft() || fp.Fields()[0].Type != domain.PropDir {
		t.Fatalf("no form for a folder: %s %+v", a.ui.overlay, fp)
	}
	pressAll(a, "f", "j", "enter", "ctrl+s")
	rec, _ := st.Get(a.ctxBG(), ref)
	if got := domain.Strings(rec.Props["dirs"]); len(got) != 1 || got[0] != filepath.Join(root, "beta") {
		t.Errorf("dirs are %v", got)
	}
}

func TestPickerFillsAPropertyAndFindsAFile(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	rec, err := st.Create(a.ctxBG(), "context", "", map[string]any{"title": "C"})
	if err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	if err := a.runAction(pickFile, map[string]any{"kind": "context", "id": rec.ID, "key": "path", "path": root}); err != nil {
		t.Fatal(err)
	}
	pressAll(a, "p") // a file or a folder: enter would go in
	if got := stored(t, a, st, rec.Ref(), "path"); got != filepath.Join(root, "alpha") || a.ui.hasOverlay() {
		t.Errorf("path is %q, open %q", got, a.ui.overlay)
	}

	pressAll(a, "g", "/")
	if a.ui.overlay != overlayFiles {
		t.Fatalf("g / opened %q", a.ui.overlay)
	}
	pressAll(a, "esc")
	a.lookForFile(filepath.Join(root, "beta"))
	pressAll(a, "enter")
	if a.ui.page != pageShow || a.ui.hasOverlay() || a.showRef().Kind != "file" {
		t.Errorf("page %s, overlay %q, shows %v", a.ui.page, a.ui.overlay, a.showRef())
	}
}

func TestFileOfARecordIsRead(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	pressAll(a, "g", "f")
	a.hosted.pages[pageFiles].(*files.Page).SetDir(filepath.Join(root, "alpha"))
	pressAll(a, "g", "/")
	if a.ui.overlay != overlayFiles {
		t.Fatalf("g / opened %q: %s", a.ui.overlay, a.ui.statusMsg)
	}
	pressAll(a, "esc", "g", ".")
	if a.ui.overlay != overlayReader {
		t.Fatalf("g . opened %q: %s", a.ui.overlay, a.ui.statusMsg)
	}
	frame := func() string {
		a.RenderFrame(io.Discard)
		return screenText(a)
	}
	if got := frame(); !strings.Contains(got, "name  bright") || strings.Contains(got, `{"name"`) {
		t.Errorf("no outline on %s: %q", a.ui.page, a.ui.statusMsg)
	}
	pressAll(a, "v")
	if got := frame(); !strings.Contains(got, `{"name"`) {
		t.Errorf("v does not show the file as it is:\n%s", got)
	}
	pressAll(a, "esc")
	if a.ui.hasOverlay() || a.ui.page != pageFiles {
		t.Errorf("esc left %q on %s", a.ui.overlay, a.ui.page)
	}
	rec, err := st.Create(a.ctxBG(), "document", "", map[string]any{"title": "D", "path": filepath.Join(root, "beta", "notes.md")})
	if err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.openRecordShow(rec.Ref())
	pressAll(a, "g", ".")
	if got := frame(); a.ui.overlay != overlayReader || !strings.Contains(got, "hello") || strings.Contains(got, "# Notes") {
		t.Errorf("the file of a document is not read on %s: %q %q", a.ui.page, a.ui.overlay, a.ui.statusMsg)
	}
	pressAll(a, "esc")
	if err := a.runAction(readFile, map[string]any{"path": filepath.Join(root, "beta")}); err != nil {
		t.Fatal(err)
	}
	if got := a.hosted.pages[pageFiles].(*files.Page).Dir(); got != filepath.Join(root, "beta") {
		t.Errorf("a folder opened %s", got)
	}
}

func TestPageOfAFileShowsItLaidOutUnlessPlain(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	path := filepath.Join(fileTree(t), "alpha", "data.json")
	content := func() string {
		if err := a.runAction("file.open_bright", map[string]any{"path": path}); err != nil {
			t.Fatal(err)
		}
		a.RenderFrame(io.Discard)
		return screenText(a)
	}
	if got := content(); !strings.Contains(got, "name  bright") {
		t.Errorf("no outline on the page of a file:\n%s", got)
	}
	if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.file_reader", "key": "value", "value": "plain"}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	if got := content(); !strings.Contains(got, `{"name"`) {
		t.Errorf("plain still lays it out:\n%s", got)
	}
}
