package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

func richDashboardFixtures(now time.Time) (recs, live []domain.Record, runs map[string]page.RunInfo, steps map[string][]page.Step) {
	live = []domain.Record{
		{Kind: "pane", ID: "pane-1", CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
			Props: map[string]any{"title": "Worker Alpha", "runStatus": "working", "harness": "claude", "model": "opus", "taskId": "tsk-1", "laneId": "lane-root"}},
	}
	recs = []domain.Record{
		// Agent task (default source)
		{Kind: "agent_task", ID: "at-1", CreatedAt: now.Add(-8 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
			Props: map[string]any{
				"title":   "Ship universal expanded card",
				"request": "Ship universal expanded card\nWith full scrollable details across every section",
				"status":  "working",
				"paneId":  "pane-1",
				"taskId":  "tsk-1",
				"laneId":  "lane-root",
				"unread":  true,
				"evidence": []any{
					map[string]any{"prompt": "Inspect dashboard sections and modal container", "quote": "All sections share one card"},
				},
				"updates": []any{
					map[string]any{"status": "working", "summary": "Wired overlay and bindings"},
				},
			}},
		// My Question
		{Kind: "question", ID: "q-1", CreatedAt: now.Add(-6 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
			Props: map[string]any{
				"title":        "How does Dashboard card overlay stay single-system?",
				"questionKind": "my_question",
				"direction":    "from_user",
				"status":       "answered",
				"details":      "Need one universal overlay with zero per-noun modal wrappers.",
				"answer":       "Use a single data-driven renderer over board.Row and Record properties.",
				"pinned":       true,
				"unread":       true,
			}},
		// Tasks (with parent + leaf task)
		{Kind: "task", ID: "tsk-1", CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-3 * time.Minute),
			Props: map[string]any{
				"title":       "Polish universal card",
				"body":        "Polish universal card\nInclude full task body, priority, due date, and linked dots.",
				"description": "Verify scrolling and backdrop click dismissal.",
				"status":      "in_progress",
				"priority":    "high",
				"due":         "2027-01-05",
				"tags":        []string{"ux", "dashboard"},
				"paneId":      "pane-1",
				"laneId":      "lane-root",
			}},
		// Lanes & Pipelines
		{Kind: "lane", ID: "lane-root", CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
			Props: map[string]any{
				"title":      "Dashboard UX Wave",
				"laneStatus": "running",
				"summary":    "Universal expanded card overlay and live strips.",
				"branch":     "feat/dashboard-universal-expanded-card",
				"worktree":   "../mabuchii-dashboard-universal-card",
				"paneId":     "pane-1",
			}},
		{Kind: "lane", ID: "lane-child-1", CreatedAt: now.Add(-25 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
			Props: map[string]any{"title": "Overlay renderer", "parentLaneId": "lane-root", "laneStatus": "done"}},
		{Kind: "pipeline", ID: "pipe-rel", Props: map[string]any{"title": "Release Train"}},
		{Kind: "queue", ID: "q-rel", Props: map[string]any{"title": "Release Queue", "queueKind": "pipeline", "runPipelineId": "pipe-rel"}},
		{Kind: "run", ID: "run-live-1", CreatedAt: now.Add(-90 * time.Second), UpdatedAt: now.Add(-5 * time.Second),
			Props: map[string]any{"title": "Release #42", "pipelineId": "pipe-rel", "status": "running", "branch": "feat/dashboard-universal-expanded-card"}},
		// Prompt
		{Kind: "prompt", ID: "prm-1", CreatedAt: now.Add(-40 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute),
			Props: map[string]any{
				"title":    "Architecture Audit",
				"category": "review",
				"group":    "engineering",
				"body":     "Audit all changed files for Constitutional Laws and single-system discipline.",
				"tags":     []string{"audit", "quality"},
				"pinned":   true,
			}},
		// Link
		{Kind: "link", ID: "lnk-1", CreatedAt: now.Add(-50 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
			Props: map[string]any{
				"title":       "Design Spec Doc",
				"url":         "https://ofam.dev/docs/universal-card",
				"domain":      "ofam.dev",
				"description": "Single-system overlay architecture notes.",
				"unread":      true,
				"taskId":      "tsk-1",
			}},
	}
	runs = map[string]page.RunInfo{
		"run-live-1": {
			Results: []page.StepResult{
				{Name: "Merge", Status: "passed", DurationMs: 1200},
				{Name: "Test", Status: "passed", DurationMs: 4300},
				{Name: "Build & Sign", Status: "running"},
			},
		},
	}
	steps = map[string][]page.Step{
		"pipe-rel": {{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}},
	}
	return recs, live, runs, steps
}

func TestDashboardUniversalExpandedCardAcrossAllSections(t *testing.T) {
	now := time.Unix(1000, 0)
	recs, live, runs, steps := richDashboardFixtures(now)

	snap := activeRunSnap{
		pagerSnap: pagerSnap{
			flags: map[string]bool{
				domain.DashboardSmoothSetting:               false,
				domain.DashboardExpandedCardSetting:         true,
				domain.DashboardActivePipelinesStripSetting: true,
			},
			settings: map[string]string{
				domain.DashboardTasksModeSetting:        domain.DashboardTasks,
				domain.DashboardAgentTasksSourceSetting: domain.DashboardAgentTaskRecords,
			},
			recs: recs,
			live: live,
		},
		runs:  runs,
		steps: steps,
	}

	p := newPage()
	p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)

	cases := []struct {
		name     string
		focus    func()
		wantText []string
	}{
		{
			name: "Agent Tasks",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Agents}, snap)
			},
			wantText: []string{
				"AGENT TASKS",
				"Ship universal expanded card",
				"Inspect dashboard sections and modal container",
				"Wired overlay and bindings",
				"Collapse",
			},
		},
		{
			name: "My Questions",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Questions}, snap)
			},
			wantText: []string{
				"MY QUESTIONS",
				"How does Dashboard card overlay stay single-system?",
				"Need one universal overlay with zero per-noun modal wrappers.",
				"Use a single data-driven renderer over board.Row",
			},
		},
		{
			name: "Tasks",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Tasks}, snap)
			},
			wantText: []string{
				"TASKS",
				"Polish universal card",
				"Include full task body, priority, due date",
				"Priority: high",
				"#ux",
			},
		},
		{
			name: "Lanes & Pipelines",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Flows}, snap)
			},
			wantText: []string{
				"LANES & PIPELINES",
				"Release Queue",
				"Build & Sign",
			},
		},
		{
			name: "Prompts",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Prompts}, snap)
			},
			wantText: []string{
				"PROMPTS",
				"Architecture Audit",
				"Audit all changed files for Constitutional Laws",
				"engineering",
				"#audit",
			},
		},
		{
			name: "Links",
			focus: func() {
				p.Do(page.Command{Name: "focus_list", Arg: board.Links}, snap)
			},
			wantText: []string{
				"LINKS",
				"Design Spec Doc",
				"https://ofam.dev/docs/universal-card",
				"Single-system overlay architecture notes.",
			},
		},
		{
			name: "Active Releases & Pipelines top strip",
			focus: func() {
				p.Do(page.Select{Index: 1}, snap) // Stop 0 is gauges, stop 1 is first active flow
			},
			wantText: []string{
				"ACTIVE RELEASES & PIPELINES",
				"Release Train",
				"RELEASE",
				"feat/dashboard-universal-expanded-card",
				"Build & Sign",
				"Merge (1.2s)",
				"Test (4.3s)",
				"2/4",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p.closeExpandedCard()
			tc.focus()
			p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)

			fBefore := p.Facts(snap)
			if fBefore.Guards["dashExpandable"] != "true" {
				t.Fatalf("%s: expected dashExpandable=true before expand, got guards=%+v", tc.name, fBefore.Guards)
			}

			// Press space (bound to expand_card command).
			p.Do(page.Command{Name: "expand_card"}, snap)
			if !p.cardOpen {
				t.Fatalf("%s: expected cardOpen=true after expand_card", tc.name)
			}
			fOpen := p.Facts(snap)
			if fOpen.Guards["dashCardExpanded"] != "true" || fOpen.Extra["nestedNav"] != "true" {
				t.Fatalf("%s: expected dashCardExpanded=true & nestedNav=true, got guards=%+v extra=%+v", tc.name, fOpen.Guards, fOpen.Extra)
			}

			scr, text := renderFrame(p, snap, 140, 40)
			for _, want := range tc.wantText {
				if !strings.Contains(text, want) {
					t.Errorf("%s: expanded card missing %q:\n%s", tc.name, want, text)
				}
			}
			if !findHits(scr, 140, 40, sheet.ZoneCardBackdrop)["backdrop"] {
				t.Errorf("%s: missing backdrop hit zone", tc.name)
			}
			if !findHits(scr, 140, 40, sheet.ZoneCardModal)["card"] {
				t.Errorf("%s: missing card modal hit zone", tc.name)
			}
			if !findHits(scr, 140, 40, sheet.ZoneDo)["collapse_card"] {
				t.Errorf("%s: missing clickable Collapse pill hit zone", tc.name)
			}

			// Collapse cleanly via space (collapse_card).
			p.Do(page.Command{Name: "collapse_card"}, snap)
			if p.cardOpen {
				t.Fatalf("%s: expected cardOpen=false after collapse_card", tc.name)
			}
		})
	}
}

