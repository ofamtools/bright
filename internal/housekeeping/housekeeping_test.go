package housekeeping

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

type fakeMux struct {
	mux.Backend
	panes []mux.PaneInfo
}

func (f *fakeMux) List() []mux.PaneInfo { return f.panes }

func (f *fakeMux) Get(id string) (mux.PaneInfo, bool) {
	for _, p := range f.panes {
		if p.ID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

func openSeededStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func mustCreate(t *testing.T, st *store.Store, kind, id string, props map[string]any) domain.Record {
	t.Helper()
	ctx := context.Background()
	if kind == "page" && props["unread"] == true {
		ctx = store.ByAgent(ctx)
	}
	rec, err := st.Create(ctx, kind, id, props)
	if err != nil {
		t.Fatalf("create %s:%s: %v", kind, id, err)
	}
	return rec
}

func seedFixture(t *testing.T, st *store.Store) *fakeMux {
	t.Helper()
	ctx := context.Background()

	// Panes: one archived, one exited, one dead in mux, and two live panes.
	mustCreate(t, st, "pane", "p-archived", map[string]any{"title": "Archived Worker", "runStatus": "idle", "archived": true})
	mustCreate(t, st, "pane", "p-exited", map[string]any{"title": "Exited Worker", "runStatus": "exited"})
	mustCreate(t, st, "pane", "p-mux-dead", map[string]any{"title": "Dead PTY Worker", "runStatus": "running"})
	mustCreate(t, st, "pane", "p-live", map[string]any{"title": "Live Worker", "runStatus": "running"})
	mustCreate(t, st, "pane", "p-live-mux", map[string]any{"title": "Live PTY Worker", "runStatus": "exited"}) // Alive in mux wins

	m := &fakeMux{panes: []mux.PaneInfo{
		{ID: "p-mux-dead", Alive: false, Status: "exited"},
		{ID: "p-live", Alive: true, Status: "running"},
		{ID: "p-live-mux", Alive: true, Status: "running"},
	}}

	// 1. unread_ended_pane_turns (2 flagged, 2 live ignored)
	mustCreate(t, st, "turn", "t-end-1", map[string]any{"title": "Fix auth bug", "paneId": "p-archived", "unread": true, "status": "done"})
	mustCreate(t, st, "turn", "t-end-2", map[string]any{"title": "Refactor router", "paneId": "p-exited", "unread": true, "status": "answered"})
	mustCreate(t, st, "turn", "t-live-1", map[string]any{"title": "Active build", "paneId": "p-live", "unread": true, "status": "done"})
	mustCreate(t, st, "turn", "t-live-2", map[string]any{"title": "Alive PTY turn", "paneId": "p-live-mux", "unread": true, "status": "done"})

	// 2. unread_ended_pane_agent_tasks (1 flagged, 1 live ignored)
	mustCreate(t, st, "agent_task", "at-end", map[string]any{"title": "Audit store queries", "paneId": "p-archived", "unread": true})
	mustCreate(t, st, "agent_task", "at-live", map[string]any{"title": "Live task request", "paneId": "p-live", "unread": true})

	// 3. unread_ended_pane_summaries (2 flagged: one via paneId, one via sourceId; 1 live ignored)
	mustCreate(t, st, "summary_report", "sr-end-1", map[string]any{"title": "Pane digest", "paneId": "p-archived", "read": false})
	mustCreate(t, st, "summary_report", "sr-end-2", map[string]any{"title": "Source digest", "sourceKind": "pane", "sourceId": "p-exited", "read": false})
	mustCreate(t, st, "summary_report", "sr-live", map[string]any{"title": "Live digest", "paneId": "p-live", "read": false})

	// 4. auto_ended_pane_pages (3 flagged: explicit auto on ended pane, legacy "went out with" on archived pane, auto with no pane; 1 auto on live pane ignored)
	mustCreate(t, st, "page", "pg-auto-explicit", map[string]any{"title": "Daily Sessions (2026-12-31)", "origin": "auto", "paneId": "p-exited", "unread": true})
	mustCreate(t, st, "page", "release-report-v0-3-400", map[string]any{"title": "v0.3.400 went out with minor failures", "slug": "release-report-v0-3-400", "paneId": "p-archived", "unread": true})
	mustCreate(t, st, "page", "pg-auto-nopane", map[string]any{"title": "Automated nightly report", "origin": "auto", "unread": true})
	mustCreate(t, st, "page", "pg-auto-live", map[string]any{"title": "Live auto report", "origin": "auto", "paneId": "p-live", "unread": true})

	// 5. unread_archived_records (1 flagged)
	mustCreate(t, st, "turn", "t-arch-unread", map[string]any{"title": "Old archived turn", "archived": true, "unread": true, "status": "done"})

	// 6. unread_done_task_comments (2 flagged: one via taskId on done task, one via targetKind/targetId on archived task; 1 on todo task ignored)
	mustCreate(t, st, "task", "task-done", map[string]any{"title": "Shipped feature", "status": "done"})
	mustCreate(t, st, "task", "task-archived", map[string]any{"title": "Retired feature", "status": "todo", "archived": true})
	mustCreate(t, st, "task", "task-open", map[string]any{"title": "In flight work", "status": "in_progress"})
	mustCreate(t, st, "comment", "c-done", map[string]any{"title": "Looks good", "taskId": "task-done", "unread": true})
	mustCreate(t, st, "comment", "c-arch", map[string]any{"title": "Old note", "targetKind": "task", "targetId": "task-archived", "unread": true})
	mustCreate(t, st, "comment", "c-open", map[string]any{"title": "Still needs review", "taskId": "task-open", "unread": true})

	// 7. working_ended_pane_turns (1 flagged; 1 on live pane ignored)
	mustCreate(t, st, "turn", "t-stuck", map[string]any{"title": "Stuck deploy turn", "paneId": "p-mux-dead", "status": "working", "unread": false})
	mustCreate(t, st, "turn", "t-running-live", map[string]any{"title": "Actually running", "paneId": "p-live", "status": "working", "unread": false})

	// 8. orphan_relations (1 orphan edge; 1 valid edge preserved)
	if _, err := st.Relate(ctx, domain.Ref{Kind: "task", ID: "task-open"}, "mentions", domain.Ref{Kind: "document", ID: "doc-missing"}, nil); err != nil {
		t.Fatalf("relate orphan: %v", err)
	}
	if _, err := st.Relate(ctx, domain.Ref{Kind: "task", ID: "task-open"}, "blocks", domain.Ref{Kind: "task", ID: "task-done"}, nil); err != nil {
		t.Fatalf("relate valid: %v", err)
	}

	// 9. unread_requested_ended_pane_pages (2 flagged: explicit requested + normal user audit page; 1 live ignored)
	mustCreate(t, st, "page", "pg-req-explicit", map[string]any{"title": "Architecture Plan", "origin": "requested", "paneId": "p-archived", "unread": true})
	mustCreate(t, st, "page", "pg-req-default", map[string]any{"title": "Security Audit Report", "paneId": "p-exited", "unread": true})
	mustCreate(t, st, "page", "pg-req-live", map[string]any{"title": "Live Requested Plan", "origin": "requested", "paneId": "p-live", "unread": true})

	// 10. open_ended_pane_asks (2 flagged: 1 question + 1 decision; 1 answered + 1 live ignored)
	mustCreate(t, st, "question", "q-end", map[string]any{"title": "Which storage format?", "paneId": "p-archived", "status": "open", "unread": true})
	mustCreate(t, st, "decision", "d-end", map[string]any{"title": "Deploy to prod?", "paneId": "p-exited", "status": "waiting", "unread": true})
	mustCreate(t, st, "decision", "d-answered", map[string]any{"title": "Already decided", "paneId": "p-archived", "status": "answered"})
	mustCreate(t, st, "decision", "d-live", map[string]any{"title": "Live decision", "paneId": "p-live", "status": "open"})

	// 11. unreviewed_ended_pane_artifacts (2 flagged across artifact kinds; 1 dismissed + 1 live ignored)
	mustCreate(t, st, "document", "doc-end", map[string]any{"title": "Old design doc", "paneId": "p-archived", "reviewStatus": "unreviewed"})
	mustCreate(t, st, "snippet", "snip-end", map[string]any{"title": "Old command output", "paneId": "p-exited", "reviewStatus": "unreviewed"})
	mustCreate(t, st, "document", "doc-added", map[string]any{"title": "Reviewed doc", "paneId": "p-archived", "reviewStatus": "added"})
	mustCreate(t, st, "document", "doc-live", map[string]any{"title": "Live doc", "paneId": "p-live", "reviewStatus": "unreviewed"})

	// 12. stale_ended_pane_lanes (1 flagged; 1 merged + 1 live ignored)
	mustCreate(t, st, "lane", "lane-stale", map[string]any{"title": "Feature workstream", "paneId": "p-archived", "laneStatus": "running"})
	mustCreate(t, st, "lane", "lane-merged", map[string]any{"title": "Finished workstream", "paneId": "p-archived", "laneStatus": "merged"})
	mustCreate(t, st, "lane", "lane-live", map[string]any{"title": "Active workstream", "paneId": "p-live", "laneStatus": "running"})

	return m
}

func TestScanAllChecksAndIgnoresLivePanes(t *testing.T) {
	ctx := context.Background()
	st := openSeededStore(t)
	m := seedFixture(t, st)

	// Override sample limit via backing setting to verify 3-Bucket Rule.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: SettingSampleLimit}, map[string]any{"value": 2}); err != nil {
		t.Fatalf("patch sample_limit: %v", err)
	}

	report, err := Scan(ctx, st, m)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	wantCounts := map[string]struct {
		count int
		safe  bool
	}{
		CheckUnreadEndedPaneTurns:          {2, true},
		CheckUnreadEndedPaneAgentTasks:     {1, true},
		CheckUnreadEndedPaneSummaries:      {2, true},
		CheckAutoEndedPanePages:            {3, true},
		CheckUnreadArchivedRecords:         {1, true},
		CheckUnreadDoneTaskComments:        {2, true},
		CheckWorkingEndedPaneTurns:         {1, true},
		CheckOrphanRelations:               {1, true},
		CheckUnreadRequestedEndedPanePages: {2, false},
		CheckOpenEndedPaneAsks:             {2, false},
		CheckUnreviewedEndedPaneArts:       {2, false},
		CheckStaleEndedPaneLanes:           {1, false},
	}

	if len(report.Findings) != len(wantCounts) {
		t.Fatalf("got %d findings, want %d: %+v", len(report.Findings), len(wantCounts), report.Findings)
	}
	wantTotal := 0
	for id, want := range wantCounts {
		wantTotal += want.count
		f, ok := report.Find(id)
		if !ok {
			t.Errorf("missing finding %q", id)
			continue
		}
		if f.Count != want.count {
			t.Errorf("%s: count = %d, want %d", id, f.Count, want.count)
		}
		if f.SafeDefault != want.safe {
			t.Errorf("%s: safeDefault = %v, want %v", id, f.SafeDefault, want.safe)
		}
		if len(f.Samples) > 2 {
			t.Errorf("%s: samples len = %d, want <= 2 (from housekeeping.sample_limit)", id, len(f.Samples))
		}
		for _, s := range f.Samples {
			if strings.TrimSpace(s.Title) == "" || s.Title == s.ID {
				t.Errorf("%s: sample title must be human-readable, got %+v", id, s)
			}
		}
	}
	if report.TotalItems != wantTotal {
		t.Errorf("TotalItems = %d, want %d", report.TotalItems, wantTotal)
	}
}

func TestFixSelectiveAutoVsRequestedPagesAndIdempotency(t *testing.T) {
	ctx := context.Background()
	st := openSeededStore(t)
	m := seedFixture(t, st)

	// DryRun must report counts without mutating anything.
	dry, err := Fix(ctx, st, m, FixOptions{SafeOnly: true, DryRun: true})
	if err != nil {
		t.Fatalf("DryRun Fix: %v", err)
	}
	if !dry.DryRun || dry.TotalFixed != 13 {
		t.Fatalf("DryRun = %+v, want DryRun=true TotalFixed=13", dry)
	}
	before, err := Scan(ctx, st, m)
	if err != nil || before.TotalItems != 20 {
		t.Fatalf("DryRun mutated store: report=%+v err=%v", before, err)
	}

	// Selective fix: apply ONLY auto_ended_pane_pages + orphan_relations.
	selRes, err := Fix(ctx, st, m, FixOptions{
		Checks: []string{CheckAutoEndedPanePages, CheckOrphanRelations},
	})
	if err != nil {
		t.Fatalf("selective Fix: %v", err)
	}
	if selRes.TotalFixed != 4 || selRes.ChecksRun != 2 {
		t.Fatalf("selective Fix = %+v, want TotalFixed=4 ChecksRun=2", selRes)
	}

	// Auto-generated pages on ended/no panes must be archived AND marked read.
	for _, id := range []string{"pg-auto-explicit", "release-report-v0-3-400", "pg-auto-nopane"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if !rec.BoolProp("archived") || rec.BoolProp("unread") || rec.StringProp("seenAt") == "" {
			t.Errorf("auto page %s should be archived & read, got props=%+v", id, rec.Props)
		}
	}
	// Auto page on LIVE pane must NOT be touched.
	liveAuto, _ := st.Get(ctx, domain.Ref{Kind: "page", ID: "pg-auto-live"})
	if liveAuto.BoolProp("archived") || !liveAuto.BoolProp("unread") {
		t.Errorf("live auto page must stay active & unread, got props=%+v", liveAuto.Props)
	}
	// Owner-requested pages on ended panes must NOT be touched by auto_ended_pane_pages!
	for _, id := range []string{"pg-req-explicit", "pg-req-default"} {
		rec, _ := st.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if rec.BoolProp("archived") || !rec.BoolProp("unread") {
			t.Errorf("owner-requested page %s must stay active & unread, got props=%+v", id, rec.Props)
		}
	}
	// Orphan relation must be removed while valid relation stays intact.
	rels, err := st.AllRelations(ctx)
	if err != nil {
		t.Fatalf("AllRelations: %v", err)
	}
	hasValid, hasOrphan := false, false
	for _, r := range rels {
		if r.To.ID == "doc-missing" {
			hasOrphan = true
		}
		if r.From.ID == "task-open" && r.Edge == "blocks" && r.To.ID == "task-done" {
			hasValid = true
		}
	}
	if hasOrphan || !hasValid {
		t.Errorf("relations after orphan fix: hasOrphan=%v hasValid=%v", hasOrphan, hasValid)
	}

	// Re-scan: fixed checks report 0, untouched checks unchanged!
	mid, err := Scan(ctx, st, m)
	if err != nil {
		t.Fatalf("mid Scan: %v", err)
	}
	if mid.CountOf(CheckAutoEndedPanePages) != 0 || mid.CountOf(CheckOrphanRelations) != 0 {
		t.Errorf("fixed checks should report 0, got auto=%d orphan=%d", mid.CountOf(CheckAutoEndedPanePages), mid.CountOf(CheckOrphanRelations))
	}
	if mid.CountOf(CheckUnreadEndedPaneTurns) != 2 || mid.CountOf(CheckUnreadRequestedEndedPanePages) != 2 {
		t.Errorf("untouched checks changed unexpectedly: turns=%d reqPages=%d", mid.CountOf(CheckUnreadEndedPaneTurns), mid.CountOf(CheckUnreadRequestedEndedPanePages))
	}

	// Apply SafeOnly: all 8 safe checks drop to 0, while the 4 workflow checks remain untouched.
	if _, err := Fix(ctx, st, m, FixOptions{SafeOnly: true}); err != nil {
		t.Fatalf("SafeOnly Fix: %v", err)
	}
	afterSafe, err := Scan(ctx, st, m)
	if err != nil {
		t.Fatalf("afterSafe Scan: %v", err)
	}
	for _, f := range afterSafe.Findings {
		if f.SafeDefault {
			t.Errorf("safe check %s still has count %d after SafeOnly", f.ID, f.Count)
		}
	}
	if afterSafe.CountOf(CheckUnreadRequestedEndedPanePages) != 2 {
		t.Errorf("SafeOnly must NOT touch owner-requested pages, got count %d", afterSafe.CountOf(CheckUnreadRequestedEndedPanePages))
	}

	// Explicitly run unread_requested_ended_pane_pages: MUST mark read ONLY and NEVER archive!
	reqRes, err := Fix(ctx, st, m, FixOptions{Checks: []string{CheckUnreadRequestedEndedPanePages}})
	if err != nil {
		t.Fatalf("requested pages Fix: %v", err)
	}
	if reqRes.TotalFixed != 2 {
		t.Errorf("requested pages TotalFixed = %d, want 2", reqRes.TotalFixed)
	}
	for _, id := range []string{"pg-req-explicit", "pg-req-default"} {
		rec, _ := st.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if rec.BoolProp("archived") {
			t.Errorf("owner-requested page %s MUST NEVER be archived!", id)
		}
		if rec.BoolProp("unread") || rec.StringProp("seenAt") == "" {
			t.Errorf("owner-requested page %s should be marked read with seenAt, got props=%+v", id, rec.Props)
		}
	}

	// Apply All: remaining workflow checks clean up, and re-running Scan is completely clean (0).
	if _, err := Fix(ctx, st, m, FixOptions{All: true}); err != nil {
		t.Fatalf("All Fix: %v", err)
	}
	final, err := Scan(ctx, st, m)
	if err != nil {
		t.Fatalf("final Scan: %v", err)
	}
	if final.TotalItems != 0 || len(final.Findings) != 0 {
		t.Errorf("expected 0 findings after All fix, got %+v", final)
	}

	// Live pane records must remain untouched after All fix.
	for _, ref := range []domain.Ref{
		{Kind: "turn", ID: "t-live-1"},
		{Kind: "turn", ID: "t-live-2"},
		{Kind: "page", ID: "pg-req-live"},
	} {
		rec, _ := st.Get(ctx, ref)
		if !rec.BoolProp("unread") || rec.BoolProp("archived") {
			t.Errorf("live record %s was altered: %+v", ref, rec.Props)
		}
	}
}

func TestIsAutoGeneratedPageAndValidation(t *testing.T) {
	cases := []struct {
		name string
		rec  domain.Record
		want bool
	}{
		{"explicit auto", domain.Record{Kind: "page", ID: "p1", Props: map[string]any{"title": "Any title", "origin": "auto"}}, true},
		{"explicit requested overrides title", domain.Record{Kind: "page", ID: "p2", Props: map[string]any{"title": "v0.3.400 went out with notes", "origin": "requested"}}, false},
		{"legacy went out with", domain.Record{Kind: "page", ID: "p3", Props: map[string]any{"title": "v0.3.412 went out with 2 minor failures"}}, true},
		{"legacy release-report slug", domain.Record{Kind: "page", ID: "release-report-v0-3-412", Props: map[string]any{"title": "Report"}}, true},
		{"legacy daily-sessions slug", domain.Record{Kind: "page", ID: "daily-sessions-2026-12-31", Props: map[string]any{"title": "Daily Sessions (2026-12-31)"}}, true},
		{"legacy release tag", domain.Record{Kind: "page", ID: "p4", Props: map[string]any{"title": "Notes", "tags": []string{"release"}}}, true},
		{"normal user audit", domain.Record{Kind: "page", ID: "arch-audit", Props: map[string]any{"title": "Architecture Audit"}}, false},
		{"user v2 plan", domain.Record{Kind: "page", ID: "v2-plan", Props: map[string]any{"title": "v2 API Migration Plan"}}, false},
		{"extension page", domain.Record{Kind: "page", ID: "ext-dash", Props: map[string]any{"title": "Release Viewer", "pageKind": "extension", "tags": []string{"release"}}}, false},
	}
	for _, tc := range cases {
		if got := IsAutoGeneratedPage(tc.rec); got != tc.want {
			t.Errorf("%s: IsAutoGeneratedPage = %v, want %v", tc.name, got, tc.want)
		}
	}

	st := openSeededStore(t)
	if _, err := Fix(context.Background(), st, nil, FixOptions{}); err == nil {
		t.Error("expected error when FixOptions selects nothing")
	}
	if _, err := Fix(context.Background(), st, nil, FixOptions{Checks: []string{"bogus_check"}}); err == nil {
		t.Error("expected error for unknown check ID")
	}
}
