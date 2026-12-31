package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/store"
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
	pressAll(a, "enter") // the first entry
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
		if err := a.runAction("file.open_mabuchii", map[string]any{"path": path}); err != nil {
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

func TestDirRecordScopesFilePickerAndIndependentStarredTracked(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := fileTree(t)
	alphaPath := filepath.Join(root, "alpha")
	betaPath := filepath.Join(root, "beta")

	// Verify dir noun schema declares tracked with a clear description.
	dirSchema := a.ui.schemaFor("dir")
	trackedSpec, hasTracked := dirSchema.PropertySpec("tracked")
	if !hasTracked || trackedSpec.Type != domain.PropBool || !strings.Contains(strings.ToLower(trackedSpec.Description), "file picker") {
		t.Fatalf("dir schema tracked spec = %+v (has=%v), want bool explaining file picker scope", trackedSpec, hasTracked)
	}

	alphaRec, err := st.Create(a.ctxBG(), "dir", domain.DirRecordID(alphaPath), map[string]any{
		"title": "Alpha Dir", "path": alphaPath, "tracked": true, "starred": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	betaRec, err := st.Create(a.ctxBG(), "dir", domain.DirRecordID(betaPath), map[string]any{
		"title": "Beta Dir", "path": betaPath, "tracked": true, "starred": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.reloadCache()

	// Independent starred/tracked: toggling starred leaves tracked intact, and vice versa.
	if err := a.runAction("record.set", map[string]any{"kind": "dir", "id": alphaRec.ID, "key": "starred", "value": true}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := st.Get(a.ctxBG(), alphaRec.Ref())
	if err != nil || !reloaded.BoolProp("starred") || !reloaded.BoolProp("tracked") {
		t.Fatalf("starring dir must preserve tracked: %+v err=%v", reloaded.Props, err)
	}
	if err := a.runAction("record.set", map[string]any{"kind": "dir", "id": alphaRec.ID, "key": "starred", "value": false}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()

	// dir.show renders TRACKED badge and explains what tracking does.
	a.openRecordShow(alphaRec.Ref())
	a.RenderFrame(io.Discard)
	showFrame := screenText(a)
	if !strings.Contains(showFrame, "TRACKED") || !strings.Contains(showFrame, "file picker scope") {
		t.Fatalf("dir.show missing tracked badge or scope explanation:\n%s", showFrame)
	}

	// Opening file picker (g /) from a focused dir record scopes directly to that dir.
	pressAll(a, "g", "/")
	if a.ui.overlay != overlayFiles {
		t.Fatalf("g / on focused dir opened %q, want %q", a.ui.overlay, overlayFiles)
	}
	if p := a.hosted.dialogs.open[0].page().(*files.Page); p.Dir() != filepath.Clean(alphaPath) {
		t.Fatalf("file picker dir = %q, want %q", p.Dir(), filepath.Clean(alphaPath))
	}
	if !strings.Contains(a.ui.statusMsg, "tracked") {
		t.Fatalf("expected tracked chip in file picker status, got %q", a.ui.statusMsg)
	}
	pressAll(a, "esc")

	// Opening dir scope picker (file.pick scope=pick) lists starred dir first with ★ tracked chip and tracked dir with ● tracked chip.
	if err := a.runAction(pickFile, map[string]any{"scope": "pick"}); err != nil {
		t.Fatal(err)
	}
	if a.ui.overlay != overlayPicker {
		t.Fatalf("file.pick scope=pick opened %q, want %q", a.ui.overlay, overlayPicker)
	}
	items := pickerItems(a)
	if len(items) < 2 || items[0].ID != betaRec.ID || items[0].Badge != "★ tracked" || items[1].ID != alphaRec.ID || items[1].Badge != "● tracked" {
		t.Fatalf("unexpected dir scope picker items: %+v", items)
	}
	// Picking the first item (Beta Dir) opens the file picker scoped directly to beta.
	pressAll(a, "enter")
	if a.ui.overlay != overlayFiles {
		t.Fatalf("selecting dir scope opened %q, want %q", a.ui.overlay, overlayFiles)
	}
	if p := a.hosted.dialogs.open[0].page().(*files.Page); p.Dir() != filepath.Clean(betaPath) {
		t.Fatalf("selected dir scope opened %q, want %q", p.Dir(), filepath.Clean(betaPath))
	}
	pressAll(a, "esc")

	// Explicit scope=<dirId> opens file picker directly rooted in that dir.
	if err := a.runAction(pickFile, map[string]any{"scope": alphaRec.ID}); err != nil {
		t.Fatal(err)
	}
	if p := a.hosted.dialogs.open[0].page().(*files.Page); p.Dir() != filepath.Clean(alphaPath) {
		t.Fatalf("file.pick scope=alpha opened %q, want %q", p.Dir(), filepath.Clean(alphaPath))
	}
	pressAll(a, "esc")

	// A dir record without a path scopes nothing, so the status does not claim it does.
	if msg := a.openScopedFilePicker(domain.Record{Kind: "dir", ID: "dir-empty"}, ""); msg != "File picker" {
		t.Fatalf("dir without a path reported %q", msg)
	}
	pressAll(a, "esc")

	// A folder that is not saved says so on its page.
	if err := a.runAction("dir.open_mabuchii", map[string]any{"path": root}); err != nil {
		t.Fatal(err)
	}
	a.RenderFrame(io.Discard)
	if got := screenText(a); strings.Contains(got, "● TRACKED") || !strings.Contains(got, "untracked · track or star") {
		t.Fatalf("page of an untracked dir:\n%s", got)
	}
}

func TestChildPanesForCachesPerEpochAndInvalidates(t *testing.T) {
	a, st, m := newFeedTestRig(t)
	ctx := a.ctxBG()
	parent, err := st.Create(ctx, "pane", "pane-parent", map[string]any{"title": "Parent", "runStatus": "running"})
	if err != nil {
		t.Fatal(err)
	}
	sh, err := st.Create(ctx, "pane", "pane-child-sh", map[string]any{"title": "Shell", "parentId": parent.ID, "harness": "shell"})
	if err != nil {
		t.Fatal(err)
	}
	relChild, err := st.Create(ctx, "pane", "pane-child-rel", map[string]any{"title": "Agent Child", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, relChild.Ref(), "parentId", parent.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	m.add(sh.ID, "Shell", "", "idle")
	a.reloadCache()

	kids := a.childPanesFor(parent.ID)
	if len(kids) != 2 || kids[0].ID != sh.ID || kids[1].ID != relChild.ID {
		t.Fatalf("childPanesFor = %+v, want [%s, %s]", kids, sh.ID, relChild.ID)
	}
	if got := a.childPanesFor("pane-none"); len(got) != 0 {
		t.Fatalf("expected nil for pane without children, got %+v", got)
	}

	// Second call hits the cached index and returns an isolated slice copy.
	kids[0].ID = "mutated"
	if again := a.childPanesFor(parent.ID); len(again) != 2 || again[0].ID != sh.ID || again[1].ID != relChild.ID {
		t.Fatalf("cached childPanesFor corrupted or missed: %+v", again)
	}

	// Archiving a child and reloading invalidates the cached index.
	if _, err := st.Patch(ctx, relChild.Ref(), map[string]any{"archived": true}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	kidsAfter := a.childPanesFor(parent.ID)
	if len(kidsAfter) != 1 || kidsAfter[0].ID != sh.ID {
		t.Fatalf("after archiving relation child: got %+v, want [%s]", kidsAfter, sh.ID)
	}
}