func TestExpandedCardScrollingAndDismissal(t *testing.T) {
	var bodyLines []board.Line
	for i := range 40 {
		bodyLines = append(bodyLines, board.Line{Text: fmt.Sprintf("Detailed paragraph line %02d for scrolling verification", i+1)})
	}
	p := newPage()
	p.view.W, p.view.H, p.view.Hidden = 120, 26, true
	p.view.Section = board.Questions
	p.view.Board = &board.Board{
		Sections: []board.Section{{
			ID: board.Questions, Title: "My questions", Tone: "violet", Filter: board.All,
			Filters: []board.Filter{{ID: board.All, Label: "All", Count: 1}},
			Rows: []board.Row{{
				Record: domain.Record{Kind: "question", ID: "q-scroll", Props: map[string]any{"title": "Scrollable Question"}},
				Title:  "Scrollable Question",
				Status: "answered",
				Tone:   "emerald",
				Glyph:  "✓",
				Share:  -1,
				Body:   bodyLines,
				Dots:   []domain.DotSpec{{Ref: domain.Ref{Kind: "document", ID: "doc-1"}, Kind: "document", Glyph: "o", Label: "Spec doc"}},
				Style:  render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1},
			}},
		}},
	}
	p.view = p.view.Arranged()
	snap := viewSnap{flags: map[string]bool{domain.DashboardExpandedCardSetting: true}}

	// Clicking the subtle ▶ expand affordance opens the card.
	scr0, _ := renderFrame(p, snap, 120, 26)
	if !findHits(scr0, 120, 26, sheet.ZoneExpand)[board.Questions] {
		t.Fatalf("expected ZoneExpand hit on focused expandable row")
	}
	p.Do(page.Click{Kind: sheet.ZoneExpand, ID: board.Questions, Index: 0}, snap)
	if !p.cardOpen {
		t.Fatalf("expected cardOpen=true after clicking ZoneExpand")
	}
	_, topText := renderFrame(p, snap, 120, 26)
	if !strings.Contains(topText, "Detailed paragraph line 01") || !strings.Contains(topText, "LINKED DOTS") {
		t.Fatalf("expected top line and linked dots in expanded card:\n%s", topText)
	}
	if p.cardMaxScroll <= 0 {
		t.Fatalf("expected cardMaxScroll > 0 for 40 body lines, got %d", p.cardMaxScroll)
	}

	// j / k scrolling via page.Select moves cardScroll without moving Dashboard focus.
	p.Do(page.Select{Index: 10}, snap)
	if p.cardScroll != 10 {
		t.Fatalf("cardScroll = %d, want 10", p.cardScroll)
	}
	_, scrolledText := renderFrame(p, snap, 120, 26)
	if !strings.Contains(scrolledText, "Detailed paragraph line 11") {
		t.Fatalf("expected scrolled content to show line 11:\n%s", scrolledText)
	}
	p.Do(page.Select{Index: 0}, snap)
	if p.cardScroll != 0 {
		t.Fatalf("cardScroll = %d, want 0 after scrolling back up", p.cardScroll)
	}

	// Wheel scrolling moves cardScroll.
	p.Do(page.Wheel{Delta: 5}, snap)
	if p.cardScroll != 5 {
		t.Fatalf("cardScroll = %d, want 5 after wheel", p.cardScroll)
	}

	// Clicking inside card background keeps it open; clicking backdrop closes it.
	p.Do(page.Click{Kind: sheet.ZoneCardModal, ID: "card"}, snap)
	if !p.cardOpen {
		t.Fatalf("clicking inside card should keep it open")
	}
	p.Do(page.Click{Kind: sheet.ZoneCardBackdrop, ID: "backdrop"}, snap)
	if p.cardOpen {
		t.Fatalf("clicking backdrop should close expanded card")
	}

	// esc closes cleanly without losing Dashboard row focus.
	p.Do(page.Command{Name: "expand_card"}, snap)
	if !p.cardOpen {
		t.Fatalf("expected cardOpen=true")
	}
	p.Do(page.Command{Name: "esc"}, snap)
	if p.cardOpen || p.view.Section != board.Questions {
		t.Fatalf("esc should close card and keep section=%q, got cardOpen=%v section=%q", board.Questions, p.cardOpen, p.view.Section)
	}

	// Clicking Collapse pill closes cleanly; Edit and Star emit expected effects.
	p.Do(page.Command{Name: "expand_card"}, snap)
	if effs := p.Do(page.Click{Kind: sheet.ZoneDo, ID: "edit_record"}, snap); len(effs) != 1 {
		t.Fatalf("edit_record click = %+v, want 1 Bound effect", effs)
	} else if b, ok := effs[0].(page.Bound); !ok || b.Action != "record.edit" {
		t.Fatalf("edit_record click = %#v, want record.edit", effs[0])
	}
	if effs := p.Do(page.Click{Kind: sheet.ZoneDo, ID: "star_record"}, snap); len(effs) != 1 {
		t.Fatalf("star_record click = %+v, want 1 Run effect", effs)
	} else if r, ok := effs[0].(page.Run); !ok || r.Action != "record.toggle_star" {
		t.Fatalf("star_record click = %#v, want record.toggle_star", effs[0])
	}
	p.Do(page.Click{Kind: sheet.ZoneDo, ID: "collapse_card"}, snap)
	if p.cardOpen {
		t.Fatalf("clicking collapse_card pill should close expanded card")
	}
}

