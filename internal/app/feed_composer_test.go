package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func newFeedTestRig(t testing.TB) (*App, *store.Store, *hubMux) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	m := &hubMux{recent: map[string][]string{}}
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	return a, st, m
}

func feedTurns(a *App) []domain.Record {
	f := a.feedFacts()
	saved := f.Cursor.At
	out := make([]domain.Record, 0, f.Cursor.Size)
	for i := range f.Cursor.Size {
		a.tell(pageFeed, page.Select{Index: i})
		out = append(out, a.feedFacts().Focused)
	}
	a.tell(pageFeed, page.Select{Index: saved})
	return out
}

func typeText(a *App, s string) {
	for _, r := range s {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
}

func TestFeedSubmitResetsTargetAndTaskAndReplyIsOneTurnOnly(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	_, _ = st.Create(ctx, "task", "task-alpha", map[string]any{"title": "Alpha task", "status": "todo", "level": 1, "order": 10})
	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()

	// Empty Feed supports K (pick task), t (pick target), and m (pick profile).
	a.HandleKeyForTest(keymap.Key{Name: "K", Rune: 'K'})
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() {
		t.Fatalf("expected K on empty Feed to open task picker, got overlay=%s", a.ui.overlay)
	}
	items := pickerItems(a)
	if len(items) == 0 || items[0].ID != "" || !strings.Contains(strings.ToLower(items[0].Label), "none") {
		t.Fatalf("expected None option first in Feed task picker, got %+v", items)
	}
	// Pick Alpha task.
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeText(a, "alpha")
	pickFocused(a)
	if a.composer.Task() != "task-alpha" {
		t.Fatalf("expected composer task=task-alpha, got %q", a.composer.Task())
	}

	// Re-open picker and explicitly pick "None" to clear task.
	a.HandleKeyForTest(keymap.Key{Name: "K", Rune: 'K'})
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeText(a, "none")
	pickFocused(a)
	if a.composer.Task() != "" {
		t.Fatalf("expected choosing None to clear composer task, got %q", a.composer.Task())
	}

	// Re-pick Alpha task, submit a prompt -> spawns a new pane, AND resets BOTH target and task!
	a.HandleKeyForTest(keymap.Key{Name: "K", Rune: 'K'})
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeText(a, "alpha")
	pickFocused(a)
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeText(a, "first prompt")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	if len(m.spawned) != 1 || m.spawned[0].TaskID != "task-alpha" {
		t.Fatalf("expected 1 spawned pane anchored to task-alpha, got %+v", m.spawned)
	}
	if a.composer.Target() != "" {
		t.Fatalf("after submitting prompt, target must reset to New pane (empty), got %q", a.composer.Target())
	}
	if a.composer.Task() != "" {
		t.Fatalf("after submitting prompt, task must reset to none (empty), got %q", a.composer.Task())
	}

	// Submitting a second prompt without replying MUST spawn a second new pane (not reuse pane 1) with no task.
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeText(a, "second prompt")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 || len(m.sent) != 0 {
		t.Fatalf("expected second prompt to spawn fresh pane, spawned=%d sent=%v", len(m.spawned), m.sent)
	}
	if m.spawned[1].TaskID != "" {
		t.Fatalf("expected second prompt to have no task after reset, got %q", m.spawned[1].TaskID)
	}

	// Press `r` (reply) on the focused turn -> opens the reply box for that turn, in INSERT mode,
	// and leaves the composer's own target alone.
	a.refreshCacheIfNeeded()
	rec, ok := a.focusedRecord()
	if !ok || rec.Kind != "turn" {
		t.Fatalf("expected focused turn on Feed, got ok=%v rec=%+v", ok, rec)
	}
	wantPane := rec.StringProp("paneId")
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if !a.reply.Under(rec.Ref()) || !a.replyFocused() || a.ui.majorMode != "insert" || a.composer.Target() != "" {
		t.Fatalf("reply `r` must open the box under %s in insert mode, got focused=%v mode=%s tgt=%q", rec.ID, a.replyFocused(), a.ui.majorMode, a.composer.Target())
	}

	// Send the reply -> goes to wantPane; target and task stay none for the next prompt!
	typeText(a, "follow-up reply")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.sent) != 1 || m.sent[0] != wantPane+"|follow-up reply" {
		t.Fatalf("expected reply sent to %s, got sent=%v", wantPane, m.sent)
	}
	if a.composer.Target() != "" || a.composer.Task() != "" {
		t.Fatalf("reply must be 1 turn only (reset target & task after send), got tgt=%q task=%q", a.composer.Target(), a.composer.Task())
	}

	// Next prompt after reply spawns a new pane again!
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeText(a, "fresh after reply")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 3 {
		t.Fatalf("expected prompt after reply to spawn new pane (#3), got %d spawned", len(m.spawned))
	}

	// Pressing `r` inside the expanded card opens the box in the card.
	a.refreshCacheIfNeeded()
	rec, _ = a.focusedRecord()
	a.openCardModal(rec)
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if a.ui.overlay != overlayCard || !a.reply.Under(rec.Ref()) || !a.replyFocused() || a.ui.majorMode != "insert" {
		t.Fatalf("card `r` failed: overlay=%s focused=%v mode=%s", a.ui.overlay, a.replyFocused(), a.ui.majorMode)
	}
	if to, fresh := a.replyRecipient(rec.Ref()); fresh || to != a.paneTitleByID(rec.StringProp("paneId")) {
		t.Fatalf("reply goes to %q (new pane: %v), want the turn's live pane", to, fresh)
	}

	// Esc closes the box first, then the card.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.replyFocused() || a.ui.overlay != overlayCard {
		t.Fatalf("esc must close only the box, got focused=%v overlay=%s", a.replyFocused(), a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// Pressing `r` on a turn whose pane has exited falls back cleanly to New pane.
	for i := range m.panes {
		m.panes[i].Alive = false
		m.panes[i].Status = "exited"
	}
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if to, fresh := a.replyRecipient(rec.Ref()); !fresh || to != "New pane, original exited" || a.ui.majorMode != "insert" {
		t.Fatalf("reply to exited pane must fall back to New pane in insert mode, got to=%q mode=%s", to, a.ui.majorMode)
	}
	typeText(a, "carry on")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: "enter"}) // confirm Launch modal for exited-pane reply
	if len(m.spawned) != 4 {
		t.Fatalf("reply to exited pane must spawn a new one (#4), got %d spawned", len(m.spawned))
	}
}

