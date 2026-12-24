package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/vt"
)

type resizeCall struct {
	paneID string
	cols   int
	rows   int
}

type trackingMux struct {
	hubMux
	resizes []resizeCall
	snaps   map[string]*vt.Terminal
}

func (m *trackingMux) Resize(id string, cols, rows int) error {
	m.resizes = append(m.resizes, resizeCall{paneID: id, cols: cols, rows: rows})
	if m.snaps != nil {
		if tm, ok := m.snaps[id]; ok {
			tm.Resize(cols, rows)
		}
	}
	return nil
}

func (m *trackingMux) SnapshotCells(id string, dst []vt.Cell) (vt.Snapshot, error) {
	if m.snaps != nil {
		if tm, ok := m.snaps[id]; ok {
			return tm.Snapshot(dst), nil
		}
	}
	return vt.New(40, 10).Snapshot(dst), nil
}

func (m *trackingMux) addTerm(id, title, taskID, status, content string) mux.PaneInfo {
	p := m.hubMux.add(id, title, taskID, status)
	if m.snaps == nil {
		m.snaps = map[string]*vt.Terminal{}
	}
	tm := vt.New(80, 20)
	_, _ = tm.Write([]byte(content))
	m.snaps[id] = tm
	return p
}

func screenRowText(s *render.Screen, y int) string {
	w, _ := s.Size()
	var b strings.Builder
	for x := 0; x < w; x++ {
		c := s.CellAt(x, y)
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return b.String()
}

func TestExpandedCardModalFlipsIndependentlyAndSingleSizeOwnerWithVisibleLockedOverlay(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	tm := &trackingMux{}
	tm.recent = map[string][]string{}
	p1 := tm.addTerm("pane-main", "Primary Agent", "", "running", "PRIMARY TERMINAL OUTPUT LINE 1\r\nPRIMARY LINE 2\r\n")
	sh := tm.addTerm("pane-sh", "Side Shell", "", "idle", "SIDE SHELL OUTPUT\r\n")
	_, _ = st.Create(ctx, "pane", p1.ID, map[string]any{"title": p1.Title, "harness": "claude", "runStatus": "running"})
	_, _ = st.Create(ctx, "pane", sh.ID, map[string]any{"title": sh.Title, "harness": "shell", "runStatus": "idle", "parentId": p1.ID})
	tr, _ := st.Create(ctx, "turn", "turn-main", map[string]any{
		"prompt": "Check viewport ownership", "response": "Checking", "status": "working", "paneId": p1.ID,
	})

	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, tm, nil)
	disp := dispatch.New(st, cat, tm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: tm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 44)
	a.ui.inspectorOpen = false
	a.ui.page = pageFeed

	// 1. Inline card starts at View 1 (Summary); open expanded modal -> flip inside modal must NOT affect inline card!
	_ = tr
	modalView := func() string { mf, _ := a.modalFacts(overlayCard); return mf.Extra["view"] }
	inlineView := func() string { return a.feedFacts().Extra["view"] }
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayCard || modalView() != "0" {
		t.Fatalf("modal should open at inline card view (Summary), got overlay=%q view=%q", a.ui.overlay, modalView())
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if modalView() != "1" {
		t.Fatalf("modal flip -> Turns (1), got %q", modalView())
	}
	if got := inlineView(); got != "0" {
		t.Fatalf("inline tiny card must NOT cycle when flipping expanded modal: inline=%q want=0", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if modalView() != "2" || inlineView() != "0" {
		t.Fatalf("modal flip -> PTY (2) must keep inline card at Summary (0): modal=%q inline=%q", modalView(), inlineView())
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected modal closed, got %q", a.ui.overlay)
	}

	// 2. Collapsed Feed card NEVER renders a PTY preview (neither primary card nor side-shell);
	// flipping collapsed card wraps 0 -> 1 -> 0 with ZERO Resize calls!
	tm.resizes = nil
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'}) // 1 Turns
	if inlineView() != "1" {
		t.Fatalf("collapsed card 1st f must be Turns (1), got %q", inlineView())
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if len(tm.resizes) != 0 {
		t.Fatalf("collapsed Feed card must NEVER render PTY previews or call Resize, got %+v", tm.resizes)
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'}) // wraps back to 0 Summary!
	if inlineView() != "0" {
		t.Fatalf("collapsed card 2nd f must wrap back to Summary (0), got %q", inlineView())
	}

	// 3. On Agents page (live pane viewport in background) + expanded pane modal in PTY view (foreground):
	// BOTH viewports are on screen for pane-main, yet strictly ONE Resize per paneID occurs (owned by modal)
	// and the background viewport renders a visible-only locked overlay!
	a.ui.page = pageAgents
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'}) // 1 Turns
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'}) // 2 PTY
	if a.ui.overlay != overlayCard || modalView() != "2" {
		t.Fatalf("expected expanded modal in PTY view, got overlay=%q view=%q", a.ui.overlay, modalView())
	}

	// Render one frame and inspect Resize calls: STRICTLY ONE resize per paneID (from modal)!
	tm.resizes = nil
	sink.Reset()
	a.RenderFrame(&sink)

	var mainResizes, shResizes []resizeCall
	for _, rc := range tm.resizes {
		switch rc.paneID {
		case p1.ID:
			mainResizes = append(mainResizes, rc)
		case sh.ID:
			shResizes = append(shResizes, rc)
		}
	}
	if len(mainResizes) != 1 {
		t.Fatalf("expected strictly 1 Resize for %s per frame (no size fighting!), got %d: %+v", p1.ID, len(mainResizes), mainResizes)
	}
	if len(shResizes) != 1 {
		t.Fatalf("expected strictly 1 Resize for side-shell %s per frame, got %d: %+v", sh.ID, len(shResizes), shResizes)
	}
	modalBox := a.cardModalBox(render.Rect{X: 0, Y: 1, W: 160, H: 42})
	if mainResizes[0].rows < 15 {
		t.Fatalf("modal must own pane-main size: got %dx%d (modal box=%+v)", mainResizes[0].cols, mainResizes[0].rows, modalBox)
	}

	// Verify the locked overlay appears ONLY outside the modal box (on the visible strip of the background pane)
	// and NEVER corrupts cells inside modalBox!
	foundLockedOutside := false
	for y := 1; y < 43; y++ {
		for x := 0; x < 160; x++ {
			insideModal := x >= modalBox.X && x < modalBox.X+modalBox.W && y >= modalBox.Y && y < modalBox.Y+modalBox.H
			ch := a.screen.CellAt(x, y).Rune
			if !insideModal && (ch == '░' || ch == '⊘') {
				foundLockedOutside = true
			}
			if insideModal && ch == '░' {
				t.Fatalf("locked overlay leaked inside modal box at (%d,%d)! modalBox=%+v", x, y, modalBox)
			}
		}
	}
	if !foundLockedOutside {
		t.Fatalf("expected visible locked overlay (░/⊘) on the visible unoccluded portion of background pane")
	}

	// 4. Attach live PTY inside modal (`i`) -> STILL strictly 1 resize per paneID, and modal stays live!
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if a.ui.majorMode != "terminal" || a.ui.activeTermPaneID != p1.ID {
		t.Fatalf("expected live terminal attach in modal, mode=%q pane=%q", a.ui.majorMode, a.ui.activeTermPaneID)
	}
	tm.resizes = nil
	sink.Reset()
	a.RenderFrame(&sink)
	liveMainCount := 0
	for _, rc := range tm.resizes {
		if rc.paneID == p1.ID {
			liveMainCount++
		}
	}
	if liveMainCount != 1 {
		t.Fatalf("live PTY in modal must produce strictly 1 Resize for %s, got %d", p1.ID, liveMainCount)
	}

	// Detach and flip modal away from PTY -> wraps to Summary!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if modalView() != "0" || inlineView() != "0" {
		t.Fatalf("flipping modal from PTY->Summary must leave inline card at Summary: modal=%q inline=%q", modalView(), inlineView())
	}
}

func TestModalThreeModeFilteringFuzzySubstringRegex(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	_, _ = st.Create(ctx, "task", "t-1", map[string]any{"title": "Alpha Outliner", "status": "todo"})
	_, _ = st.Create(ctx, "task", "t-2", map[string]any{"title": "Beta Compiler", "status": "todo"})
	_, _ = st.Create(ctx, "task", "t-3", map[string]any{"title": "Gamma 42", "status": "todo"})
	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()

	// Open Task Picker modal (`K`) -> starts in FUZZY mode
	a.HandleKeyForTest(keymap.Key{Name: "K", Rune: 'K'})
	if a.ui.overlay != overlayPicker || a.activeModalFilterMode() != filterModeFuzzy {
		t.Fatalf("expected picker in fuzzy mode, overlay=%q mode=%q", a.ui.overlay, a.activeModalFilterMode())
	}

	// Fuzzy query "aou" matches "Alpha Outliner" as subsequence
	typeText(a, "aou")
	if items := a.filteredPickerItems(); len(items) == 0 || !strings.Contains(items[0].Label, "Alpha Outliner") {
		t.Fatalf("fuzzy mode must match 'aou' -> Alpha Outliner, got %+v", items)
	}
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "FUZZY") {
		t.Fatalf("modal filter bar must display FUZZY badge")
	}

	// Press ctrl+r -> switches to SUBSTRING mode! "aou" must NO LONGER match!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"})
	if a.activeModalFilterMode() != filterModeSubstring {
		t.Fatalf("first ctrl+r must switch to substring mode, got %q", a.activeModalFilterMode())
	}
	if items := a.filteredPickerItems(); len(items) != 0 {
		t.Fatalf("substring mode must NOT fuzzy-match 'aou', got %+v", items)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	typeText(a, "outlin")
	if items := a.filteredPickerItems(); len(items) != 1 || !strings.Contains(items[0].Label, "Alpha Outliner") {
		t.Fatalf("substring mode must match literal 'outlin', got %+v", items)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "SUBSTR") {
		t.Fatalf("modal filter bar must display SUBSTR badge")
	}

	// Press ctrl+r -> switches to REGEX mode!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"})
	if a.activeModalFilterMode() != filterModeRegex {
		t.Fatalf("second ctrl+r must switch to regex mode, got %q", a.activeModalFilterMode())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	typeText(a, "gamma\\s+\\d+")
	if items := a.filteredPickerItems(); len(items) != 1 || !strings.Contains(items[0].Label, "Gamma 42") {
		t.Fatalf("regex mode must match 'gamma\\s+\\d+' -> Gamma 42, got %+v", items)
	}
	// Invalid regex must not panic, returns 0 hits, and renders REGEX! badge
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	typeText(a, "[unclosed")
	if items := a.filteredPickerItems(); len(items) != 0 {
		t.Fatalf("invalid regex must return 0 matches, got %+v", items)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "REGEX!") {
		t.Fatalf("invalid regex must display REGEX! indicator")
	}

	// Press ctrl+r again -> wraps back to FUZZY
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"})
	if a.activeModalFilterMode() != filterModeFuzzy {
		t.Fatalf("third ctrl+r must wrap back to fuzzy, got %q", a.activeModalFilterMode())
	}
	// Also test `m` in modal NORMAL mode cycles filter mode
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "m", Rune: 'm'})
	if a.activeModalFilterMode() != filterModeSubstring {
		t.Fatalf("`m` in modal NORMAL mode must cycle to substring, got %q", a.activeModalFilterMode())
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// Verify Command Palette (`:`) also honors regex mode!
	a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"}) // substring -> regex
	a.ui.overlayBuf.Set("^ui\\.quit$")
	items := a.overlayActionsList(a.currentFacts())
	if len(items) != 1 || items[0].ID != "ui.quit" {
		t.Fatalf("palette regex '^ui\\.quit$' expected [ui.quit], got %+v", items)
	}
}

func TestTopBarFrameRateIsLeftmostInRightColumnWithoutShiftingBadges(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	a.SetSize(160, 42)
	a.ui.activeTagFilter = "urgent"

	var sink bytes.Buffer
	a.ui.lastFrameUs = 400 // "0.4ms" (5 chars)
	a.drawTopBar(160, a.ui.cache.palette, a.currentFacts())
	rowShort := screenRowText(a.screen, 0)

	a.ui.lastFrameUs = 123400 // "123.4ms" (7 chars)
	a.drawTopBar(160, a.ui.cache.palette, a.currentFacts())
	rowLong := screenRowText(a.screen, 0)

	msShort := strings.Index(rowShort, "0.4ms")
	tagShort := strings.Index(rowShort, "#urgent")
	modeShort := strings.Index(rowShort, "NORMAL")

	msLong := strings.Index(rowLong, "123.4ms")
	tagLong := strings.Index(rowLong, "#urgent")
	modeLong := strings.Index(rowLong, "NORMAL")

	if msShort < 0 || tagShort < 0 || modeShort < 0 || msLong < 0 {
		t.Fatalf("missing top bar elements:\nshort=%q\nlong=%q", rowShort, rowLong)
	}
	if !(msShort < tagShort && tagShort < modeShort) {
		t.Fatalf("ms telemetry must be leftmost in right column: ms=%d tag=%d mode=%d\nrow=%q", msShort, tagShort, modeShort, rowShort)
	}
	if tagShort != tagLong || modeShort != modeLong {
		t.Fatalf("changing ms width must NEVER shift right-column badges: tag %d->%d, mode %d->%d\nshort=%q\nlong=%q",
			tagShort, tagLong, modeShort, modeLong, rowShort, rowLong)
	}
	_ = sink
}

func TestFeedShowsPaneLogicalStatusAndWriteOnceDebouncedSummary(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	a.SetSize(160, 44)
	a.ui.inspectorOpen = false
	a.ui.page = pageFeed

	// Verify default summary debounce setting is 30 seconds!
	if got := a.summaryDebounceDuration(); got != 30*time.Second {
		t.Fatalf("default summary debounce = %v, want 30s", got)
	}

	p := m.add("pane-s1", "Summary Worker", "", "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "running"})
	tr1, _ := st.Create(ctx, "turn", "tr-s1", map[string]any{
		"prompt": "Fix build", "response": "Build is green", "status": "done", "paneId": p.ID,
	})
	a.refreshCacheIfNeeded()

	// 1. Even though turn tr-s1 status is "done", the live pane is "running" -> Feed card MUST display pane status WRK!
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "WRK") {
		t.Fatalf("Feed card must reflect live pane status (WRK), got:\n%s", sink.String())
	}

	// Switch live pane to "idle" -> Feed card MUST display IDL!
	m.panes[0].Status = "idle"
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "IDL") {
		t.Fatalf("Feed card must reflect live pane idle status (IDL)")
	}

	// 2. Write-once + status-stability debounced summary lifecycle
	a.summarizer.setDelayOverride(40 * time.Millisecond)
	defer a.summarizer.stop()

	// Status = running -> no summary
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "running", Alive: true}, "working...")
	time.Sleep(60 * time.Millisecond)
	cur, _ := st.Get(ctx, tr1.Ref())
	if cur.StringProp("summary") != "" {
		t.Fatalf("must not auto-summarize while pane is running, got %q", cur.StringProp("summary"))
	}

	// Status becomes idle, then flaps back to running before 40ms debounce elapses -> cancelled!
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "idle", Alive: true}, "step 1 done")
	time.Sleep(15 * time.Millisecond)
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "running", Alive: true}, "step 2 running")
	time.Sleep(60 * time.Millisecond)
	cur, _ = st.Get(ctx, tr1.Ref())
	if cur.StringProp("summary") != "" {
		t.Fatalf("status flap during debounce window must cancel auto-summary, got %q", cur.StringProp("summary"))
	}

	// Status transitions to idle and stays unchanged across repeated ticks -> auto-writes summary ONCE!
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "idle", Alive: true}, "All tests green")
	time.Sleep(15 * time.Millisecond)
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "idle", Alive: true}, "All tests green")
	time.Sleep(50 * time.Millisecond)
	cur, _ = st.Get(ctx, tr1.Ref())
	firstSummary := cur.StringProp("summary")
	if firstSummary == "" || !strings.Contains(firstSummary, "Fix build") || !strings.Contains(firstSummary, "All tests green") {
		t.Fatalf("expected debounced auto-summary written after stability window, got %q", firstSummary)
	}

	// Write-once invariant: subsequent output/idle cycles must NOT overwrite the already-written summary!
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "running", Alive: true}, "later noise")
	a.onPaneStateChange(mux.PaneInfo{ID: p.ID, Title: p.Title, Harness: "claude", Status: "idle", Alive: true}, "later noise output")
	time.Sleep(70 * time.Millisecond)
	cur, _ = st.Get(ctx, tr1.Ref())
	if cur.StringProp("summary") != firstSummary {
		t.Fatalf("auto-summarizer must be write-once: got %q, want %q", cur.StringProp("summary"), firstSummary)
	}

	// Explicit user-triggered `turn.summarize` (`S`) MUST update the summary immediately!
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "S", Rune: 'S'})
	cur, _ = st.Get(ctx, tr1.Ref())
	if cur.StringProp("summary") == firstSummary || !strings.Contains(cur.StringProp("summary"), "later noise output") {
		t.Fatalf("manual `S` (turn.summarize) must refresh summary, got %q", cur.StringProp("summary"))
	}
}

