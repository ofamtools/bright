package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func typeOmni(u *hubUI, text string) {
	for _, r := range text {
		u.a.handleKey(keymap.Key{Name: string(r), Rune: r})
	}
}

func TestDashboardOmniComposerRoutesInlineTagsAndSlashModals(t *testing.T) {
	u := newHub(t, 160, 48)
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Ask #ask:medium")

	// Seed a custom #profile tag program so #agent #omp-fast selects its profileId.
	if _, err := u.st.Create(t.Context(), "tag", "tag-omp-fast", map[string]any{
		"name":      "omp-fast",
		"strip":     true,
		"profileId": "prof-omp-fast",
	}); err != nil {
		t.Fatal(err)
	}
	u.a.reloadCache()

	submit := func(text string) {
		t.Helper()
		u.press("i")
		if u.a.inputMode() != "insert" {
			t.Fatalf("expected insert mode after pressing i on Dashboard, got %q", u.a.inputMode())
		}
		typeOmni(u, text)
		u.press("enter")
		u.screen()
	}

	// 1. #task creates a task silently with NO modal.
	submit("#task write dashboard omni tests")
	if u.a.ui.hasOverlay() {
		t.Fatalf("#task opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	tasks, err := u.st.List(t.Context(), domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tasks, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "write dashboard omni tests")
	}) {
		t.Fatalf("#task did not create expected task; got %d tasks", len(tasks))
	}

	// 2. #queue:ready creates a queued task tagged queue:ready silently with NO modal.
	submit("#queue:ready ship release polish")
	if u.a.ui.hasOverlay() {
		t.Fatalf("#queue:ready opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	tasks, err = u.st.List(t.Context(), domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tasks, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "ship release polish") && domain.HasTagName(r.Tags(), "queue:ready")
	}) {
		t.Fatalf("#queue:ready did not create task tagged queue:ready; tasks=%+v", tasks)
	}

	// 3. #ask:medium creates my_question with size=medium silently with NO modal.
	submit("#ask:medium how does tag routing work?")
	if u.a.ui.hasOverlay() {
		t.Fatalf("#ask:medium opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	questions, err := u.st.List(t.Context(), domain.Query{Kind: "question"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(questions, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "how does tag routing work?") &&
			r.StringProp("questionKind") == "my_question" &&
			r.StringProp("direction") == "from_user" &&
			r.StringProp("size") == "medium"
	}) {
		t.Fatalf("#ask:medium did not create my_question with size=medium; questions=%+v", questions)
	}

	// 4. #agent with #omp-fast creates agent_task with profileId silently with NO modal.
	submit("#agent #omp-fast audit keyboard bindings")
	if u.a.ui.hasOverlay() {
		t.Fatalf("#agent opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	agentTasks, err := u.st.List(t.Context(), domain.Query{Kind: "agent_task"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(agentTasks, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "audit keyboard bindings") && r.StringProp("profileId") == "prof-omp-fast"
	}) {
		t.Fatalf("#agent did not create agent_task with profileId; agentTasks=%+v", agentTasks)
	}

	// 5. #handoff creates singleUse handoff silently with NO modal.
	submit("#handoff pass verified branch to release queue")
	if u.a.ui.hasOverlay() {
		t.Fatalf("#handoff opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	handoffs, err := u.st.List(t.Context(), domain.Query{Kind: "handoff"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(handoffs, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "pass verified branch to release queue") && r.StringProp("usageMode") == domain.HandoffUsageSingleUse
	}) {
		t.Fatalf("#handoff did not create singleUse handoff; handoffs=%+v", handoffs)
	}

	// 6. /tasks opens the existing overlayTasks modal; Esc snaps back cleanly.
	submit("/tasks")
	if !u.a.ui.tasksModalOpen() {
		t.Fatalf("/tasks did not open overlayTasks modal (overlay=%q)", u.a.ui.currentOverlay())
	}
	// Close the form dialog cleanly back to Dashboard (form starts in insert mode on its first field).
	for range 3 {
		if !u.a.ui.hasOverlay() {
			break
		}
		u.press("esc")
		u.screen()
	}
	if u.a.ui.hasOverlay() {
		t.Fatalf("expected form dialog to close on Esc, still open: %q", u.a.ui.currentOverlay())
	}
	if u.a.ui.tasksModalOpen() || !u.a.ui.onPage(pageDashboard) {
		t.Fatalf("Esc did not snap back to Dashboard (overlay=%q page=%q)", u.a.ui.currentOverlay(), u.a.ui.currentPage())
	}

	// 7. /new <noun> autocompletes every noun in the live registry and `/new agent_profile` opens its form dialog.
	u.press("i")
	typeOmni(u, "/new ")
	if !u.a.prefixes.isActive() {
		t.Fatalf("expected /new sigil autocomplete popup to open")
	}
	_, items, _, _ := u.a.prefixes.snapshot()
	labels := make([]string, 0, len(items))
	for _, it := range items {
		labels = append(labels, it.label)
	}
	for _, want := range []string{"/new agent_profile", "/new tag", "/new theme", "/new prompt", "/new rule", "/new schedule", "/new pipeline", "/new binding", "/new setting", "/new handoff", "/new task", "/new pane", "/new page"} {
		if !slices.Contains(labels, want) {
			t.Errorf("/new autocomplete missing %q (got %v)", want, labels)
		}
	}
	typeOmni(u, "agent_profile")
	u.press("enter")
	u.screen()
	fp, ok := u.a.over.activeFormPage()
	if !ok || u.a.ui.currentOverlay() != overlayForm {
		t.Fatalf("/new agent_profile did not open form dialog (overlay=%q)", u.a.ui.currentOverlay())
	}
	if !strings.Contains(strings.ToLower(fp.Record().Title()), "profile") {
		t.Fatalf("/new agent_profile opened form for %q, want profile", fp.Record().Title())
	}
	// Close the form dialog cleanly back to Dashboard (form starts in insert mode on its first field).
	for range 3 {
		if !u.a.ui.hasOverlay() {
			break
		}
		u.press("esc")
		u.screen()
	}
	if u.a.ui.hasOverlay() {
		t.Fatalf("expected form dialog to close on Esc, still open: %q", u.a.ui.currentOverlay())
	}

	// 8. /usage opens Usage page; /unread opens Feed filtered to unread.
	submit("/usage")
	if !u.a.ui.onPage(pageUsage) {
		t.Fatalf("/usage landed on %q, want %q", u.a.ui.currentPage(), pageUsage)
	}
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.screen()
	submit("/unread")
	if !u.a.ui.onPage(pageFeed) || u.a.feedFacts().Extra["unread"] != "true" {
		t.Fatalf("/unread landed on page=%q unread=%q, want feed with unread=true", u.a.ui.currentPage(), u.a.feedFacts().Extra["unread"])
	}
}

func TestDashboardOmniFocusOnOpenSetting(t *testing.T) {
	u := newHub(t, 160, 44)
	u.set("setting", domain.DashboardOmniFocusOnOpenSetting, "value", true)
	u.a.refreshCacheIfNeeded()

	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if u.a.inputMode() != "insert" {
		t.Fatalf("expected insert mode when ui.dashboard_omni_focus_on_open=true, got %q", u.a.inputMode())
	}
	f, _ := u.a.factsOf(pageDashboard)
	if f.Extra["composerEditing"] != "true" {
		t.Fatalf("expected composerEditing=true, got %+v", f.Extra)
	}
}
