package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func TestFeedFourColumnLayoutSideShellAndExtraPaneDots(t *testing.T) {
	cols := feed.ComputeRowCols(3, 10, 140, 8)
	if cols.Gutter.W != 6 {
		t.Fatalf("gutter width = %d, want 6", cols.Gutter.W)
	}
	if cols.Card.W != 56 {
		t.Fatalf("card width = %d, want 56 (40%% of 140)", cols.Card.W)
	}
	if cols.Shell.X <= cols.Card.X+cols.Card.W-1 || cols.Shell.W < 40 {
		t.Fatalf("side-shell column misplaced: card=%+v shell=%+v", cols.Card, cols.Shell)
	}
	if cols.Extra.X <= cols.Shell.X+cols.Shell.W-1 || cols.Extra.W < 8 {
		t.Fatalf("right extra-pane dots gap missing: shell=%+v extra=%+v", cols.Shell, cols.Extra)
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	tk, _ := st.Create(ctx, "task", "t-feed", map[string]any{"title": "Ship feed layout", "status": "in_progress"})
	doc, _ := st.Create(ctx, "document", "doc-spec", map[string]any{"title": "Feed Layout Spec"})
	agentPane, _ := st.Create(ctx, "pane", "pane-agent", map[string]any{
		"title": "Claude Worker", "harness": "claude", "runStatus": "running", "taskId": tk.ID,
	})
	_, _ = st.Create(ctx, "pane", "pane-sh2", map[string]any{
		"title": "Build Watcher", "harness": "shell", "runStatus": "running", "parentId": agentPane.ID, "taskId": tk.ID,
	})
	_, _ = st.Create(ctx, "pane", "pane-sh1", map[string]any{
		"title": "Test Shell", "harness": "shell", "runStatus": "idle", "parentId": agentPane.ID, "taskId": tk.ID,
	})
	_, _ = st.Create(ctx, "turn", "turn-1", map[string]any{
		"prompt":     "Line one\nLine two\nLine three\nLine four should truncate in summary",
		"summary":    "A summary that a card never shows",
		"response":   "Answer line one\nAnswer line two\nAnswer line three\nAnswer line four\nAnswer line five\nAnswer line six\nAnswer line seven hidden",
		"status":     "working",
		"harness":    "claude",
		"paneId":     agentPane.ID,
		"taskId":     tk.ID,
		"documentId": doc.ID,
		"unread":     true,
	})

	cat := catalog.NewDefault()
	m := &hubMux{recent: map[string][]string{}}
	m.add("pane-agent", "Claude Worker", tk.ID, "running")
	m.add("pane-sh1", "Test Shell", tk.ID, "idle")
	m.add("pane-sh2", "Build Watcher", tk.ID, "running")
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(180, 44)
	a.ui.inspectorOpen = false
	a.ui.page = pageFeed

	var sink bytes.Buffer
	a.RenderFrame(&sink)
	out := sink.String()

	// Gutter status code, 40% card badges/tags, primary side-shell, and extra side-pane dot count all appear!
	for _, want := range []string{"WRK", "1/2", "Ship feed layout", "Answer line one", "Answer line six", "#ai", "#turn", "Test Shell", "+1 pane"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Feed 4-column render missing %q", want)
		}
	}
	if strings.Contains(out, "A summary that a card never shows") {
		t.Fatal("a Feed card shows the summary")
	}
	if strings.Contains(out, "Answer line seven hidden") {
		t.Fatalf("View 1 answer must truncate to 6 lines, found line 7")
	}
}