func TestExpandedCardPreservesPanesChecklistsAndUpdateRow(t *testing.T) {
	now := time.Unix(1000, 0)
	recs := []domain.Record{
		{Kind: "checklist", ID: "cl-1", Props: map[string]any{"title": "Launch Checklist"}},
		{Kind: "checklist_item", ID: "ci-1", Props: map[string]any{"title": "Verify build", "checklistId": "cl-1", "state": "open"}},
	}
	live := []domain.Record{
		{Kind: "pane", ID: "pane-1", CreatedAt: now, Props: map[string]any{"title": "Claude Worker", "runStatus": "working"}},
	}
	snap := activeRunSnap{
		pagerSnap: pagerSnap{
			flags: map[string]bool{
				domain.DashboardSmoothSetting:       false,
				domain.DashboardUpdateBadgeSetting:  true,
				domain.DashboardExpandedCardSetting: true,
			},
			settings: map[string]string{
				domain.DashboardTasksModeSetting: domain.DashboardChecklists,
			},
			recs: recs,
			live: live,
		},
		update: page.PendingUpdate{
			Available:        true,
			ClientOutdated:   true,
			RunningVersion:   "v0.3.438",
			InstalledVersion: "v0.3.439",
			Versions:         []string{"v0.3.439"},
		},
	}

	p := newPage()
	p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)

	// 1. Update row keeps dashUpdate and does NOT set dashExpandable.
	p.Do(page.Select{Index: 1}, snap)
	if !p.view.OnUpdate {
		t.Fatalf("expected OnUpdate=true")
	}
	uf := p.Facts(snap)
	if uf.Guards["dashUpdate"] != "true" || uf.Guards["dashExpandable"] != "" {
		t.Fatalf("Update row guards = %+v, want dashUpdate=true and no dashExpandable", uf.Guards)
	}
	p.Do(page.Command{Name: "expand_card"}, snap)
	if p.cardOpen {
		t.Fatalf("Update row must NOT open universal expanded card")
	}

	// 2. Panes section keeps minor.pane space -> pane.toggle_expand untouched.
	p.Do(page.Command{Name: "focus_list", Arg: board.Panes}, snap)
	pf := p.Facts(snap)
	if pf.Guards["dashExpandable"] != "" {
		t.Fatalf("Panes row must NOT set dashExpandable, got %+v", pf.Guards)
	}
	p.Do(page.Command{Name: "expand_card"}, snap)
	if p.cardOpen {
		t.Fatalf("Panes row must NOT open universal expanded card")
	}

	// 3. Checklists root keeps dashList==checklists untouched.
	p.Do(page.Command{Name: "focus_list", Arg: board.Tasks}, snap)
	cf := p.Facts(snap)
	if cf.Guards["dashList"] != "checklists" || cf.Guards["dashExpandable"] != "" {
		t.Fatalf("Checklists root guards = %+v, want dashList=checklists and no dashExpandable", cf.Guards)
	}
	p.Do(page.Command{Name: "expand_card"}, snap)
	if p.cardOpen {
		t.Fatalf("Checklists root must NOT open universal expanded card")
	}

	// 4. Inside open Checklist keeps dashList==one & dashItem==true untouched.
	p.Do(Checklist("focused"), snap)
	p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snap)
	icf := p.Facts(snap)
	if icf.Guards["dashList"] != "one" || icf.Guards["dashExpandable"] != "" {
		t.Fatalf("Open checklist guards = %+v, want dashList=one and no dashExpandable", icf.Guards)
	}
	p.Do(page.Command{Name: "expand_card"}, snap)
	if p.cardOpen {
		t.Fatalf("Open checklist item must NOT open universal expanded card")
	}
}