func TestReplyOnTasksPageThreadOpensBoxWithoutJumpingToFeed(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	tk, err := st.Create(ctx, "task", "task-thread-reply", map[string]any{
		"title":  "Tasks Thread Reply",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	m.add("pane-live-1", "Builder Pane", tk.ID, "idle")
	_, err = st.Create(ctx, "turn", "turn-thread-1", map[string]any{
		"role":     "user",
		"status":   "answered",
		"harness":  "claude",
		"prompt":   "Implement thread reply",
		"response": "Ready for feedback",
		"paneId":   "pane-live-1",
		"taskId":   tk.ID,
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	a.SetSize(140, 42)
	a.ui.inspectorOpen = false
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.tell(pageTasks, tasks.FocusHub(4)) // Thread tab
	a.refreshCacheIfNeeded()

	rec, ok := a.focusedRecord()
	if !ok || rec.Kind != "turn" || rec.ID != "turn-thread-1" {
		t.Fatalf("expected focused turn on Tasks Thread tab, got ok=%v rec=%+v", ok, rec)
	}

	// Press `r` on the thread turn -> MUST stay on Tasks page and open the reply box!
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if a.ui.page != pageTasks {
		t.Fatalf("replying `r` on Tasks thread jumped to %q instead of staying on %q", a.ui.page, pageTasks)
	}
	if a.ui.overlay != overlayNone || !a.reply.Under(rec.Ref()) || !a.replyFocused() || a.ui.majorMode != "insert" {
		t.Fatalf("expected reply box open under the thread in insert mode, got overlay=%q focused=%v mode=%s", a.ui.overlay, a.replyFocused(), a.ui.majorMode)
	}
	a.reply.Tick(time.Now().Add(time.Second))
	a.RenderFrame(&bytes.Buffer{})
	if !strings.Contains(screenText(a), "REPLY  to ▸ Builder Pane") {
		t.Fatalf("expected the reply box to name the target pane:\n%s", screenText(a))
	}

	// Type reply and submit with Enter -> sends to pane-live-1, records reply turn, stays on Tasks page!
	typeText(a, "Looks great, ship it")
	m.sendErr = errors.New("pane is gone")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !a.replyFocused() || a.reply.Text() != "Looks great, ship it" {
		t.Fatalf("a failed send must keep the box and its text, got focused=%v text=%q", a.replyFocused(), a.reply.Text())
	}
	m.sendErr = nil
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	if a.ui.page != pageTasks {
		t.Fatalf("submitting reply left Tasks page (now on %q)", a.ui.page)
	}
	if a.reply.Editing() || a.ui.majorMode != "normal" {
		t.Fatalf("expected reply box closed after submit, got editing=%v mode=%s", a.reply.Editing(), a.ui.majorMode)
	}
	if len(m.sent) != 1 || m.sent[0] != "pane-live-1|Looks great, ship it" {
		t.Fatalf("expected reply delivered to pane-live-1, got sent=%v", m.sent)
	}
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"taskId": tk.ID}})
	if err != nil || len(turns) != 2 {
		t.Fatalf("expected 2 turns on task after reply, got len=%d err=%v", len(turns), err)
	}
}

func TestTaskDispatchHonorsGlobalDefaultHarness(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	// Configure global default harness to Oh My Pi (`omp`).
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}, "value", "omp"); err != nil {
		t.Fatalf("set agent.default_harness: %v", err)
	}
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// 1. Create a task via outliner (`o`) -> must NOT hardcode "claude"; pressing `a` dispatches `omp`!
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	typeText(a, "Outliner task")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	rec, ok := a.focusedRecord()
	if !ok || rec.Kind != "task" {
		t.Fatalf("expected focused task after outliner create, got ok=%v rec=%+v", ok, rec)
	}
	if h := rec.StringProp("harness"); h != "" {
		t.Fatalf("expected outliner task harness unset so it inherits global default, got %q", h)
	}
	a.HandleKeyForTest(keymap.Key{Name: "a", Rune: 'a'})
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected `a` on task to open prompt launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 || m.spawned[0].Harness != "omp" {
		t.Fatalf("expected task.dispatch_agent to spawn global harness omp, got %+v", m.spawned)
	}

	// 2. Create a task via `n` createForm -> must NOT pre-fill "claude"; dispatching uses `omp`!
	a.ui.page = pageTasks
	a.HandleKeyForTest(keymap.Key{Name: "n", Rune: 'n'})
	fp, ok := formPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected create form on n, got overlay=%s", a.ui.overlay)
	}
	for _, f := range fp.Fields() {
		if f.Name == "harness" && domain.FormatValue(f.Value) != "" {
			t.Fatalf("expected new task form harness field unset, got %q", domain.FormatValue(f.Value))
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 3. Changing global default harness later immediately applies to tasks created without explicit override.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}, "value", "codex"); err != nil {
		t.Fatalf("set agent.default_harness=codex: %v", err)
	}
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "a", Rune: 'a'})
	// Task already has an active pane from step 1 -> select "Spawn new agent & coordinate", then confirm launch modal.
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 || m.spawned[1].Harness != "codex" {
		t.Fatalf("expected updated global harness codex on dispatch, got %+v", m.spawned)
	}

	// 4. Explicit per-task harness override still wins when set intentionally.
	if _, err := st.SetProperty(ctx, rec.Ref(), "harness", "antigravity"); err != nil {
		t.Fatalf("set task harness override: %v", err)
	}
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "a", Rune: 'a'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 3 || m.spawned[2].Harness != "antigravity" {
		t.Fatalf("expected explicit task harness override antigravity, got %+v", m.spawned)
	}
}

