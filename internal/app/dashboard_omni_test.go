package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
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

	// 6. /tasks opens the existing overlayTasks modal; Esc closes it and auto-returns to composer in Insert mode.
	submit("/tasks")
	if !u.a.ui.tasksModalOpen() {
		t.Fatalf("/tasks did not open overlayTasks modal (overlay=%q)", u.a.ui.currentOverlay())
	}
	for range 3 {
		if !u.a.ui.hasOverlay() {
			break
		}
		u.press("esc")
		u.screen()
	}
	if u.a.ui.hasOverlay() {
		t.Fatalf("expected tasks modal to close on Esc, still open: %q", u.a.ui.currentOverlay())
	}
	if u.a.ui.tasksModalOpen() || !u.a.ui.onPage(pageDashboard) {
		t.Fatalf("Esc did not snap back to Dashboard (overlay=%q page=%q)", u.a.ui.currentOverlay(), u.a.ui.currentPage())
	}
	if u.a.inputMode() != "insert" || !u.a.dashboardComposerEditing() {
		t.Fatalf("expected Esc from /tasks modal to auto-return to composer in insert mode (mode=%q editing=%v)", u.a.inputMode(), u.a.dashboardComposerEditing())
	}

	// 7. /new <noun> autocompletes every noun in the live registry and `/new agent_profile` opens its form dialog.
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
	// Close the form dialog cleanly back to Dashboard (auto-returns to composer in insert mode).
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
	if !u.a.dashboardComposerEditing() {
		t.Fatalf("expected form Esc to auto-return to composer in insert mode")
	}

	// 8. /usage opens Usage in reusable overlayPage modal over Dashboard; /unread opens Unread Feed modal.
	typeOmni(u, "/usage")
	u.press("enter")
	u.screen()
	if !u.a.ui.onPage(pageDashboard) || u.a.ui.currentOverlay() != overlayPage || u.a.ui.modalPage() != pageUsage {
		t.Fatalf("/usage = page=%q overlay=%q modalPage=%q, want dashboard/page/usage", u.a.ui.currentPage(), u.a.ui.currentOverlay(), u.a.ui.modalPage())
	}
	u.press("esc")
	u.screen()
	if u.a.ui.hasOverlay() || !u.a.dashboardComposerEditing() {
		t.Fatalf("Esc from /usage modal did not auto-return to composer: overlay=%q editing=%v", u.a.ui.currentOverlay(), u.a.dashboardComposerEditing())
	}

	typeOmni(u, "/unread")
	u.press("enter")
	u.screen()
	if !u.a.ui.onPage(pageDashboard) || u.a.ui.currentOverlay() != overlayPage || u.a.ui.modalPage() != pageFeed || u.a.feedFacts().Extra["unread"] != "true" {
		t.Fatalf("/unread = page=%q overlay=%q modalPage=%q unread=%q", u.a.ui.currentPage(), u.a.ui.currentOverlay(), u.a.ui.modalPage(), u.a.feedFacts().Extra["unread"])
	}
}

