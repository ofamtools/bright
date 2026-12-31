package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/signals"
)

func TestSeparateCollapsedExpandedAndLivePaneMinorModes(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	p := m.add("pane-modes", "Mode Worker", "", "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "running"})
	_, _ = st.Create(ctx, "turn", "tr-mode", map[string]any{"prompt": "Check modes", "status": "working", "paneId": p.ID})

	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.AgentsSimplifyTabsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}

	// 1. Collapsed Feed card -> minor.card.collapsed is active, minor.card.expanded is NOT
	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()
	f := a.currentFacts()
	if !f.HasMinorMode("minor.card.collapsed") || f.HasMinorMode("minor.card.expanded") {
		t.Fatalf("collapsed Feed card minor modes = %v, want minor.card.collapsed (not expanded)", f.MinorModes)
	}

	// 2. Expanded card modal -> minor.card.expanded is active, minor.card.collapsed is NOT
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	f = a.currentFacts()
	if !f.HasMinorMode("minor.card.expanded") || f.HasMinorMode("minor.card.collapsed") {
		t.Fatalf("expanded card modal minor modes = %v, want minor.card.expanded (not collapsed)", f.MinorModes)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 3. Agents page non-live -> minor.pane active, minor.pane.live NOT active; `z` zooms!
	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()
	f = a.currentFacts()
	if !f.HasMinorMode("minor.pane") || f.HasMinorMode("minor.pane.live") {
		t.Fatalf("non-live pane minor modes = %v, want minor.pane (not minor.pane.live)", f.MinorModes)
	}
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})
	if !a.agentsZoomed() {
		t.Fatalf("z in minor.pane must zoom")
	}
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})

	// 4. Live PTY attach -> minor.pane.live active, minor.pane NOT active; `ctrl+a z` toggles zoom WITHOUT detaching!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	f = a.currentFacts()
	if a.ui.majorMode != "terminal" || !f.HasMinorMode("minor.pane.live") || f.HasMinorMode("minor.pane") {
		t.Fatalf("live pane facts: major=%q minors=%v, want terminal + minor.pane.live", a.ui.majorMode, f.MinorModes)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})
	if a.ui.majorMode != "terminal" || !a.agentsZoomed() {
		t.Fatalf("ctrl+a z in live pane must zoom without detaching: mode=%q zoom=%v", a.ui.majorMode, a.agentsZoomed())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z'})
	if a.ui.majorMode != "terminal" || a.agentsZoomed() {
		t.Fatalf("second ctrl+a z in live pane must unzoom without detaching: mode=%q zoom=%v", a.ui.majorMode, a.agentsZoomed())
	}
}

