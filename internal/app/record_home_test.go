package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Enter on a record goes to the page that its noun names and puts the focus on it there, also
// when the record is done, archived, inside a folded parent or hidden by the page's filter.
func TestEnterOpensARecordWhereItIsWorkedOn(t *testing.T) {
	u := newHub(t, 160, 44)
	u.mux.add("pane-a", "Alpha", "", "idle")
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"task", "task-top", map[string]any{"title": "Shop"}},
		{"task", "task-kid", map[string]any{"title": "Cart", "parentId": "task-top", "status": "done"}},
		{"turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "Make the cart.", "response": "Made."}},
		{"turn", "turn-2", map[string]any{"paneId": "pane-a", "prompt": "Now the tax.", "response": "Done."}},
		{"question", "ques-1", map[string]any{"title": "Ship it today?", "status": "answered", "direction": "from_agent", "paneId": "pane-a"}},
		{"decision", "dec-1", map[string]any{"title": "Which tax?", "status": "answered", "choices": []any{"Old", "New"}, "answer": "New"}},
		{"question", "ques-2", map[string]any{"title": "Why two taxes?", "status": "answered", "direction": "from_user", "answer": "Because."}},
		{"lane", "lane-1", map[string]any{"title": "Cart lane", "taskId": "task-kid", "laneStatus": "done"}},
		{"lane", "lane-2", map[string]any{"title": "Loose lane", "laneStatus": "running"}},
		{"message", "msg-1", map[string]any{"title": "Ping", "paneId": "pane-a", "turnId": "turn-1"}},
		{"page", "pg-1", map[string]any{"title": "Notes", "pageKind": "markdown", "body": "# Notes\n\nSee Nightly for the run."}},
		{"repo", "repo-1", map[string]any{"title": "shop", "path": "/tmp/shop"}},
		{"worktree", "wt-1", map[string]any{"title": "cart", "repoId": "repo-1", "branch": "feat/cart", "path": "/tmp/shop-cart", "merged": true}},
		{"checklist", "cl-1", map[string]any{"title": "Release"}},
		{"checklist_item", "cli-1", map[string]any{"title": "Tag it", "checklistId": "cl-1", "state": "done"}},
		{"schedule", "sch-1", map[string]any{"title": "Nightly", "enabled": false}},
		{"prompt", "prm-1", map[string]any{"title": "Review", "body": "Review this."}},
	} {
		u.add(r.kind, r.id, r.props)
	}
	ctx := context.Background()
	if _, err := u.st.SetProperty(ctx, domain.Ref{Kind: "task", ID: "task-kid"}, "archiveStatus", "archived"); err != nil {
		t.Fatal(err)
	}
	first := func(kind string) domain.Record {
		t.Helper()
		recs, err := u.st.List(ctx, domain.Query{Kind: kind, Limit: 50, IncludeArchived: true})
		if err != nil || len(recs) == 0 {
			t.Fatalf("no %s to open: %v", kind, err)
		}
		return recs[len(recs)-1]
	}
	for _, c := range []struct {
		ref  domain.Ref
		page pageID
	}{
		{domain.Ref{Kind: "task", ID: "task-kid"}, pageTasks},
		{domain.Ref{Kind: "turn", ID: "turn-1"}, pageByPane},
		{domain.Ref{Kind: "pane", ID: "pane-a"}, pageByPane},
		{domain.Ref{Kind: "question", ID: "ques-1"}, pageQuestions},
		{domain.Ref{Kind: "decision", ID: "dec-1"}, pageQuestions},
		{domain.Ref{Kind: "question", ID: "ques-2"}, pageMyQuestions},
		{domain.Ref{Kind: "lane", ID: "lane-1"}, pageTasks},
		{domain.Ref{Kind: "lane", ID: "lane-2"}, pageLanes},
		{domain.Ref{Kind: "message", ID: "msg-1"}, pageByPane},
		{domain.Ref{Kind: "page", ID: "pg-1"}, pageCustom},
		{domain.Ref{Kind: "worktree", ID: "wt-1"}, pageWorktrees},
		{domain.Ref{Kind: "repo", ID: "repo-1"}, pageRepos},
		{domain.Ref{Kind: "checklist", ID: "cl-1"}, pageChecklists},
		{domain.Ref{Kind: "checklist_item", ID: "cli-1"}, pageChecklists},
		{domain.Ref{Kind: "schedule", ID: "sch-1"}, pageSchedules},
		{domain.Ref{Kind: "prompt", ID: "prm-1"}, pagePrompts},
		{first("change").Ref(), pageWhatsNew},
		{first("pipeline").Ref(), pagePipelines},
		{first("step").Ref(), pagePipelines},
		{first("setting").Ref(), pageConfig},
		{first("binding").Ref(), pageConfig},
		{first("mode").Ref(), pageConfig},
		{first("theme").Ref(), pageConfig},
		{first("profile").Ref(), pageConfig},
	} {
		u.a.refreshCacheIfNeeded()
		u.press("g", "7") // from the Data page each time
		rec, ok := u.a.recordFor(c.ref)
		if !ok {
			t.Fatalf("no record %s", c.ref)
		}
		u.a.deepLinkRecord(rec)
		f, _ := u.a.hostedFacts()
		if u.a.ui.page != c.page || !focusIsOn(f, rec) {
			t.Errorf("%s: on page %q with the focus on %s, want page %q and the focus on it · %s", c.ref, u.a.ui.page, f.Focused.Ref(), c.page, u.a.ui.statusMsg)
			continue
		}
		if c.ref.Kind != "pane" && f.Focused.Ref() == c.ref {
			u.a.deepLinkRecord(rec)
			if u.a.ui.page != pageShow {
				t.Errorf("%s: enter on the record at its home opens it as itself, got page %q", c.ref, u.a.ui.page)
			}
		}
	}

	// A noun that names no page opens as itself, and so does every other noun with the setting off.
	u.add("document", "doc-1", map[string]any{"title": "Notes"})
	doc, _ := u.st.Get(ctx, domain.Ref{Kind: "document", ID: "doc-1"})
	u.a.deepLinkRecord(doc)
	if u.a.ui.page != pageShow {
		t.Errorf("a document opens as itself, got page %q", u.a.ui.page)
	}
	// A noun can name a custom page, which opens at the line that names the record.
	u.set("noun", "schedule", domain.OpensOnProp, domain.HomeCustomPrefix+"pg-1 schedules")
	u.a.refreshCacheIfNeeded()
	sch, _ := u.st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sch-1"})
	u.a.deepLinkRecord(sch)
	if f, _ := u.a.hostedFacts(); u.a.ui.page != pageCustom || f.Focused.ID != "pg-1" || !focusIsOn(f, sch) {
		t.Errorf("a schedule that opens on a custom page: page %q · %s", u.a.ui.page, u.a.ui.statusMsg)
	}
	u.set("setting", domain.EnterOpensHomeSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	wt, _ := u.st.Get(ctx, domain.Ref{Kind: "worktree", ID: "wt-1"})
	task, _ := u.st.Get(ctx, domain.Ref{Kind: "task", ID: "task-top"})
	u.a.deepLinkRecord(wt)
	onShow := u.a.ui.page == pageShow
	u.a.deepLinkRecord(task)
	if !onShow || u.a.ui.page != pageTasks {
		t.Errorf("setting off: a worktree opens as itself (%v) and a task on Tasks (page %q)", onShow, u.a.ui.page)
	}
}