func TestExpandedCardOptOutSettingDisablesOverlay(t *testing.T) {
	now := time.Unix(1000, 0)
	recs, live, runs, steps := richDashboardFixtures(now)
	snapOff := activeRunSnap{
		pagerSnap: pagerSnap{
			flags: map[string]bool{
				domain.DashboardSmoothSetting:       false,
				domain.DashboardExpandedCardSetting: false,
			},
			recs: recs,
			live: live,
		},
		runs:  runs,
		steps: steps,
	}

	p := newPage()
	p.Do(page.Settle{W: 140, H: 40, Scrolloff: 3}, snapOff)
	p.Do(page.Command{Name: "focus_list", Arg: board.Questions}, snapOff)

	f := p.Facts(snapOff)
	if f.Guards["dashExpandable"] != "" {
		t.Fatalf("opt-out must not advertise dashExpandable, got %+v", f.Guards)
	}
	p.Do(page.Command{Name: "expand_card"}, snapOff)
	if p.cardOpen {
		t.Fatalf("opt-out ui.dashboard_expanded_card=false must prevent opening expanded card")
	}
	scr, _ := renderFrame(p, snapOff, 140, 40)
	if len(findHits(scr, 140, 40, sheet.ZoneExpand)) > 0 {
		t.Fatalf("opt-out ui.dashboard_expanded_card=false must hide ▶ expand affordance")
	}
}