func TestOneUnreadSummaryPerPaneFreezeOnReadServicesAndDontCare(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-alpha", map[string]any{"title": "Alpha Project"})
	tk, _ := st.Create(ctx, "task", "task-alpha", map[string]any{"title": "Ship Reports", "status": "in_progress"})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)
	p := m.add("pane-rep", "Report Agent", tk.ID, "idle")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "idle", "taskId": tk.ID})
	_, _ = st.Create(ctx, "document", "doc-1", map[string]any{"title": "Design Doc", "paneId": p.ID, "taskId": tk.ID})
	_, _ = st.Create(ctx, "link", "lnk-1", map[string]any{"title": "Preview URL", "url": "https://example.com/demo", "paneId": p.ID, "taskId": tk.ID})

	// Signal extractor detects a running web server started 10 turns ago!
	ext := signals.NewExtractor(st)
	ext.Scan(ctx, p.ID, tk.ID, "Dev server listening on http://localhost:3000/dashboard")

	// Submit 3 unread turns -> MUST produce strictly 1 unread summary_report for pane-rep!
	for i := 1; i <= 3; i++ {
		_, _ = st.Create(ctx, "turn", fmt.Sprintf("tr-%d", i), map[string]any{
			"prompt":   fmt.Sprintf("Step %d", i),
			"summary":  fmt.Sprintf("Completed step %d", i),
			"response": "Done.", "textState": "whole", "promptSource": "hook", "captureSource": "hook",
			"status": "done",
			"paneId": p.ID,
			"taskId": tk.ID,
			"unread": true,
		})
		if _, ok, err := dispatch.UpsertPaneSummaryReport(ctx, st, p.ID); err != nil || !ok {
			t.Fatalf("upsert pane summary #%d: ok=%v err=%v", i, ok, err)
		}
	}
	reps, _ := st.List(ctx, domain.Query{Kind: "summary_report"})
	if len(reps) != 1 {
		t.Fatalf("3 unread turns must consolidate into 1 pane summary_report, got %d", len(reps))
	}
	r1 := reps[0]
	if r1.IntProp("turnCount") != 3 || r1.IntProp("docCount") != 1 || r1.IntProp("linkCount") != 1 || r1.IntProp("serviceCount") != 1 {
		t.Fatalf("unexpected report counts: turns=%d docs=%d links=%d svcs=%d", r1.IntProp("turnCount"), r1.IntProp("docCount"), r1.IntProp("linkCount"), r1.IntProp("serviceCount"))
	}
	if !strings.Contains(r1.StringProp("body"), "http://localhost:3000/dashboard") || !strings.Contains(r1.StringProp("body"), "[UNREAD]") {
		t.Fatalf("summary body missing service URL or per-turn unread status:\n%s", r1.StringProp("body"))
	}

	// Mark r1 as read -> freezes r1 AND marks all 3 turns read (unread=false)!
	updatedR1, marked, err := dispatch.MarkSummaryRead(ctx, st, r1.ID, true)
	if err != nil || !updatedR1.BoolProp("read") || marked != 3 {
		t.Fatalf("MarkSummaryRead failed: read=%v marked=%d err=%v", updatedR1.BoolProp("read"), marked, err)
	}
	for i := 1; i <= 3; i++ {
		tr, _ := st.Get(ctx, domain.Ref{Kind: "turn", ID: fmt.Sprintf("tr-%d", i)})
		if tr.BoolProp("unread") {
			t.Fatalf("turn tr-%d should be marked read after marking pane report read", i)
		}
	}

	// Turn 4 arrives -> r1 stays frozen, a BRAND-NEW 2nd unread report r2 is created containing ONLY tr-4!
	_, _ = st.Create(ctx, "turn", "tr-4", map[string]any{
		"prompt": "Step 4", "summary": "Completed step 4", "response": "Done.", "textState": "whole", "promptSource": "hook", "captureSource": "hook", "status": "done", "paneId": p.ID, "taskId": tk.ID, "unread": true,
	})
	r2, ok, err := dispatch.UpsertPaneSummaryReport(ctx, st, p.ID)
	if err != nil || !ok || r2.ID == r1.ID {
		t.Fatalf("expected brand-new report after r1 was marked read: r1=%s r2=%s ok=%v err=%v", r1.ID, r2.ID, ok, err)
	}
	if r2.IntProp("turnCount") != 1 || r2.IntProp("serviceCount") != 1 {
		t.Fatalf("new report r2 should cover only 1 new turn + still show 1 running service, got turns=%d svcs=%d", r2.IntProp("turnCount"), r2.IntProp("serviceCount"))
	}

	// Verify Focus page shows Project -> Task grouping, opens Summary Modal on `space`, deep-links to By Pane on `enter`,
	// and `ctrl+o` returns to Focus via navigation history!
	a.ui.page = pageFocus
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'}) // all -> unread
	a.refreshCacheIfNeeded()
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	out := sink.String()
	if !strings.Contains(out, "Alpha Project") || !strings.Contains(out, "Ship Reports") || !strings.Contains(out, "http://localhost:3000/dashboard") {
		t.Fatalf("Focus page missing Project/Task grouping or running service URL:\n%s", out)
	}

	// `space` opens summary modal, `space` closes it
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlaySummary {
		t.Fatalf("space on Focus must open overlaySummary, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayNone {
		t.Fatalf("second space must close overlaySummary, got %q", a.ui.overlay)
	}

	// `enter` on pane summary opens its pane in By Pane, `ctrl+o` goes back to Focus!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if f, _ := a.hostedFacts(); a.ui.page != pageByPane || f.Extra["pane"] != p.ID {
		t.Fatalf("enter on pane summary report opened %s with pane %q, want By Pane with %q", a.ui.page, f.Extra["pane"], p.ID)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+o"})
	if a.ui.page != pageFocus {
		t.Fatalf("ctrl+o must return to Focus via navigation history, got %s", a.ui.page)
	}

	// Don't care on "pane" type excludes pane reports from future updates and Focus unread list!
	a.runAction("summary.dont_care", map[string]any{"sourceKind": "pane", "scope": "type"})
	if !dispatch.IsSummaryIgnored(ctx, st, "pane", p.ID) {
		t.Fatalf("pane type must be marked don't care")
	}
	if _, ok, _ := dispatch.UpsertPaneSummaryReport(ctx, st, p.ID); ok {
		t.Fatalf("ignored type must not generate new summary reports")
	}

	// Ask agent to stop running service sends stop prompt to pane-rep!
	svcs, _ := st.List(ctx, domain.Query{Kind: "service"})
	if len(svcs) != 1 {
		t.Fatalf("expected 1 extracted service, got %d", len(svcs))
	}
	a.runAction("service.ask_stop", map[string]any{"id": svcs[0].ID})
	if len(m.sent) == 0 || !strings.Contains(m.sent[0], "stop") {
		t.Fatalf("service.ask_stop must send stop instruction to owning pane, sent=%v", m.sent)
	}
}