func TestPageOpenSkipsHistoryForHubAsks(t *testing.T) {
	u := newHub(t, 160, 44)
	u.add("question", "mine", map[string]any{"title": "How?", "direction": "from_user"})
	u.add("decision", "choice", map[string]any{"title": "Which?"})
	u.a.refreshCacheIfNeeded()
	_, before := u.a.trail.keep()
	check := func(ref domain.Ref, want pageID) {
		t.Helper()
		u.a.openFromPage(page.Open{Ref: ref, NoHistory: true})
		if got := u.a.ui.currentPage(); got != want {
			t.Fatalf("opening %s landed on %s, want %s", ref, got, want)
		}
		if _, after := u.a.trail.keep(); after != before {
			t.Fatalf("opening %s changed history from %d to %d", ref, before, after)
		}
	}
	check(domain.Ref{Kind: "question", ID: "mine"}, pageMyQuestions)
	check(domain.Ref{Kind: "decision", ID: "choice"}, pageQuestions)
}

func TestFocusedRecordEnterFallback(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageData, dotsOwner)
	facts := h.a.currentFacts()
	match := h.a.keymap.Feed("enter", facts)
	if !match.Matched || match.Binding.Action != "record.open" {
		t.Fatalf("focused record Enter resolved to %q", match.Binding.Action)
	}
	h.a.executeBoundAction(match.Binding.Action, match.Binding.Args)
	if rec, _ := h.a.focusedRecord(); h.a.ui.currentPage() != pageTasks || rec.Ref() != dotsOwner {
		t.Fatalf("on %s with %s, want %s on Tasks", h.a.ui.currentPage(), rec.Ref(), dotsOwner)
	}
	facts.FocusedKind, facts.MinorModes = "pane", []string{"minor.pane"}
	if got := h.a.keymap.Feed("enter", facts); got.Binding.Action != "record.open" {
		t.Fatalf("Enter on a pane without its terminal resolved to %q", got.Binding.Action)
	}
	facts.TermVisible = true
	if got := h.a.keymap.Feed("enter", facts); got.Binding.Action != "pane.attach" {
		t.Fatalf("pane Enter resolved to %q", got.Binding.Action)
	}
	facts.DotFocused = true
	if got := h.a.keymap.Feed("enter", facts); got.Binding.Action != "dot.open" {
		t.Fatalf("dot Enter resolved to %q", got.Binding.Action)
	}
}