func TestAutoTagsForRecords(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	paneRec, err := st.Create(ctx, "pane", "p-auto", map[string]any{"title": "Worker", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if !paneRec.HasTag("pane") || !paneRec.HasTag("ai") {
		t.Fatalf("pane must auto-tag #pane and #ai, got %v", paneRec.Tags())
	}

	turnRec, err := st.Create(ctx, "turn", "tr-auto", map[string]any{"prompt": "Hello", "status": "working"})
	if err != nil {
		t.Fatal(err)
	}
	if !turnRec.HasTag("turn") || !turnRec.HasTag("ai") {
		t.Fatalf("turn must auto-tag #turn and #ai, got %v", turnRec.Tags())
	}

	docRec, err := st.Create(ctx, "document", "doc-auto", map[string]any{"title": "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	if !docRec.HasTag("document") || docRec.HasTag("ai") {
		t.Fatalf("document must auto-tag #document only, got %v", docRec.Tags())
	}
}

func TestUniversalStarBindingAndThreeViewCycleModal(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	tk, _ := st.Create(ctx, "task", "t-star", map[string]any{"title": "Star Target", "status": "todo"})
	doc, _ := st.Create(ctx, "document", "doc-linked", map[string]any{"title": "Linked Architecture Doc"})

	cat := catalog.NewDefault()
	fm := &hubMux{}
	livePane := fm.add("pane-live-1", "Agent PTY", tk.ID, "running")
	_, _ = st.Create(ctx, "pane", livePane.ID, map[string]any{
		"title": livePane.Title, "harness": "claude", "runStatus": "running", "taskId": tk.ID,
	})
	trOld, _ := st.Create(ctx, "turn", "turn-old", map[string]any{
		"prompt": "Older question", "response": "Older answer", "status": "done", "paneId": livePane.ID, "taskId": tk.ID,
	})
	time.Sleep(5 * time.Millisecond)
	trNew, _ := st.Create(ctx, "turn", "turn-new", map[string]any{
		"prompt": "Newest question", "response": "Newest answer", "status": "working", "paneId": livePane.ID, "taskId": tk.ID, "documentId": doc.ID,
	})
	_ = trOld

	pipe := pipeline.NewEngine(st, fm, nil)
	disp := dispatch.New(st, cat, fm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: fm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 46)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// 1. Universal `*` toggles star on a Task (pageTasks)
	a.ui.page = pageTasks
	a.HandleKeyForTest(keymap.Key{Name: "*", Rune: '*'})
	reloadedTask, _ := st.Get(ctx, tk.Ref())
	if !reloadedTask.BoolProp("starred") {
		t.Fatalf("`*` on task must set starred=true")
	}

	// 2. Universal `*` toggles star on a Feed Turn (same binding everywhere!)
	a.ui.page = pageFeed
	a.HandleKeyForTest(keymap.Key{Name: "*", Rune: '*'})
	reloadedTurn, _ := st.Get(ctx, trNew.Ref())
	if !reloadedTurn.BoolProp("starred") {
		t.Fatalf("`*` on turn must set starred=true")
	}

	// 3. Collapsed card `f` cycles strictly 2 views (0 Summary -> 1 Turns -> 0 Summary, ZERO PTY preview!)
	_ = reloadedTurn
	if got := a.feedFacts().Extra["view"]; got != "0" {
		t.Fatalf("initial view = %q, want 0", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if got := a.feedFacts().Extra["view"]; got != "1" {
		t.Fatalf("after 1st f: view = %q, want 1 (Turns)", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if got := a.feedFacts().Extra["view"]; got != "0" {
		t.Fatalf("after 2nd f on collapsed card: view = %q, want 0 (Summary, no PTY preview)", got)
	}

	// 4. `space` opens 70% x 70% expanded card modal with ALL 3 views (Summary -> Turns -> PTY)
	box := a.cardModalBox(render.Rect{X: 0, Y: 1, W: 160, H: 44})
	if box.W != 112 || box.H != 30 {
		t.Fatalf("expanded card modal box = %dx%d, want 112x30 (70%%x70%% of 160x44)", box.W, box.H)
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayCard {
		t.Fatalf("space on Feed must open overlayCard, got %q", a.ui.overlay)
	}

	// Switch modal to View 2 (Turns) -> newest prompt appears before older prompt
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	sink.Reset()
	a.RenderFrame(&sink)
	modalOut := sink.String()
	newPos := strings.Index(modalOut, "Newest question")
	oldPos := strings.Index(modalOut, "Older question")
	if newPos < 0 || oldPos < 0 || newPos >= oldPos {
		t.Fatalf("View 2 turns must show newest turn at top: newPos=%d oldPos=%d", newPos, oldPos)
	}

	// Switch modal to View 3 (PTY) -> non-live by default; `i` attaches live PTY, `ctrl+a z` zooms without detaching, `ctrl+a d` detaches!
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if mf, _ := a.modalFacts(overlayCard); mf.Extra["view"] != "2" {
		t.Fatalf("modal 2nd f must reach View 3 PTY (2), got %q", mf.Extra["view"])
	}
	if a.ui.majorMode != "normal" {
		t.Fatalf("PTY view must be non-live by default, got %q", a.ui.majorMode)
	}
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if a.ui.majorMode != "terminal" || a.ui.activeTermPaneID != livePane.ID {
		t.Fatalf("`i` on expanded modal View 3 PTY must attach live mode: mode=%q pane=%q", a.ui.majorMode, a.ui.activeTermPaneID)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})
	if a.ui.majorMode != "terminal" || !a.cardModalZoomed() {
		t.Fatalf("ctrl+a z in live modal PTY must toggle zoom without detaching: mode=%q zoom=%v", a.ui.majorMode, a.cardModalZoomed())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})
	if a.ui.majorMode != "terminal" || a.cardModalZoomed() {
		t.Fatalf("second ctrl+a z must unzoom without detaching: mode=%q zoom=%v", a.ui.majorMode, a.cardModalZoomed())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	if a.ui.majorMode != "normal" {
		t.Fatalf("ctrl+a d must detach back to normal mode, got %q", a.ui.majorMode)
	}
	// 3rd f wraps modal back to Summary (0)
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if mf, _ := a.modalFacts(overlayCard); mf.Extra["view"] != "0" {
		t.Fatalf("modal 3rd f must wrap back to Summary (0), got %q", mf.Extra["view"])
	}

	// Pressing `.` focuses a dot inside the modal and `enter` opens that dot's standard page!
	a.HandleKeyForTest(keymap.Key{Name: ".", Rune: '.'})
	if !a.dots.HasFocus() {
		t.Fatalf("`.` inside card modal must focus linked dot")
	}
	// Step until we reach the linked document dot (or verify first dot opens cleanly)
	for i := 0; i < a.dots.Count(); i++ {
		if d, ok := a.dots.Focused(); ok && d.Ref == doc.Ref() {
			break
		}
		a.HandleKeyForTest(keymap.Key{Name: ".", Rune: '.'})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayNone || a.ui.page != pageShow || a.showRef() != doc.Ref() {
		t.Fatalf("enter on focused doc dot in modal must open Show page for %s: overlay=%q page=%q showRef=%s",
			doc.Ref(), a.ui.overlay, a.ui.page, a.showRef())
	}
}

func TestMinorPaneAttachNonLiveDefaultAndSpawnParentId(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.AgentsSimplifyTabsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}

	cat := catalog.NewDefault()
	fm := &hubMux{}
	p := fm.add("pane-parent-1", "Parent Agent", "", "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "running"})

	pipe := pipeline.NewEngine(st, fm, nil)
	disp := dispatch.New(st, cat, fm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: fm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	a.ui.page = pageAgents
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Non-live by default; enter, i, and a all attach live PTY uniformly via minor.pane!
	for _, key := range []keymap.Key{{Name: "enter"}, {Name: "i", Rune: 'i'}, {Name: "a", Rune: 'a'}} {
		if a.ui.majorMode != "normal" {
			t.Fatalf("pane must start non-live before %q, got %q", key.Name, a.ui.majorMode)
		}
		a.HandleKeyForTest(key)
		if a.ui.majorMode != "terminal" {
			t.Fatalf("%q on minor.pane must enter live terminal mode, got %q", key.Name, a.ui.majorMode)
		}
		a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
		a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
		if a.ui.majorMode != "normal" {
			t.Fatalf("ctrl+a d must detach back to normal mode after %q", key.Name)
		}
	}

	// Spawning a new pane while focused on pane-parent-1 opens the prompt launch picker
	// without a preset parentId; opting out via ui.prompt_launch_picker=false
	// opens the raw pane.spawn form without one as well.
	a.HandleKeyForTest(keymap.Key{Name: "s", Rune: 's'})
	if lp, ok := a.over.activeLaunchPage(); a.ui.overlay != overlayForm || !ok || lp == nil {
		t.Fatalf("`s` on Agents must open prompt launch modal, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.prompt_launch_picker"}, "value", false)
	a.reloadCache()
	a.HandleKeyForTest(keymap.Key{Name: "s", Rune: 's'})
	fp, ok := formPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("`s` on Agents with opt-out must open pane.spawn form, got overlay=%q", a.ui.overlay)
	}
	gotParent := ""
	for _, f := range fp.Fields() {
		if f.Name == "parentId" {
			gotParent = domain.FormatValue(f.Value)
		}
	}
	if gotParent != "" {
		t.Fatalf("pane.spawn form parentId = %q, want empty (manual spawn should not attach as child stage)", gotParent)
	}
}