func TestTodayModeSweepPastDaysSchedulesAndTaskHubExpandableSections(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	today := todayISO()
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	// Seed a Today task, a yesterday task, and 10 linked artifacts on the Today task
	tkToday, _ := st.Create(ctx, "task", "tk-today", map[string]any{
		"title": "Finish Today Feature", "status": "in_progress", "todayDate": today, "todayHistory": []string{today},
	})
	tkPast, _ := st.Create(ctx, "task", "tk-past", map[string]any{
		"title": "Yesterday Carryover", "status": "todo", "todayDate": yesterday, "todayHistory": []string{yesterday},
	})
	_, _ = st.Create(ctx, "turn", "tr-sweep-1", map[string]any{
		"prompt": "Implement Today sweep", "response": "Done", "status": "done", "taskId": tkToday.ID, "paneId": "pane-t1", "unread": true,
	})
	_, _ = st.Create(ctx, "turn", "tr-sweep-self", map[string]any{
		"prompt": "Internal sweep", "status": "done", "source": "today-sweep", "paneId": "pane-t1",
	})
	for i := 1; i <= 10; i++ {
		_, _ = st.Create(ctx, "document", fmt.Sprintf("doc-art-%d", i), map[string]any{
			"title": fmt.Sprintf("Artifact %d", i), "taskId": tkToday.ID,
		})
	}

	// 1. Run Today Sweep twice: first sweeps tr-sweep-1 (skips tr-sweep-self!) and creates detailed checklist doc;
	// second sweep skips already-swept tr-sweep-1 (zero duplicate processing / zero infinite loop!).
	res1, err := dispatch.RunTodaySweep(ctx, st, time.Now())
	if err != nil {
		t.Fatalf("sweep 1: %v", err)
	}
	if res1["sweptTurns"] != 1 || res1["todayTasksUpdated"] != 1 {
		t.Fatalf("sweep 1 unexpected result: %+v", res1)
	}
	res2, err := dispatch.RunTodaySweep(ctx, st, time.Now())
	if err != nil {
		t.Fatalf("sweep 2: %v", err)
	}
	if res2["sweptTurns"] != 0 || res2["skippedAlreadySwept"] != 1 {
		t.Fatalf("sweep 2 must skip already-swept finished turn: %+v", res2)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "document", ID: "doc-today-" + tkToday.ID}); err != nil {
		t.Fatalf("expected detailed Today checklist doc created: %v", err)
	}

	// 2. Tasks page shows ☀ Today badge & `Y` filters to Today only!
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "☀") {
		t.Fatalf("Tasks page must show ☀ Today indicator")
	}
	a.HandleKeyForTest(keymap.Key{Name: "Y", Rune: 'Y'})
	if f := a.tasksFacts(); f.Cursor.Size != 1 || f.Focused.ID != tkToday.ID {
		t.Fatalf("Y Today filter expected only tk-today, got size=%d focused=%+v", f.Cursor.Size, f.Focused)
	}
	a.HandleKeyForTest(keymap.Key{Name: "Y", Rune: 'Y'})

	// 3. Task Overview Hub: Artifacts section collapsed shows 4/10; pressing `E` expands to all 10 (plus checklist doc)!
	a.tell(pageTasks, tasks.SelectTask(0))
	a.tell(pageTasks, tasks.FocusHub(0))
	a.refreshCacheIfNeeded()
	collapsedSize := a.tasksFacts().Cursor.Size
	// Focus an artifact row and press `E` to expand Artifacts & Questions section!
	for i := range collapsedSize {
		a.tell(pageTasks, page.Select{Index: i})
		if r, ok := a.focusedRecord(); ok && r.Kind == "document" {
			break
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "E", Rune: 'E'})
	expandedSize := a.tasksFacts().Cursor.Size
	if expandedSize <= collapsedSize+5 {
		t.Fatalf("expanding Artifacts section should reveal all 10+ docs: collapsed=%d expanded=%d", collapsedSize, expandedSize)
	}

	// 4. Today page (`g y`) & Today modal (`g Y`): browse past day (`h`) -> sees tkPast!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.page != pageToday {
		t.Fatalf("g y must open pageToday, got %s", a.ui.page)
	}
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	if a.activeTodayDate() != yesterday {
		t.Fatalf("h on Today page must step to past date %s, got %s", yesterday, a.activeTodayDate())
	}
	pastTasks := a.todayTasksForDate(a.activeTodayDate())
	if len(pastTasks) != 1 || pastTasks[0].ID != tkPast.ID {
		t.Fatalf("past Today list expected tk-past, got %+v", pastTasks)
	}

	// 5. Schedules & Background Monitor page (`g s`) displays sched-today-sweep!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "s", Rune: 's'})
	if a.ui.page != pageSchedules {
		t.Fatalf("g s must open pageSchedules, got %s", a.ui.page)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "Today Progress & Turn Sweep") {
		t.Fatalf("Schedules page must display default Today Progress & Turn Sweep schedule")
	}
}

