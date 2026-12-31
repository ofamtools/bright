package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-term/vt"
)

// TestTasksPageWithManyLanesStaysInsideTheFrameBudget mirrors TestDotsStayInsideTheFrameBudget
// at realistic scale (~230 tasks, ~300 lanes) and verifies steady frames do zero store queries.
func TestTasksPageWithManyLanesStaysInsideTheFrameBudget(t *testing.T) {
	u := newHub(t, 200, 56)
	ctx := context.Background()
	const (
		numTasks = 230
		numRoots = 60
		subsEach = 4
	)
	for i := range numTasks {
		id := fmt.Sprintf("task-%03d", i)
		props := map[string]any{
			"title":    fmt.Sprintf("Task %03d", i),
			"status":   []string{"todo", "in_progress", "review", "done"}[i%4],
			"priority": fmt.Sprintf("p%d", i%3),
			"level":    1,
			"order":    (i + 1) * 10,
		}
		if _, err := u.st.Create(ctx, "task", id, props); err != nil {
			t.Fatal(err)
		}
	}
	statuses := []string{"running", "done", "review", "blocked", "planned", "merged"}
	for r := range numRoots {
		rootID := fmt.Sprintf("lane-root-%03d", r)
		rootTask := fmt.Sprintf("task-%03d", r*3%numTasks)
		if _, err := u.st.Create(ctx, "lane", rootID, map[string]any{
			"title":      fmt.Sprintf("Root %03d", r),
			"laneStatus": statuses[r%len(statuses)],
			"taskId":     rootTask,
		}); err != nil {
			t.Fatal(err)
		}
		for s := range subsEach {
			subID := fmt.Sprintf("lane-sub-%03d-%d", r, s)
			subTask := fmt.Sprintf("task-%03d", (r*3+s+1)%numTasks)
			if _, err := u.st.Create(ctx, "lane", subID, map[string]any{
				"title":      fmt.Sprintf("Sub %03d-%d", r, s),
				"laneStatus": statuses[(r+s+1)%len(statuses)],
				"parentId":   rootID,
				"taskId":     subTask,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Link a few extra records to task-000 so dots also exercise the strip.
	for _, extra := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"pr", "pr-budget", map[string]any{"title": "Budget PR", "status": "open", "taskId": "task-000"}},
		{"document", "doc-budget", map[string]any{"title": "Budget Doc", "taskId": "task-000"}},
		{"turn", "turn-budget", map[string]any{"title": "Budget Turn", "prompt": "hi", "taskId": "task-000"}},
		{"pane", "pane-dead-budget", map[string]any{"title": "Dead Pane", "runStatus": "exited", "alive": false, "taskId": "task-000"}},
	} {
		if _, err := u.st.Create(ctx, extra.kind, extra.id, extra.props); err != nil {
			t.Fatal(err)
		}
	}
	u.mux.add("pane-live-budget", "Live Pane", "task-000", "running")

	u.a.SetSize(200, 56)
	u.term = vt.New(200, 56)
	u.press("g", "5")
	u.screen()

	var out bytes.Buffer
	const frames = 60
	start := time.Now()
	for i := range frames {
		out.Reset()
		if i%2 == 0 {
			u.press("j")
		} else {
			u.press("k")
		}
		u.a.RenderFrame(&out)
	}
	avg := time.Since(start) / frames
	t.Logf("230 tasks + 300 lanes steady frame avg: %v (%d frames)", avg, frames)
	limit := 5 * time.Millisecond
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		limit = 15 * time.Millisecond // slow machines, shared with others: it took 6.2 ms there
	}
	if avg > limit {
		t.Errorf("average frame took %v, want under %v", avg, limit)
	}

	// Steady frames after closing the store must not query SQLite.
	if err := u.st.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("steady frame queried the store: %v", r)
		}
	}()
	for range 3 {
		out.Reset()
		u.a.RenderFrame(&out)
	}
}