func TestSeedDefaultsClearsLegacyTaskHarnessDefault(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed 1: %v", err)
	}
	// Simulate an existing DB from an older version where noun:task had default:"claude".
	rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatalf("get noun:task: %v", err)
	}
	rawProps := rec.Props["properties"].([]any)
	for _, item := range rawProps {
		if m, ok := item.(map[string]any); ok && m["name"] == "harness" {
			m["default"] = "claude"
		}
	}
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{"properties": rawProps}); err != nil {
		t.Fatalf("patch legacy default: %v", err)
	}

	// Re-running SeedDefaults on startup must clear the legacy hardcoded default.
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed 2: %v", err)
	}
	upgraded, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatalf("get upgraded noun:task: %v", err)
	}
	sc := upgraded.NounSchema()
	hSpec, ok := sc.PropertySpec("harness")
	if !ok {
		t.Fatal("missing harness property on noun:task")
	}
	if domain.FormatValue(hSpec.Default) != "" {
		t.Fatalf("expected legacy default claude cleared from noun:task.harness, got %q", domain.FormatValue(hSpec.Default))
	}
}

func TestFeedSortedByPanesMostRecentTurnCreatedAt(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// Pane A: turn-a1 at t1
	_, _ = st.Create(ctx, "pane", "pane-a", map[string]any{"title": "Pane A", "harness": "omp"})
	_, _ = st.Create(ctx, "pane", "pane-b", map[string]any{"title": "Pane B", "harness": "omp"})
	_, _ = st.Create(ctx, "turn", "turn-a1", map[string]any{"prompt": "A1", "paneId": "pane-a", "status": "done"})
	time.Sleep(3 * time.Millisecond)

	// Pane B: turn-b1 at t2
	_, _ = st.Create(ctx, "turn", "turn-b1", map[string]any{"prompt": "B1", "paneId": "pane-b", "status": "working"})
	time.Sleep(3 * time.Millisecond)

	// Standalone turn (no pane) at t3
	_, _ = st.Create(ctx, "turn", "turn-solo", map[string]any{"prompt": "Solo", "status": "done"})
	time.Sleep(3 * time.Millisecond)

	// Pane A gets a newer turn-a2 at t4 -> Pane A's most recent CreatedAt is t4 (newest overall).
	_, _ = st.Create(ctx, "turn", "turn-a2", map[string]any{"prompt": "A2", "paneId": "pane-a", "status": "working"})
	time.Sleep(3 * time.Millisecond)

	// Mutating turn-b1 (simulating PTY output streaming or starring -> newer UpdatedAt) MUST NOT reorder Feed!
	_, _ = st.Patch(ctx, domain.Ref{Kind: "turn", ID: "turn-b1"}, map[string]any{"response": "streamed output", "starred": true})
	// Mutating turn-a1 (older turn in Pane A) MUST NOT jump ahead of turn-a2 in Feed or in View 2 turns!
	_, _ = st.Patch(ctx, domain.Ref{Kind: "turn", ID: "turn-a1"}, map[string]any{"starred": true})

	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()

	got := feedTurns(a)
	gotIDs := make([]string, len(got))
	for i, tr := range got {
		gotIDs[i] = tr.ID
	}
	// Expected: strictly 1 card per pane (showing each pane's newest turn) + standalone turn:
	// Pane A (latest=t4: turn-a2) > turn-solo (t3) > Pane B (latest=t2: turn-b1)
	wantIDs := []string{"turn-a2", "turn-solo", "turn-b1"}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("filteredTurns order = %v, want %v", gotIDs, wantIDs)
	}

	// Pressing `h` on Pane A's card pages to older turn-a1 (still 1 card for Pane A!); `l` pages back to turn-a2!
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	got = feedTurns(a)
	if len(got) != 3 || got[0].ID != "turn-a1" || got[1].ID != "turn-solo" || got[2].ID != "turn-b1" {
		t.Fatalf("after h paging on Pane A, got %+v, want [turn-a1, turn-solo, turn-b1]", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	got = feedTurns(a)
	if len(got) != 3 || got[0].ID != "turn-a2" {
		t.Fatalf("after l paging on Pane A, got %+v, want turn-a2 first", got)
	}

	// View 2 (turns view) for Pane A must also keep turn-a2 before turn-a1 despite turn-a1's newer UpdatedAt.
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	view2 := sink.String()
	if p2, p1 := strings.Index(view2, "A2"), strings.Index(view2, "A1"); p2 < 0 || p1 < 0 || p2 >= p1 {
		t.Fatalf("View 2 turns order: A2 at %d, A1 at %d, want A2 before A1", p2, p1)
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})

	// Even when filtering to Starred only (hiding turn-a2), Pane A's turn-a1 still sorts by Pane A's most recent turn CreatedAt (t4 > t2)!
	a.tell(pageFeed, feed.Filter("starred"))
	starred := feedTurns(a)
	if len(starred) != 2 || starred[0].ID != "turn-a1" || starred[1].ID != "turn-b1" {
		t.Fatalf("starred filteredTurns order = %+v, want [turn-a1 (pane-a t4), turn-b1 (pane-b t2)]", starred)
	}
	a.tell(pageFeed, feed.Filter("starred"))

	// Now Pane B gets a brand-new turn-b2 at t5 -> Pane B jumps to top (still 1 card per pane)!
	time.Sleep(3 * time.Millisecond)
	_, _ = st.Create(ctx, "turn", "turn-b2", map[string]any{"prompt": "B2", "paneId": "pane-b", "status": "working"})
	a.refreshCacheIfNeeded()
	got = feedTurns(a)
	gotIDs = make([]string, len(got))
	for i, tr := range got {
		gotIDs[i] = tr.ID
	}
	wantAfter := []string{"turn-b2", "turn-a2", "turn-solo"}
	if strings.Join(gotIDs, ",") != strings.Join(wantAfter, ",") {
		t.Fatalf("filteredTurns after new turn-b2 = %v, want %v", gotIDs, wantAfter)
	}
}