func TestTaskOverviewArtifactsAndQuestionsWrapDetailsAlignedWithTitle(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	tk, err := st.Create(ctx, "task", "tk-wrap", map[string]any{
		"title":  "Wrap Overview Details",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	longPath := "/Users/unixsuperhero/proj/bright/gemini-neon/docs/very-long-architecture-specification-document-path-that-must-wrap.md"
	_, err = st.Create(ctx, "document", "doc-wrap", map[string]any{
		"title":  "Arch Spec",
		"status": "captured",
		"path":   longPath,
		"taskId": tk.ID,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	longDetails := "Should we keep the title row single-line and move all supporting details onto wrapped lines starting at the exact title column?"
	_, err = st.Create(ctx, "question", "q-wrap", map[string]any{
		"title":   "Layout Choice",
		"status":  "open",
		"details": longDetails,
		"taskId":  tk.ID,
	})
	if err != nil {
		t.Fatalf("create question: %v", err)
	}

	// The modern style shows one line of the details until the row is expanded.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_hub_style"}, "value", "classic"); err != nil {
		t.Fatal(err)
	}
	a.SetSize(140, 42)
	a.ui.inspectorOpen = false
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.tell(pageTasks, tasks.HubAction("task.hub_cycle_tab", "overview"))
	a.refreshCacheIfNeeded()
	if a.tasksFacts().Extra["split"] != "true" {
		t.Fatalf("expected hub split == true at 140x42")
	}

	var sink bytes.Buffer
	a.RenderFrame(&sink)

	sw, sh := a.screen.Size()
	rows := make([]string, sh)
	for y := 0; y < sh; y++ {
		var sb strings.Builder
		for x := 0; x < sw; x++ {
			r := a.screen.CellAt(x, y).Rune
			if r == 0 || x < a.sideTabsWidth(sw) { // the list of pages is not what is tested
				r = ' '
			}
			sb.WriteRune(r)
		}
		rows[y] = sb.String()
	}

	findRow := func(needle string) (int, int) {
		for y, line := range rows {
			if col := strings.Index(line, needle); col >= 0 {
				// Convert byte offset to cell offset.
				return y, len([]rune(line[:col]))
			}
		}
		return -1, -1
	}

	// Question: title + status on line 1, details wrapped onto lines 2+ aligned with title column.
	qY, qTitleCol := findRow("Layout Choice")
	if qY < 0 {
		t.Fatalf("question title not rendered:\n%s", strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[qY], "open") {
		t.Fatalf("expected status 'open' on question title row: %q", rows[qY])
	}
	if strings.Contains(rows[qY], "Should we keep") {
		t.Fatalf("question details must NOT appear on title row: %q", rows[qY])
	}
	qd1Y, qd1Col := findRow("Should we keep")
	if qd1Y != qY+1 {
		t.Fatalf("expected question details line 1 directly under title row (y=%d), got y=%d", qY+1, qd1Y)
	}
	if qd1Col != qTitleCol {
		t.Fatalf("expected question details line 1 col=%d to match title col=%d\ntitle:  %q\ndetail: %q", qTitleCol, qd1Col, rows[qY], rows[qd1Y])
	}
	// Icon column directly below the '?' icon must be blank spaces.
	if iconCell := a.screen.CellAt(qTitleCol-2, qd1Y).Rune; iconCell != ' ' && iconCell != 0 {
		t.Fatalf("expected blank icon column on detail row, got %q", iconCell)
	}
	qd2Y, qd2Col := findRow("title column?")
	if qd2Y <= qd1Y {
		t.Fatalf("expected long question details to wrap onto a subsequent line (line1=%d, line2=%d):\n%s", qd1Y, qd2Y, strings.Join(rows[qY:min(sh, qY+6)], "\n"))
	}
	if qd2Col < qTitleCol {
		t.Fatalf("wrapped question detail col=%d must be >= title col=%d", qd2Col, qTitleCol)
	}
	// Check start of wrapped line 2 aligns exactly with qTitleCol.
	line2Trim := strings.TrimLeft(rows[qd2Y], " │")
	if idx := strings.Index(rows[qd2Y], line2Trim); len([]rune(rows[qd2Y][:idx])) != qTitleCol {
		t.Fatalf("wrapped question detail line 2 start col=%d, want %d\nline: %q", len([]rune(rows[qd2Y][:idx])), qTitleCol, rows[qd2Y])
	}

	// Document artifact: title + status on line 1, long path wrapped onto lines 2+ aligned with title column.
	dY, dTitleCol := findRow("Arch Spec")
	if dY < 0 {
		t.Fatalf("document title not rendered:\n%s", strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[dY], "captured") {
		t.Fatalf("expected status 'captured' on document title row: %q", rows[dY])
	}
	if strings.Contains(rows[dY], "/Users/unixsuperhero") {
		t.Fatalf("document path must NOT appear on title row: %q", rows[dY])
	}
	dp1Y, dp1Col := findRow("/Users/unixsuperhero")
	if dp1Y != dY+1 {
		t.Fatalf("expected document path line 1 directly under title row (y=%d), got y=%d", dY+1, dp1Y)
	}
	if dp1Col != dTitleCol {
		t.Fatalf("expected document path col=%d to match title col=%d\ntitle: %q\npath:  %q", dTitleCol, dp1Col, rows[dY], rows[dp1Y])
	}
	dp2Y, _ := findRow("wrap.md")
	if dp2Y <= dp1Y {
		t.Fatalf("expected long document path to wrap onto line 2+ (line1=%d, line2=%d):\n%s", dp1Y, dp2Y, strings.Join(rows[dY:min(sh, dY+6)], "\n"))
	}
	var joinedPath strings.Builder
	for y := dp1Y; y <= dp2Y; y++ {
		trimmed := strings.TrimSpace(strings.TrimLeft(rows[y], " │"))
		if y > dp1Y {
			if idx := strings.Index(rows[y], trimmed); len([]rune(rows[y][:idx])) != dTitleCol {
				t.Fatalf("wrapped document path line %d start col=%d, want %d\nline: %q", y-dp1Y+1, len([]rune(rows[y][:idx])), dTitleCol, rows[y])
			}
		}
		joinedPath.WriteString(trimmed)
	}
	if !strings.Contains(joinedPath.String(), "must-wrap.md") {
		t.Fatalf("wrapped document path missing filename %q, joined=%q", "must-wrap.md", joinedPath.String())
	}
}
