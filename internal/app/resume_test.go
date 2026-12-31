package app

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/reply"
	"ofam.dev/mabuchii/internal/store"
)

// restarted hands a over to a new window on the same store, through the real variable and file.
func restarted(t *testing.T, a *App) *App {
	t.Helper()
	return startedWith(t, a, handedOver(t, a))
}

func handedOver(t *testing.T, a *App) []string {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	err, ok := a.reloadExec("/bin/bright").(*ErrReloadExec)
	if !ok {
		t.Fatal("no request for a restart")
	}
	env, _ := err.Environ([]string{"HOME=/h", resumeEnv + "=/old"})
	return env
}

func startedWith(t *testing.T, before *App, env []string) *App {
	t.Helper()
	t.Setenv(resumeEnv, "")
	for _, v := range env {
		if path, ok := strings.CutPrefix(v, resumeEnv+"="); ok {
			t.Setenv(resumeEnv, path)
		}
	}
	a := newTestAppWithStore(t, before.store)
	a.resume.hold(TakeResume())
	if v, set := os.LookupEnv(resumeEnv); set {
		t.Errorf("a pane would inherit %q", v)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), resumePrefix+"*")); len(left) > 0 {
		t.Errorf("a file stays behind: %v", left)
	}
	a.SetSize(before.screen.Size())
	a.refreshCacheIfNeeded()
	a.comeBack(time.Now())
	a.RenderFrame(io.Discard)
	return a
}