// TestDotsViewFiltersAndFallback proves that dotsForRecord, inline strips, Inspector,
// counts and ,/. stepping all use the same view-filtered set, and that missing/broken
// dots views fall back to the built-in without hiding the strip.
func TestDotsViewFiltersAndFallback(t *testing.T) {
	u := newHub(t, uiW, uiH)
	ctx := context.Background()
	u.task("parent", "Parent task", "done")
	u.subtask("focus-task", "parent", "Focus task", "in_progress")
	u.add("task", "child-task", map[string]any{"title": "Child subtask", "status": "todo", "level": 3, "order": 10, "parentId": "focus-task"})
	u.add("pr", "pr-1", map[string]any{"title": "Feature PR", "status": "open", "taskId": "focus-task"})
	u.add("turn", "turn-1", map[string]any{"title": "Hidden turn", "prompt": "hi", "taskId": "focus-task"})
	u.add("pane", "pane-ended", map[string]any{"title": "Ended pane", "runStatus": "exited", "alive": false, "taskId": "focus-task"})
	u.mux.add("pane-alive", "Alive pane", "focus-task", "running")
	if _, err := u.st.Relate(ctx, domain.Ref{Kind: "task", ID: "focus-task"}, "harness", domain.Ref{Kind: "harness", ID: "claude"}, nil); err != nil {
		t.Fatal(err)
	}

	u.selectTask("focus-task")
	u.screen()

	// Kept dots: parent task, Feature PR (2 total).
	// Excluded: harness:claude, turn:turn-1, ended pane:pane-ended, alive pane:pane-alive (pane defaults to never), own subtask task:child-task.
	if f := u.dotFacts(); f.Count != 2 {
		t.Fatalf("dotCount = %d, want 2 (kept=%v)", f.Count, u.a.dotsForRecord(u.get("task", "focus-task")))
	}
	if _, insp := u.regions(); !strings.Contains(insp.text(), "DOTS (2)") {
		t.Fatalf("Inspector must show DOTS (2):\n%s", insp.text())
	}
	var stepped []string
	for range 2 {
		u.press(".")
		f := u.dotFacts()
		if !f.Focused {
			t.Fatalf("expected dot focus on step %d", len(stepped))
		}
		stepped = append(stepped, f.Kind+":"+f.ID)
	}
	u.press(".")
	u.wantNoDot()
	for _, hidden := range []string{"harness:claude", "turn:turn-1", "pane:pane-ended", "pane:pane-alive", "task:child-task"} {
		if slices.Contains(stepped, hidden) {
			t.Errorf("stepped dots %v must not include hidden %s", stepped, hidden)
		}
	}
	for _, kept := range []string{"task:parent", "pr:pr-1"} {
		if !slices.Contains(stepped, kept) {
			t.Errorf("stepped dots %v missing %s", stepped, kept)
		}
	}

	// Editing task.dots immediately updates the strip everywhere.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.dots"}, map[string]any{
		"layout": map[string]any{"show": "dots", "each": map[string]any{"of": "links"}, "when": "kind==pr"},
	}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if f := u.dotFacts(); f.Count != 1 {
		t.Fatalf("edited task.dots count = %d, want 1", f.Count)
	}

	// A broken task.dots view falls back to built-in record.dots and never hides the strip.
	u.st.GuardWrites("view", nil) // as if it was saved before layouts were checked
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.dots"}, map[string]any{
		"layout": `{"show": "dots", `,
	}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if f := u.dotFacts(); f.Count != 3 {
		t.Fatalf("broken task.dots fallback count = %d, want 3 (record.dots keeps child-task too)", f.Count)
	}

	// A missing noun dots view also falls back to record.dots.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "noun", ID: "task"}, map[string]any{
		"views": map[string]any{"show": "task.show", "dots": "no.such.view", "lanes": "task.lanes"},
	}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if f := u.dotFacts(); f.Count != 3 {
		t.Fatalf("missing dots view fallback count = %d, want 3", f.Count)
	}

	// A valid view that lists no links at all (e.g. record.show, whose dots node has no each)
	// must be treated as broken and fall back to record.dots instead of hiding the strip.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "noun", ID: "task"}, map[string]any{
		"views": map[string]any{"show": "task.show", "dots": "record.show", "lanes": "task.lanes"},
	}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if f := u.dotFacts(); f.Count != 3 {
		t.Fatalf("record.show as dots view gave count = %d, want fallback 3", f.Count)
	}

	// A dots view whose each rule simply matches nothing must still give zero dots.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.dots"}, map[string]any{
		"layout": map[string]any{"show": "dots", "each": map[string]any{"of": "links"}, "when": "kind==never"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "noun", ID: "task"}, map[string]any{
		"views": map[string]any{"show": "task.show", "dots": "task.dots", "lanes": "task.lanes"},
	}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if f := u.dotFacts(); f.Count != 0 {
		t.Fatalf("valid dots view matching nothing gave count = %d, want 0", f.Count)
	}
}