func TestDashboardOmniComposerPolish(t *testing.T) {
	u := newHub(t, 160, 48)

	// 1. Global ctrl+k jumps from any non-Dashboard page straight to Dashboard Omni-Composer in Insert mode.
	u.a.switchPage(pageConfig)
	u.screen()
	if !u.a.ui.onPage(pageConfig) {
		t.Fatalf("expected config page, got %q", u.a.ui.currentPage())
	}
	u.press("ctrl+k")
	u.screen()
	if !u.a.ui.onPage(pageDashboard) || u.a.inputMode() != "insert" || !u.a.dashboardComposerEditing() {
		t.Fatalf("ctrl+k from Config = page=%q mode=%q editing=%v, want dashboard/insert/true", u.a.ui.currentPage(), u.a.inputMode(), u.a.dashboardComposerEditing())
	}

	// Also works from pageTasks.
	u.press("esc")
	u.a.switchPage(pageTasks)
	u.screen()
	u.press("ctrl+k")
	u.screen()
	if !u.a.ui.onPage(pageDashboard) || !u.a.dashboardComposerEditing() {
		t.Fatalf("ctrl+k from Tasks failed: page=%q editing=%v", u.a.ui.currentPage(), u.a.dashboardComposerEditing())
	}

	// 2. Autocomplete popup anchors directly underneath the rendered ComposerRect.
	compRect := u.a.dashboardComposerScreenRect()
	if compRect.W < 48 || compRect.H != 6 {
		t.Fatalf("unexpected dashboard ComposerRect: %+v (want W>=48, H=6 for 4-line default)", compRect)
	}
	typeOmni(u, "/")
	if !u.a.prefixes.isActive() {
		t.Fatalf("expected / autocomplete popup active")
	}
	_, items, _, _ := u.a.prefixes.snapshot()
	popupRect := u.a.inputPrefixPopupRect(160, 48, len(items))
	if popupRect.X != compRect.X || popupRect.Y != compRect.Y+compRect.H || popupRect.W != compRect.W {
		t.Fatalf("autocomplete popup rect %+v not anchored directly under composer %+v", popupRect, compRect)
	}
	u.press("esc") // dismiss popup
	u.press("ctrl+u")

	// 3. /profiles opens the Profiles picker modal; Esc auto-returns to composer in Insert mode.
	if _, err := u.st.Create(t.Context(), "profile", "prof-fast", map[string]any{
		"title": "Fast Claude", "harness": "claude", "model": "sonnet", "effort": "medium",
	}); err != nil {
		t.Fatal(err)
	}
	u.a.reloadCache()
	typeOmni(u, "/profiles")
	u.press("enter")
	u.screen()
	if u.a.ui.currentOverlay() != overlayPicker || !u.a.ui.onPage(pageDashboard) {
		t.Fatalf("/profiles = page=%q overlay=%q, want dashboard/picker", u.a.ui.currentPage(), u.a.ui.currentOverlay())
	}
	for range 3 {
		if !u.a.ui.hasOverlay() {
			break
		}
		u.press("esc")
		u.screen()
	}
	if u.a.ui.hasOverlay() || !u.a.dashboardComposerEditing() {
		t.Fatalf("Esc from /profiles did not auto-return to composer: overlay=%q editing=%v", u.a.ui.currentOverlay(), u.a.dashboardComposerEditing())
	}

	// 4. Deeplink from an Omni-opened modal clears auto-return and navigates away cleanly.
	typeOmni(u, "/usage")
	u.press("enter")
	u.screen()
	if u.a.ui.currentOverlay() != overlayPage || u.a.ui.modalPage() != pageUsage {
		t.Fatalf("expected overlayPage/usage, got %q/%q", u.a.ui.currentOverlay(), u.a.ui.modalPage())
	}
	u.a.openFromPage(page.Open{Ref: domain.Ref{Kind: "profile", ID: "prof-fast"}})
	u.screen()
	if u.a.ui.hasOverlay() || u.a.ui.onPage(pageDashboard) || u.a.ui.omniReturn() {
		t.Fatalf("deeplink did not close modal and navigate away: page=%q overlay=%q omniReturn=%v", u.a.ui.currentPage(), u.a.ui.currentOverlay(), u.a.ui.omniReturn())
	}

	// 5. #re: autocompletes agent panes ordered strictly from most recently replied to oldest,
	// and submitting #re:<pane> routes the reply directly to that pane with no modal.
	now := time.Now().UTC()
	seedPane := func(id, title, harness string, updatedAt time.Time) {
		if _, err := u.st.Upsert(t.Context(), "pane", id, map[string]any{
			"title": title, "harness": harness, "model": "opus",
		}); err != nil {
			t.Fatal(err)
		}
		ts := updatedAt.Format(time.RFC3339Nano)
		if _, err := u.st.Patch(t.Context(), domain.Ref{Kind: "pane", ID: id}, map[string]any{
			"createdAt": ts, "updatedAt": ts,
		}); err != nil {
			t.Fatal(err)
		}
		u.mux.panes = append(u.mux.panes, mux.PaneInfo{
			ID: id, Title: title, Harness: harness, Model: "opus",
			Status: "running", Alive: true, StartedAt: updatedAt, LastOutput: updatedAt,
		})
	}
	seedTurn := func(id, paneID string, replyAt time.Time) {
		ts := replyAt.Format(time.RFC3339Nano)
		if _, err := u.st.Upsert(t.Context(), "turn", id, map[string]any{
			"paneId": paneID, "prompt": "hi", "response": "done", "status": "done", "respondedAt": ts,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := u.st.Patch(t.Context(), domain.Ref{Kind: "turn", ID: id}, map[string]any{
			"createdAt": ts, "updatedAt": ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seedPane("pane-old", "Old Agent", "claude", now.Add(-40*time.Minute))
	seedPane("pane-mid", "Mid Agent", "codex", now.Add(-20*time.Minute))
	seedPane("pane-new", "Newest Agent", "gemini", now.Add(-2*time.Minute))
	seedPane("pane-noturn", "Quiet Agent", "claude", now.Add(-60*time.Minute))
	seedTurn("turn-old", "pane-old", now.Add(-30*time.Minute))
	seedTurn("turn-mid", "pane-mid", now.Add(-10*time.Minute))
	seedTurn("turn-new", "pane-new", now.Add(-1*time.Minute))
	u.a.reloadCache()

	u.press("ctrl+k")
	u.screen()
	typeOmni(u, "#re:")
	if !u.a.prefixes.isActive() {
		t.Fatalf("expected #re: autocomplete popup active")
	}
	_, reItems, _, _ := u.a.prefixes.snapshot()
	gotOrder := make([]string, 0, len(reItems))
	gotInserts := make([]string, 0, len(reItems))
	for _, it := range reItems {
		gotOrder = append(gotOrder, it.label)
		gotInserts = append(gotInserts, it.insert)
	}
	wantTitles := []string{"Newest Agent", "Mid Agent", "Old Agent", "Quiet Agent"}
	if len(gotOrder) < len(wantTitles) || !slices.Equal(gotOrder[:len(wantTitles)], wantTitles) {
		t.Fatalf("#re: title order = %v, want prefix %v", gotOrder, wantTitles)
	}
	wantInserts := []string{"#re:newest-agent", "#re:mid-agent", "#re:old-agent", "#re:quiet-agent"}
	if len(gotInserts) < len(wantInserts) || !slices.Equal(gotInserts[:len(wantInserts)], wantInserts) {
		t.Fatalf("#re: slug inserts = %v, want prefix %v", gotInserts, wantInserts)
	}

	// Filtering #re: by pane title narrows directly to Mid Agent.
	typeOmni(u, "mid")
	_, filteredItems, _, _ := u.a.prefixes.snapshot()
	if len(filteredItems) == 0 || filteredItems[0].label != "Mid Agent" {
		t.Fatalf("#re:mid filter = %+v, want Mid Agent first", filteredItems)
	}

	// Accept completion (#re:mid-agent) and submit a direct reply to pane-mid.
	u.press("enter")
	typeOmni(u, " ship the polish")
	u.press("enter")
	u.screen()
	if u.a.ui.hasOverlay() {
		t.Fatalf("#re: reply opened unexpected overlay %q", u.a.ui.currentOverlay())
	}
	if !slices.Contains(u.mux.sent, "pane-mid|ship the polish") {
		t.Fatalf("#re:pane-mid did not deliver reply to mux; sent=%v status=%q", u.mux.sent, u.a.ui.statusMsg)
	}
	turns, err := u.st.List(t.Context(), domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "pane-mid"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(turns, func(r domain.Record) bool {
		return strings.Contains(r.StringProp("prompt"), "ship the polish") && !strings.Contains(r.StringProp("prompt"), "#re:")
	}) {
		t.Fatalf("#re:pane-mid did not create reply turn on pane-mid; turns=%+v", turns)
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

func TestDashboardOmniTagProgramsSpawnPanesWithProfileRouting(t *testing.T) {
	u := newHub(t, 160, 48)
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Ask #ask:medium")

	// Seed #opus -> claude-opus and #astra -> codex-astra profile + tags, plus a custom spawnsPane tag and a plain tag.
	if _, err := u.st.Create(t.Context(), "profile", "codex-astra", map[string]any{
		"title":   "Codex · Astra 6.3",
		"harness": "codex",
		"model":   "astra-6.3",
		"effort":  "high",
	}); err != nil {
		t.Fatal(err)
	}
	for id, props := range map[string]map[string]any{
		"tag-opus": {
			"name": "opus", "strip": true, "profileId": "claude-opus", "description": "Use Claude Opus",
		},
		"tag-astra": {
			"name": "astra", "strip": true, "profileId": "codex-astra", "description": "Use Codex Astra 6.3",
		},
		"tag-ship-spawn": {
			"name": "shipit", "strip": true, "makes": "task", "spawnsPane": true, "description": "Create task and spawn agent",
		},
		"tag-zz-plain": {
			"name": "zz-plain", "description": "Plain tag without program",
		},
	} {
		if _, err := u.st.Create(t.Context(), "tag", id, props); err != nil {
			t.Fatal(err)
		}
	}
	u.a.reloadCache()

	submit := func(text string) {
		t.Helper()
		u.press("i")
		typeOmni(u, text)
		u.press("enter")
		u.screen()
	}

	// 1. #agent fix CI #opus creates agent_task AND spawns live pane with profileId=claude-opus and links paneId back.
	beforeSpawns := len(u.mux.spawned)
	submit("#agent fix CI #opus")
	if len(u.mux.spawned) != beforeSpawns+1 {
		_, items, _, active := u.a.prefixes.snapshot()
		f, _ := u.a.factsOf(pageDashboard)
		t.Fatalf("#agent spawned %d panes, want 1 (status=%q mode=%q editing=%v text=%q prefixActive=%v prefixItems=%+v)", len(u.mux.spawned)-beforeSpawns, u.a.ui.statusMsg, u.a.inputMode(), u.a.dashboardComposerEditing(), f.EditText, active, items)
	}
	agentSpawn := u.mux.spawned[len(u.mux.spawned)-1]
	if agentSpawn.Harness != "claude" || agentSpawn.Model != "opus" {
		t.Fatalf("#agent #opus spawn options = harness:%q model:%q, want claude/opus", agentSpawn.Harness, agentSpawn.Model)
	}
	if !strings.Contains(agentSpawn.InitialPrompt, "fix CI") {
		t.Fatalf("#agent prompt = %q, want 'fix CI'", agentSpawn.InitialPrompt)
	}
	agentTasks, err := u.st.List(t.Context(), domain.Query{Kind: "agent_task"})
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(agentTasks, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "fix CI")
	})
	if idx < 0 {
		t.Fatalf("#agent did not create agent_task; got %+v", agentTasks)
	}
	at := agentTasks[idx]
	if at.StringProp("profileId") != "claude-opus" {
		t.Errorf("agent_task profileId = %q, want claude-opus", at.StringProp("profileId"))
	}
	if at.StringProp("paneId") == "" {
		t.Fatalf("agent_task paneId not back-linked: %+v", at.Props)
	}
	paneRec, err := u.st.Get(t.Context(), domain.Ref{Kind: "pane", ID: at.StringProp("paneId")})
	if err != nil {
		t.Fatalf("spawned pane %q missing from store: %v", at.StringProp("paneId"), err)
	}
	if paneRec.StringProp("profileId") != "claude-opus" {
		t.Errorf("spawned pane profileId = %q, want claude-opus", paneRec.StringProp("profileId"))
	}
	if rels, err := u.st.Related(t.Context(), at.Ref(), "works_on"); err != nil || len(rels) == 0 {
		t.Errorf("expected works_on relation between pane and agent_task, got rels=%+v err=%v", rels, err)
	}

	// 2. #ask:medium why is CI slow? #astra creates my_question (size=medium) AND spawns pane with codex-astra + depth framing.
	beforeSpawns = len(u.mux.spawned)
	submit("#ask:medium why is CI slow? #astra")
	if len(u.mux.spawned) != beforeSpawns+1 {
		t.Fatalf("#ask:medium spawned %d panes, want 1", len(u.mux.spawned)-beforeSpawns)
	}
	askSpawn := u.mux.spawned[len(u.mux.spawned)-1]
	if askSpawn.Harness != "codex" || askSpawn.Model != "astra-6.3" {
		t.Fatalf("#ask:medium #astra spawn options = harness:%q model:%q, want codex/astra-6.3", askSpawn.Harness, askSpawn.Model)
	}
	if !strings.Contains(askSpawn.InitialPrompt, "why is CI slow?") || !strings.Contains(askSpawn.InitialPrompt, "Read-only question") || !strings.Contains(askSpawn.InitialPrompt, "structured answer") {
		t.Fatalf("#ask:medium prompt missing depth framing or question: %q", askSpawn.InitialPrompt)
	}
	questions, err := u.st.List(t.Context(), domain.Query{Kind: "question"})
	if err != nil {
		t.Fatal(err)
	}
	qIdx := slices.IndexFunc(questions, func(r domain.Record) bool {
		return strings.Contains(r.Title(), "why is CI slow?")
	})
	if qIdx < 0 {
		t.Fatalf("#ask:medium did not create question; got %+v", questions)
	}
	qRec := questions[qIdx]
	if qRec.StringProp("questionKind") != "my_question" || qRec.StringProp("size") != "medium" || qRec.StringProp("status") != "open" {
		t.Errorf("#ask:medium props unexpected: %+v", qRec.Props)
	}
	if qRec.StringProp("paneId") == "" {
		t.Fatalf("#ask:medium paneId not back-linked: %+v", qRec.Props)
	}
	qPane, err := u.st.Get(t.Context(), domain.Ref{Kind: "pane", ID: qRec.StringProp("paneId")})
	if err != nil || qPane.StringProp("profileId") != "codex-astra" {
		t.Errorf("#ask:medium spawned pane = %+v err=%v, want profileId=codex-astra", qPane.Props, err)
	}
	if rels, err := u.st.Related(t.Context(), qRec.Ref(), "works_on"); err != nil || len(rels) == 0 {
		t.Errorf("expected works_on relation between pane and question, got rels=%+v err=%v", rels, err)
	}

	// 3. #task buy milk creates ONLY the task record and spawns ZERO panes!
	beforeSpawns = len(u.mux.spawned)
	submit("#task buy milk")
	if len(u.mux.spawned) != beforeSpawns {
		t.Fatalf("#task spawned %d panes, want 0", len(u.mux.spawned)-beforeSpawns)
	}
	tasks, err := u.st.List(t.Context(), domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tasks, func(r domain.Record) bool { return strings.Contains(r.Title(), "buy milk") }) {
		t.Fatalf("#task did not create 'buy milk'")
	}

	// 4. Plain prompt with #astra passes codex-astra profileId cleanly into pane.spawn.
	beforeSpawns = len(u.mux.spawned)
	submit("#astra check release health")
	if len(u.mux.spawned) != beforeSpawns+1 {
		t.Fatalf("plain #astra prompt spawned %d panes, want 1", len(u.mux.spawned)-beforeSpawns)
	}
	plainSpawn := u.mux.spawned[len(u.mux.spawned)-1]
	if plainSpawn.Harness != "codex" || plainSpawn.Model != "astra-6.3" || !strings.Contains(plainSpawn.InitialPrompt, "check release health") {
		t.Fatalf("plain #astra prompt spawn = %+v", plainSpawn)
	}

	// 5. Custom tag with spawnsPane=true spawns a pane without any hardcoded Go tag name.
	beforeSpawns = len(u.mux.spawned)
	submit("#shipit cut release notes #opus")
	if len(u.mux.spawned) != beforeSpawns+1 {
		t.Fatalf("custom spawnsPane tag spawned %d panes, want 1", len(u.mux.spawned)-beforeSpawns)
	}

	// 6. Programmable tags (#agent, #ask*, #opus, #astra) rank above plain tags in # autocomplete.
	items := u.a.lib.tagPrefixCandidates("")
	pos := func(label string) int {
		return slices.IndexFunc(items, func(it prefixItem) bool { return it.label == label })
	}
	plainPos := pos("#zz-plain")
	if plainPos < 0 {
		t.Fatalf("#zz-plain missing from tagPrefixCandidates: %+v", items)
	}
	for _, wantAbove := range []string{"#agent", "#ask:medium", "#opus", "#astra"} {
		p := pos(wantAbove)
		if p < 0 || p > plainPos {
			t.Errorf("expected programmable tag %s (pos=%d) to rank above plain #zz-plain (pos=%d)", wantAbove, p, plainPos)
		}
	}
}

func TestDashboardOmniCodedFormTabToggleBinding(t *testing.T) {
	u := newHub(t, 160, 48)
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Ask #ask:medium")

	u.press("i")
	if u.a.inputMode() != "insert" {
		t.Fatalf("expected insert mode after pressing i on Dashboard, got %q", u.a.inputMode())
	}
	typeOmni(u, "#config ")
	if out := u.screen(); !strings.Contains(out, "USE") {
		t.Fatalf("expected coded form USE badge after typing #config, got:\n%s", out)
	}

	u.press("tab")
	if out := u.screen(); !strings.Contains(out, "EDIT CODES") {
		t.Fatalf("expected declarative tab binding to toggle EDIT CODES mode, got:\n%s", out)
	}

	u.press("tab")
	if out := u.screen(); strings.Contains(out, "EDIT CODES") || !strings.Contains(out, "USE") {
		t.Fatalf("expected second tab press to return to USE mode, got:\n%s", out)
	}
}

func TestPrefixPopupInterceptsMouseWheelWithoutScrollingDashboard(t *testing.T) {
	u := newHub(t, 160, 40)
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Ask #ask:medium")

	now := time.Now().UTC()
	for i, title := range []string{"Alpha Agent", "Beta Agent", "Gamma Agent"} {
		id := "pane-wh-" + string(rune('a'+i))
		if _, err := u.st.Upsert(t.Context(), "pane", id, map[string]any{"title": title, "harness": "claude"}); err != nil {
			t.Fatal(err)
		}
		u.mux.panes = append(u.mux.panes, mux.PaneInfo{
			ID: id, Title: title, Harness: "claude", Status: "running", Alive: true, StartedAt: now, LastOutput: now,
		})
	}
	u.a.reloadCache()

	u.press("i")
	u.screen()
	typeOmni(u, "#re:")
	if !u.a.prefixes.isActive() {
		t.Fatal("expected #re: prefix popup to be active")
	}
	_, _, idxBefore, _ := u.a.prefixes.snapshot()
	u.a.HandleKeyForTest(keymap.MouseWheel(80, 20, false))
	_, _, idxAfterDown, _ := u.a.prefixes.snapshot()
	if idxAfterDown == idxBefore {
		t.Fatalf("expected MouseWheelDown to step #re: prefix popup selection, stayed at %d", idxBefore)
	}
	u.a.HandleKeyForTest(keymap.MouseWheel(80, 20, true))
	_, _, idxAfterUp, _ := u.a.prefixes.snapshot()
	if idxAfterUp != idxBefore {
		t.Fatalf("expected MouseWheelUp to step #re: popup back to %d, got %d", idxBefore, idxAfterUp)
	}
}