func TestFeedFilterLiveHidesExitedAndMissingPanes(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	tm := &trackingMux{
		hubMux: hubMux{
			panes: []mux.PaneInfo{
				{ID: "pane-running", Title: "Running Agent", Harness: "claude", Status: "running", Alive: true},
				{ID: "pane-idle", Title: "Idle Agent", Harness: "codex", Status: "idle", Alive: true},
				{ID: "pane-exited", Title: "Exited Agent", Harness: "claude", Status: "exited", Alive: false},
			},
			recent: map[string][]string{},
		},
	}

	for _, id := range []string{"pane-running", "pane-idle", "pane-exited", "pane-gone"} {
		stVal := "idle"
		if id == "pane-running" {
			stVal = "running"
		} else if id == "pane-exited" || id == "pane-gone" {
			stVal = "exited"
		}
		_, _ = st.Create(ctx, "pane", id, map[string]any{"title": id, "harness": "claude", "runStatus": stVal})
		_, _ = st.Create(ctx, "turn", "tr-"+id, map[string]any{
			"title":   "Turn for " + id,
			"prompt":  "Run " + id,
			"paneId":  id,
			"status":  "done",
			"harness": "claude",
		})
	}

	pipe := pipeline.NewEngine(st, tm, nil)
	disp := dispatch.New(st, cat, tm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: tm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(150, 40)
	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()

	if got := len(feedTurns(a)); got != 4 {
		t.Fatalf("expected all 4 panes before F l filter, got %d", got)
	}

	// Press `F l` to toggle feed.filter_live -> hides exited and missing panes!
	a.HandleKeyForTest(keymap.Key{Name: "F", Rune: 'F'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if a.feedFacts().Extra["liveOnly"] != "true" {
		t.Fatalf("expected F l to enable feedLiveOnly")
	}

	liveTurns := feedTurns(a)
	if len(liveTurns) != 2 {
		t.Fatalf("expected only 2 live panes after F l, got %d: %+v", len(liveTurns), liveTurns)
	}
	for _, tr := range liveTurns {
		pid := tr.StringProp("paneId")
		if pid == "pane-exited" || pid == "pane-gone" {
			t.Fatalf("dead pane %s must be hidden when feedLiveOnly=true", pid)
		}
	}

	// Render frame confirms `F l Live` chip is drawn.
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if !strings.Contains(screenText(a), "F l Live") {
		t.Fatalf("expected 'F l Live' filter chip on Feed header:\n%s", screenText(a))
	}

	// Press `F 0` to reset filters -> all 4 reappear.
	a.HandleKeyForTest(keymap.Key{Name: "F", Rune: 'F'})
	a.HandleKeyForTest(keymap.Key{Name: "0", Rune: '0'})
	if a.feedFacts().Extra["liveOnly"] == "true" || len(feedTurns(a)) != 4 {
		t.Fatalf("expected F 0 to reset feedLiveOnly and show all 4 turns, got liveOnly=%s count=%d", a.feedFacts().Extra["liveOnly"], len(feedTurns(a)))
	}
}

func TestEditedPaneTitleUpdatesAgentsPageAndSurvivesStateChange(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	_, _ = st.Create(ctx, "pane", "pane-rename-1", map[string]any{
		"title":     "Original Spawn Title",
		"harness":   "claude",
		"runStatus": "running",
	})

	cat := catalog.NewDefault()
	tm := &trackingMux{
		hubMux: hubMux{
			panes: []mux.PaneInfo{
				{ID: "pane-rename-1", Title: "Original Spawn Title", Harness: "claude", Status: "running", Alive: true},
			},
			recent: map[string][]string{},
		},
	}
	pipe := pipeline.NewEngine(st, tm, nil)
	disp := dispatch.New(st, cat, tm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: tm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 34)
	a.ui.page = pageAgents

	// Edit pane title in store (same path as `e` form or `bright record set`).
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "pane", ID: "pane-rename-1"}, "title", "Renamed Worker"); err != nil {
		t.Fatalf("set pane title: %v", err)
	}

	// Simulate a live PTY state change carrying the old spawn-time info.Title -> MUST NOT clobber!
	a.onPaneStateChange(mux.PaneInfo{
		ID:      "pane-rename-1",
		Title:   "Original Spawn Title",
		Harness: "claude",
		Status:  "idle",
		Alive:   true,
	}, "output line")

	saved, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-rename-1"})
	if err != nil || saved.StringProp("title") != "Renamed Worker" {
		t.Fatalf("onPaneStateChange clobbered edited pane title: got %q err=%v", saved.StringProp("title"), err)
	}

	a.refreshCacheIfNeeded()
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	scr := screenText(a)
	if !strings.Contains(scr, "Renamed Worker") {
		t.Fatalf("Agents page did not show edited pane title 'Renamed Worker':\n%s", scr)
	}
	if a.paneTitleByID("pane-rename-1") != "Renamed Worker" {
		t.Fatalf("paneTitleByID = %q, want 'Renamed Worker'", a.paneTitleByID("pane-rename-1"))
	}
	if rec, ok := a.focusedRecord(); !ok || rec.StringProp("title") != "Renamed Worker" {
		t.Fatalf("focusedRecord on Agents = %+v (ok=%v), want title 'Renamed Worker'", rec, ok)
	}
}

func TestLiveTerminalInputAndPaneEditsUpdateFeed(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	tk1, _ := st.Create(ctx, "task", "task-orig", map[string]any{"title": "Original Task", "status": "in_progress"})
	tk2, _ := st.Create(ctx, "task", "task-reassigned", map[string]any{"title": "Reassigned Task", "status": "in_progress"})
	_, _ = st.Create(ctx, "pane", "pane-live-1", map[string]any{
		"title":     "Live Worker",
		"harness":   "claude",
		"runStatus": "running",
		"taskId":    tk1.ID,
	})
	_, _ = st.Create(ctx, "turn", "tr-old", map[string]any{
		"title":   "Old frozen turn",
		"prompt":  "Old prompt",
		"summary": "Old frozen summary",
		"paneId":  "pane-live-1",
		"taskId":  tk1.ID,
		"status":  "done",
	})

	cat := catalog.NewDefault()
	tm := &trackingMux{
		hubMux: hubMux{
			panes: []mux.PaneInfo{
				{ID: "pane-live-1", Title: "Live Worker", Harness: "claude", Status: "running", Alive: true, TaskID: tk1.ID},
			},
			recent: map[string][]string{
				"pane-live-1": {"LIVE_STREAM_OUTPUT_LINE"},
			},
		},
	}
	pipe := pipeline.NewEngine(st, tm, nil)
	disp := dispatch.New(st, cat, tm, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: tm, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(150, 40)
	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()

	// 1. Attach to the live terminal and type a new prompt + Enter.
	a.attachLivePane("pane-live-1")
	for _, r := range "follow up from live tty" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r, Raw: []byte(string(r))})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter", Raw: []byte{'\r'}})
	// Detach with ctrl+a d.
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a", Raw: []byte{0x01}})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd', Raw: []byte{'d'}})

	// 2. Also edit the pane's title, taskId, and starred in store.
	_, _ = st.Patch(ctx, domain.Ref{Kind: "pane", ID: "pane-live-1"}, map[string]any{
		"title":   "Renamed Live Pane",
		"taskId":  tk2.ID,
		"starred": true,
	})

	a.refreshCacheIfNeeded()
	turns := feedTurns(a)
	if len(turns) != 1 || turns[0].StringProp("prompt") != "follow up from live tty" {
		t.Fatalf("expected Feed to show newly typed live-terminal turn, got %+v", turns)
	}

	var sink bytes.Buffer
	a.RenderFrame(&sink)
	scr := screenText(a)
	for _, want := range []string{"follow up from live tty", "LIVE_STREAM_OUTPUT_LINE", "Renamed Live Pane", "Reassigned Task", "★"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("Feed frame missing %q after live terminal input & pane edit:\n%s", want, scr)
		}
	}
}