func demoWindow(t *testing.T) *App {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDemo(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	a.SetSize(170, 45)
	a.RenderFrame(io.Discard)
	return a
}

// TestEveryPageComesBackAfterAnUpdate moves on each page, and compares what each page would keep
// in the window before and the one after.
func TestEveryPageComesBackAfterAnUpdate(t *testing.T) {
	a := demoWindow(t)
	kept := 0
	for id := range a.hosted.pages {
		if id == pageAsksBefore || id == pagePipelinesBefore || !a.hosted.keepsPlace(id) {
			continue
		}
		kept++
		a.switchPage(id)
		a.RenderFrame(io.Discard)
		if id != pageSandbox { // it takes the keys
			press(a, "j", "j", "l")
		}
		a.RenderFrame(io.Discard)
	}
	if kept < 25 {
		t.Fatalf("only %d pages keep their place", kept)
	}
	before := a.hosted.keepPages(newPageSnapshot(a))
	b := restarted(t, a)
	if b.ui.currentPage() != a.ui.currentPage() {
		t.Errorf("came back to %s, not %s", b.ui.currentPage(), a.ui.currentPage())
	}
	for id := range b.hosted.pages {
		b.hosted.page(id)
	}
	after := b.hosted.keepPages(newPageSnapshot(b))
	for id, was := range before {
		var x, y any
		_, _ = json.Unmarshal(was, &x), json.Unmarshal(after[id], &y)
		if !reflect.DeepEqual(x, y) {
			t.Errorf("%s\n before %s\n after  %s", id, was, after[id])
		}
	}
}

// TestUpdateComesBackToTheSameRecord: other rows came in above it meanwhile.
func TestUpdateComesBackToTheSameRecord(t *testing.T) {
	a := demoWindow(t)
	a.switchPage(pageTasks)
	a.RenderFrame(io.Discard)
	press(a, "j", "j")
	on, ok := a.focusedRecord()
	if !ok {
		t.Fatal("no task has the focus")
	}
	a.ui.keepDraft("Reply to X", "half a thought")
	a.reply.Return(reply.Kept{Drafts: []reply.KeptDraft{{Thread: on.Ref(), Text: "not sent"}}}, time.Now())
	a.pushNavHistory()
	a.openRecordShow(on.Ref())
	a.RenderFrame(io.Discard)
	env := handedOver(t, a)
	var frontIDs []string
	for i := range 3 {
		created, err := a.store.Create(context.Background(), "task", "", map[string]any{"title": "New " + string(rune('a'+i)), "status": "doing"})
		if err != nil {
			t.Fatal(err)
		}
		frontIDs = append(frontIDs, created.ID)
	}
	if err := a.store.SaveChecklistItemOrder(context.Background(), domain.DefaultTasksChecklistID, frontIDs); err != nil {
		t.Fatal(err)
	}
	b := startedWith(t, a, env)
	if got := b.showRef(); b.ui.currentPage() != pageShow || got != on.Ref() {
		t.Fatalf("on %s with %s, not on Show with %s", b.ui.currentPage(), got, on.Ref())
	}
	if b.ui.overlayDrafts["Reply to X"] != "half a thought" || len(b.reply.Keep().Drafts) != 1 {
		t.Error("a draft is lost")
	}
	if f, _ := b.factsOf(pageTasks); f.Focused.Ref() != on.Ref() {
		t.Errorf("Tasks is on %q, not %q", f.Focused.Title(), on.Title())
	}
	b.navBack()
	if b.ui.currentPage() != pageTasks {
		t.Errorf("back goes to %s", b.ui.currentPage())
	}
}

func TestOnlyAnUpdateComesBack(t *testing.T) {
	a := demoWindow(t)
	a.switchPage(pageData)
	a.RenderFrame(io.Discard)
	if b := startedWith(t, a, nil); b.ui.currentPage() != pageFocus {
		t.Errorf("a normal start opens %s", b.ui.currentPage())
	}
	write := func(text string) []string {
		path := filepath.Join(os.TempDir(), resumePrefix+"x")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return []string{resumeEnv + "=" + path}
	}
	t.Setenv("TMPDIR", t.TempDir())
	now := time.Now().Format(time.RFC3339Nano)
	for name, c := range map[string]struct {
		file string
		want pageID
	}{
		"broken":         {`{"at": "` + now, pageFocus},
		"not an object":  {`[1, 2]`, pageFocus},
		"old":            {`{"at":"2020-01-01T00:00:00Z","db":":memory:","parts":{"shell":{"page":"data"}}}`, pageFocus},
		"another store":  {`{"at":"` + now + `","db":"/x","parts":{"shell":{"page":"data"}}}`, pageFocus},
		"unknown page":   {`{"at":"` + now + `","db":":memory:","parts":{"shell":{"page":"nope"}}}`, pageFocus},
		"unknown fields": {`{"at":"` + now + `","db":":memory:","new":1,"parts":{"later":[1],"side":7,"shell":{"page":"data","tag":4,"more":{}}},"pages":{"data":"x","tasks":{"board":[]}}}`, pageData},
	} {
		if b := startedWith(t, a, write(strings.ReplaceAll(c.file, `":memory:"`, `"`+a.store.Path()+`"`))); b.ui.currentPage() != c.want {
			t.Errorf("%s: opens %s, not %s", name, b.ui.currentPage(), c.want)
		}
	}
	if b := startedWith(t, a, []string{resumeEnv + "=" + filepath.Join(os.TempDir(), resumePrefix+"gone")}); b.ui.currentPage() != pageFocus {
		t.Error("a file that is gone changes the start")
	}
	if _, err := a.store.Patch(t.Context(), domain.Ref{Kind: "setting", ID: domain.ResumeAfterUpdateSetting}, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	if env := handedOver(t, a); len(env) != 1 {
		t.Errorf("with the setting off a new program gets %v", env)
	}
}

// TestARestartThatFailsLeavesNothing: the program that is asked for does not start.
func TestARestartThatFailsLeavesNothing(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	e := &ErrReloadExec{ExePath: "/x", kept: []byte("{}")}
	env, drop := e.Environ(nil)
	path := strings.TrimPrefix(env[0], resumeEnv+"=")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v", info, err)
	}
	drop()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
}

// brokenPage cannot come back.
type brokenPage struct{ page.Page }

func (brokenPage) Keep(page.Snapshot) any                { panic("keep") }
func (brokenPage) Resume(json.RawMessage, page.Snapshot) { panic("resume") }

func TestABrokenPageCostsOnlyItself(t *testing.T) {
	a := demoWindow(t)
	a.switchPage(pageData)
	press(a, "j")
	data, _ := a.hosted.page(pageData)
	a.hosted.pages[pageActivity] = brokenPage{data}
	a.hosted.page(pageActivity)
	if b := restarted(t, a); b.ui.currentPage() != pageData {
		t.Errorf("came back to %s", b.ui.currentPage())
	}
}

// TestAnUpdateKeepsTheTitleOfAnItem: the item under the pen has a title of its own, and the text
// that is written goes into its body. A fold beside it stays closed.
func TestAnUpdateKeepsTheTitleOfAnItem(t *testing.T) {
	a := demoWindow(t)
	create := func(kind string, props map[string]any) domain.Ref {
		rec, err := a.store.Create(t.Context(), kind, "", props)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Ref()
	}
	list := create("checklist", map[string]any{"title": "L", "order": -100})
	item := create("checklist_item", map[string]any{"checklistId": list.ID, "title": "Own title", "body": "Text", "order": 1})
	parent := create("checklist_item", map[string]any{"checklistId": list.ID, "title": "Parent", "order": 2})
	create("checklist_item", map[string]any{"checklistId": list.ID, "parentId": parent.ID, "title": "Child", "order": 3})
	a.reloadCache()
	a.switchPage(pageChecklists)
	p, _ := a.hosted.page(pageChecklists)
	a.do(p, page.Show{Record: mustRecord(t, a, list)})
	a.do(p, page.Command{Name: "focus_items"})
	a.do(p, page.Command{Name: "fold:collapse", Arg: parent.ID})
	a.do(p, page.Select{Index: 0})
	press(a, "A")
	typeText(a, " more")
	if f, _ := a.factsOf(pageChecklists); f.Extra["editID"] != item.ID || f.Cursor.Size != 2 {
		t.Fatalf("not writing the item with the fold closed: %+v", f)
	}
	b := restarted(t, a)
	if f, _ := b.factsOf(pageChecklists); f.Extra["editID"] != item.ID || f.Cursor.Size != 2 {
		t.Fatalf("came back to %+v", f)
	}
	typeText(b, "!")
	press(b, "esc")
	if rec := mustRecord(t, b, item); rec.StringProp("title") != "Own title" || rec.StringProp("body") != "Text more!" {
		t.Errorf("the item is %q with %q", rec.StringProp("title"), rec.StringProp("body"))
	}
}

func mustRecord(t *testing.T, a *App, ref domain.Ref) domain.Record {
	t.Helper()
	rec, err := a.store.Get(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// TestADialogDoesNotComeBack: what its answer was for is gone. The page that shares its state
// with the picker does come back, before the picker opens.
func TestADialogDoesNotComeBack(t *testing.T) {
	a := demoWindow(t)
	root, other := t.TempDir(), t.TempDir()
	a.openHostedPage(pageFiles, page.Show{Record: domain.Record{Kind: "dir", Props: map[string]any{"path": root}}})
	a.switchPage(pageData)
	a.lookForFile(root)
	b := restarted(t, a)
	if b.ui.hasOverlay() {
		t.Fatalf("%s is open, and nobody waits for its answer", b.ui.currentOverlay())
	}
	b.lookForFile(other)
	press(b, "esc")
	b.switchPage(pageFiles)
	b.RenderFrame(io.Discard)
	p, _ := b.hosted.page(pageFiles)
	raw, _ := json.Marshal(p.(page.Keeper).Keep(newPageSnapshot(b)))
	if !strings.Contains(string(raw), `"dir":"`+other) {
		t.Errorf("the page went back to the folder of before: %s", raw)
	}
}