// TestStaleCacheRaceAcrossDotsLanesAndShow proves that binding against an unrefreshed
// dataCache never poisons caches under the store's newer epoch, and Show still refreshes
// right after an edit.
func TestStaleCacheRaceAcrossDotsLanesAndShow(t *testing.T) {
	u := newHub(t, 140, 40)
	useTasksLayout(t, u.a, "split")
	ctx := context.Background()
	u.task("t1", "Stale race task", "in_progress")
	u.task("t2", "Sub lane task", "todo")
	u.add("pr", "pr-race", map[string]any{"title": "Race PR", "status": "open", "taskId": "t1"})
	u.add("lane", "l-root", map[string]any{"title": "Root", "laneStatus": "running", "taskId": "t1"})
	u.add("lane", "l-sub", map[string]any{"title": "Sub", "laneStatus": "done", "parentId": "l-root", "taskId": "t2"})
	u.outliner() // loads cache and binds initial dots & lane strips

	// 1. Write a new linked record without refreshing, read dots (binds old cache), then refresh.
	// t1 already has pr-race + l-root (2 dots); doc-race brings it to 3.
	u.add("document", "doc-race", map[string]any{"title": "Race Doc", "taskId": "t1"})
	_ = u.a.dotsForRecord(u.get("task", "t1"))
	u.a.refreshCacheIfNeeded()
	if got := len(u.a.dotsForRecord(u.get("task", "t1"))); got != 3 {
		t.Fatalf("dots after refresh = %d, want 3 (stale data cached under new epoch)", got)
	}

	// 2. Edit task.dots without refreshing, read dots (binds old view), then refresh.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.dots"}, map[string]any{
		"layout": map[string]any{"show": "dots", "each": map[string]any{"of": "links"}, "when": "kind==pr"},
	}); err != nil {
		t.Fatal(err)
	}
	_ = u.a.dotsForRecord(u.get("task", "t1"))
	u.a.refreshCacheIfNeeded()
	if got := len(u.a.dotsForRecord(u.get("task", "t1"))); got != 1 {
		t.Fatalf("dots after task.dots edit + refresh = %d, want 1 (stale view cached under new epoch)", got)
	}

	// 3. Edit task.lanes without refreshing, settle Tasks (binds old view under store epoch), then render.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.lanes"}, map[string]any{
		"layout": map[string]any{
			"show": "spots", "each": map[string]any{"of": "lanes"}, "style": map[string]any{"gap": 2},
			"parts": []any{
				map[string]any{"show": "spots", "when": "@own", "value": []any{"laneStatus", "status"}, "text": "▪", "style": map[string]any{"color": "spot"}},
				map[string]any{"show": "spots", "when": "!@own", "text": "▪", "style": map[string]any{"color": "cyan"}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Force hubMemo to re-bind task.lanes before refreshCacheIfNeeded runs (e.g. a live pane arrives).
	u.mux.add("p-race", "Race Pane", "t1", "running")
	u.a.tellShown(page.Settle{W: 140, H: 40})
	// Now refresh and draw: must pick up the edited cyan color.
	out := u.outliner()
	lines := strings.Split(out, "\n")
	row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Sub lane task") })
	if row < 0 {
		t.Fatalf("Sub lane task not found:\n%s", out)
	}
	snap := u.term.Snapshot(nil)
	cells := snap.Cells[(row+3)*snap.Cols : (row+4)*snap.Cols]
	var cols []vt.Color
	for _, c := range cells {
		if c.Rune == '▪' || c.Rune == '▫' {
			cols = append(cols, c.FG)
		}
	}
	pal := u.a.ui.cache.palette
	if !slices.Equal(cols, []vt.Color{pal.Cyan, pal.Emerald}) {
		t.Fatalf("task.lanes after edit + refresh = %v, want [Cyan Emerald] (stale view cached)", cols)
	}

	// 4. Show page still refreshes immediately after an edit.
	u.a.openRecordShow(domain.Ref{Kind: "task", ID: "t1"})
	if !strings.Contains(u.screen(), "Stale race task") {
		t.Fatal("Show page did not render initial title")
	}
	if _, err := u.st.SetProperty(ctx, domain.Ref{Kind: "task", ID: "t1"}, "title", "Updated race task"); err != nil {
		t.Fatal(err)
	}
	if scr := u.screen(); !strings.Contains(scr, "Updated race task") {
		t.Fatalf("Show page did not refresh after edit:\n%s", scr)
	}
}

// TestEditedAndBrokenTaskLanesView proves task.lanes controls the Tasks row strip and a
// broken layout falls back cleanly without hiding squares.
func TestEditedAndBrokenTaskLanesView(t *testing.T) {
	u := newHub(t, 140, 40)
	useTasksLayout(t, u.a, "split")
	ctx := context.Background()
	u.task("t-root", "Root task", "in_progress")
	u.task("t-sub", "Sub task", "todo")
	u.add("lane", "l-root", map[string]any{"title": "Root", "laneStatus": "running", "taskId": "t-root"})
	u.add("lane", "l-sub", map[string]any{"title": "Sub", "laneStatus": "done", "parentId": "l-root", "taskId": "t-sub"})

	// Edit task.lanes so non-own squares draw in cyan instead of border.
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.lanes"}, map[string]any{
		"layout": map[string]any{
			"show": "spots", "each": map[string]any{"of": "lanes"}, "style": map[string]any{"gap": 2},
			"parts": []any{
				map[string]any{"show": "spots", "when": "@own", "value": []any{"laneStatus", "status"}, "text": "▪", "style": map[string]any{"color": "spot"}},
				map[string]any{"show": "spots", "when": "!@own", "text": "▪", "style": map[string]any{"color": "cyan"}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	out := u.outliner()
	lines := strings.Split(out, "\n")
	row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Sub task") })
	if row < 0 {
		t.Fatalf("Sub task not found:\n%s", out)
	}
	snap := u.term.Snapshot(nil)
	cells := snap.Cells[(row+3)*snap.Cols : (row+4)*snap.Cols]
	var cols []vt.Color
	for _, c := range cells {
		if c.Rune == '▪' || c.Rune == '▫' {
			cols = append(cols, c.FG)
		}
	}
	pal := u.a.ui.cache.palette
	if !slices.Equal(cols, []vt.Color{pal.Cyan, pal.Emerald}) {
		t.Fatalf("edited task.lanes colors = %v, want [Cyan Emerald]", cols)
	}

	// Break task.lanes -> falls back to built-in task.lanes (Border, Emerald).
	u.st.GuardWrites("view", nil) // as if it was saved before layouts were checked
	if _, err := u.st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.lanes"}, map[string]any{
		"layout": `{"show": "bogus"}`,
	}); err != nil {
		t.Fatal(err)
	}
	u.outliner()
	snap = u.term.Snapshot(nil)
	cells = snap.Cells[(row+3)*snap.Cols : (row+4)*snap.Cols]
	cols = nil
	for _, c := range cells {
		if c.Rune == '▪' || c.Rune == '▫' {
			cols = append(cols, c.FG)
		}
	}
	if !slices.Equal(cols, []vt.Color{pal.Border, pal.Emerald}) {
		t.Fatalf("broken task.lanes fallback colors = %v, want [Border Emerald]", cols)
	}
}

// TestRecordDotsKeepsArtifactsAndLeavesOutFineGrainedKinds verifies that record.dots and
// task.dots show documents, custom pages, links, PRs, context, asks and work records while
// leaving out files, code files, directories, snippets, steps, checklist items and metadata.
func TestRecordDotsKeepsArtifactsAndLeavesOutFineGrainedKinds(t *testing.T) {
	u := newHub(t, uiW, uiH)
	ctx := context.Background()
	u.task("t-direct", "Direct dots task", "in_progress")
	u.add("page", "pg-plan", map[string]any{"title": "Plan page", "pageKind": "markdown", "body": "# Plan", "taskId": "t-direct"})
	u.add("document", "doc-guide", map[string]any{"title": "Design doc", "taskId": "t-direct"})
	u.add("link", "lnk-spec", map[string]any{"title": "Spec link", "url": "https://example.com", "taskId": "t-direct"})
	u.add("pr", "pr-direct", map[string]any{"title": "Direct PR", "status": "open", "taskId": "t-direct"})
	u.add("context", "ctx-notes", map[string]any{"title": "Project context", "taskId": "t-direct"})
	u.add("file", "file-noisy", map[string]any{"title": "main.go", "path": "main.go", "taskId": "t-direct"})
	u.add("code_file", "cf-noisy", map[string]any{"title": "dots.go", "path": "internal/app/dots.go", "taskId": "t-direct"})
	u.add("dir", "dir-noisy", map[string]any{"title": "internal", "path": "internal", "taskId": "t-direct"})
	u.add("snippet", "snip-noisy", map[string]any{"title": "Snippet", "code": "x := 1", "taskId": "t-direct"})
	u.add("message", "msg-noisy", map[string]any{"title": "Ping", "taskId": "t-direct"})
	u.add("profile", "prof-noisy", map[string]any{"title": "Profile"})
	if _, err := u.st.Relate(ctx, domain.Ref{Kind: "task", ID: "t-direct"}, "uses", domain.Ref{Kind: "profile", ID: "prof-noisy"}, nil); err != nil {
		t.Fatal(err)
	}

	u.selectTask("t-direct")
	u.screen()

	dots := u.a.dotsForRecord(u.get("task", "t-direct"))
	refs := make([]string, 0, len(dots))
	for _, d := range dots {
		refs = append(refs, d.Ref.String())
	}
	for _, want := range []string{"page:pg-plan", "document:doc-guide", "link:lnk-spec", "pr:pr-direct", "context:ctx-notes"} {
		if !slices.Contains(refs, want) {
			t.Errorf("dots %v missing wanted artifact %s", refs, want)
		}
	}
	for _, noisy := range []string{"file:file-noisy", "code_file:cf-noisy", "dir:dir-noisy", "snippet:snip-noisy", "message:msg-noisy", "profile:prof-noisy"} {
		if slices.Contains(refs, noisy) {
			t.Errorf("dots %v must leave out fine-grained/noisy %s", refs, noisy)
		}
	}

	// Opening a custom page dot jumps directly to the Custom Page view.
	if err := u.a.openDotTarget(domain.Ref{Kind: "page", ID: "pg-plan"}); err != nil {
		t.Fatalf("openDotTarget(page): %v", err)
	}
	if u.a.ui.page != pageCustom {
		t.Fatalf("opening page dot landed on %s, want %s", u.a.ui.page, pageCustom)
	}
}
