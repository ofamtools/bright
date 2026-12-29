package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestPanesDropdownDirectionalFocusContract(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 34, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_hub_filter_bar"] = true
	s.flags["ui.dot_container_focus"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Ship Threads", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	s.records["turn"] = []domain.Record{
		rec("turn", "tr1", map[string]any{"taskId": "t1", "paneId": "p1", "prompt": "Build dropdown", "response": "Done", "status": "done"}),
		rec("turn", "tr2", map[string]any{"taskId": "t1", "paneId": "p2", "prompt": "Test cards", "response": "Green", "status": "done"}),
	}

	// Open Thread tab, then step back to Tasks tree to test full directional loop.
	p.Do(FocusHub(threadTab), s)
	p.Do(page.Command{Name: "esc"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] == "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("expected Tasks tree focus initially, got %+v", f.Extra)
	}

	// Step 1: l (Column +1) from Tasks tree -> Panes dropdown.
	p.Do(page.Column{Step: 1}, s)
	fPane := p.Facts(s)
	if fPane.Extra["hubFocus"] != "true" || fPane.Extra["paneFilterFocus"] != "true" || fPane.Insets {
		t.Fatalf("l from Tasks tree on Threads must focus Panes dropdown (Insets=false), got extra=%+v insets=%v", fPane.Extra, fPane.Insets)
	}

	// Verify Panes dropdown renders with pal.Focus chrome while cards below do NOT use pal.Focus.
	pal := render.DefaultPalette()
	scrPane := renderScreen(p, s, 140, 34)
	plainPane := screenPlain(scrPane)
	panesY, panesRow := findRowContaining(scrPane, "Panes:")
	if panesY < 0 || !strings.Contains(panesRow, "[All Panes ▾]") {
		t.Fatalf("expected Panes dropdown row on Threads:\n%s", plainPane)
	}
	if !rowHasColor(scrPane, panesY, 58, 140, pal.Focus) {
		t.Fatalf("focused Panes dropdown row y=%d must highlight with pal.Focus:\n%s", panesY, plainPane)
	}
	// Below the Panes row, no thread card border or rail may use pal.Focus simultaneously.
	for y := panesY + 1; y < 30; y++ {
		if rowHasColor(scrPane, y, 59, 140, pal.Focus) {
			t.Fatalf("while Panes dropdown has focus, card row y=%d must not use pal.Focus:\n%s", y, plainPane)
		}
	}

	// Pressing enter on Panes dropdown opens the thread pane picker!
	eff := p.Do(page.Command{Name: "hub_activate"}, s)
	if len(eff) != 1 {
		t.Fatalf("enter on Panes dropdown effects = %#v, want 1 Pick", eff)
	}
	pk, ok := eff[0].(page.Pick)
	if !ok || pk.Arg != "task.hub_filter_threads" || !pk.Many {
		t.Fatalf("enter on Panes dropdown = %#v, want multi-select task.hub_filter_threads Pick", eff[0])
	}

	// Step 2: l (Column +1) from Panes dropdown -> Threads cards.
	p.Do(page.Column{Step: 1}, s)
	fCards := p.Facts(s)
	if fCards.Extra["hubFocus"] != "true" || fCards.Extra["paneFilterFocus"] == "true" || !fCards.Insets {
		t.Fatalf("l from Panes dropdown must focus Threads cards, got extra=%+v insets=%v", fCards.Extra, fCards.Insets)
	}
	scrCards := renderScreen(p, s, 140, 34)
	panesY2, _ := findRowContaining(scrCards, "Panes:")
	if rowHasColor(scrCards, panesY2, 59, 140, pal.Focus) {
		t.Fatalf("unfocused Panes dropdown row y=%d must not use pal.Focus", panesY2)
	}

	// Step 3: h (Column -1) from Threads cards -> Panes dropdown -> h again -> Tasks tree.
	p.Do(page.Column{Step: -1}, s)
	if f := p.Facts(s); f.Extra["paneFilterFocus"] != "true" || f.Extra["hubFocus"] != "true" {
		t.Fatalf("h from Threads cards must focus Panes dropdown, got %+v", f.Extra)
	}
	p.Do(page.Column{Step: -1}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] == "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("h from Panes dropdown must return to Tasks tree, got %+v", f.Extra)
	}

	// ctrl+w l steps through the Panes dropdown; ctrl+w h goes straight back to the Tasks tree.
	p.Do(page.Window{Step: 1}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("Window +1 from Tasks tree must focus Panes dropdown")
	}
	p.Do(page.Window{Step: 1}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("Window +1 from Panes dropdown must focus Threads cards, got %+v", f.Extra)
	}
	windowLeftToTree := func(from string) {
		t.Helper()
		eff := p.Do(page.Window{Step: -1}, s)
		if f := p.Facts(s); f.Extra["hubFocus"] == "true" || f.Extra["paneFilterFocus"] == "true" {
			t.Fatalf("Window -1 from %s must focus Tasks tree, got %+v", from, f.Extra)
		}
		if len(eff) != 1 || eff[0] != (page.Status{Text: "Tasks tree"}) {
			t.Fatalf("Window -1 from %s effects = %#v, want Tasks tree status", from, eff)
		}
	}
	windowLeftToTree("Threads cards")
	p.Do(page.Window{Step: 1}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("Window +1 after Window -1 must focus Panes dropdown")
	}
	windowLeftToTree("Panes dropdown")
	p.Do(page.Window{Step: 1}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("Window +1 from Tasks tree must focus Panes dropdown again")
	}
	// esc leaves Panes dropdown back to Threads cards, second esc leaves Hub to Tasks tree.
	p.Do(page.Command{Name: "esc"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("first esc on Panes dropdown must leave to Threads cards, got %+v", f.Extra)
	}
	// Vertical container navigation: k at top of Threads cards -> Panes dropdown, j -> back to cards.
	p.Do(page.Command{Name: "focus_pane_filter"}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("focus_pane_filter must focus Panes dropdown")
	}
	p.Do(page.Command{Name: "leave_pane_filter"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("leave_pane_filter must return to Threads cards, got %+v", f.Extra)
	}
	p.Do(page.Command{Name: "esc"}, s)
	if p.Facts(s).Extra["hubFocus"] == "true" {
		t.Fatalf("esc on Threads cards must return to Tasks tree")
	}

	// Opt-out via ui.dot_container_focus=false jumps directly Tasks tree <-> Threads cards.
	s.flags["ui.dot_container_focus"] = false
	p.Do(page.Column{Step: 1}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("with ui.dot_container_focus=false, l must skip Panes dropdown, got %+v", f.Extra)
	}
}

func TestThreadsBoxedPaneUniqueCardsShowPromptAndAnswer(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 38, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	mk := func(kind, id string, at time.Time, props map[string]any) domain.Record {
		r := rec(kind, id, props)
		r.CreatedAt = at
		r.UpdatedAt = at
		return r
	}

	s.records["task"] = []domain.Record{
		mk("task", "t1", t0, map[string]any{"title": "Auth Migration", "status": "in_progress", "priority": "p0", "level": 1}),
	}
	// 3 turns on pane p1 (should deduplicate into 1 pane-unique card!), 1 turn on pane p2, 1 turn without paneId.
	s.records["turn"] = []domain.Record{
		mk("turn", "tr1", t0, map[string]any{"taskId": "t1", "paneId": "p1", "prompt": "Old prompt 1", "response": "Old resp 1", "status": "done"}),
		mk("turn", "tr2", t0.Add(time.Minute), map[string]any{"taskId": "t1", "paneId": "p1", "prompt": "Mid prompt 2", "response": "Mid resp 2", "status": "done"}),
		mk("turn", "tr3", t0.Add(2*time.Minute), map[string]any{"taskId": "t1", "paneId": "p1", "prompt": "Latest prompt 3", "response": "Latest resp 3", "status": "done"}),
		mk("turn", "tr4", t0.Add(3*time.Minute), map[string]any{
			"taskId":   "t1",
			"paneId":   "p2",
			"headline": "Schema Audit Ready",
			"summary":  "Verified all 12 SQLite tables and indexes cleanly.",
			"prompt":   "Audit schema",
			"status":   "done",
		}),
		mk("turn", "tr5", t0.Add(4*time.Minute), map[string]any{
			"taskId":   "t1",
			"prompt":   "Standalone note prompt",
			"response": "Standalone response line",
			"status":   "done",
		}),
	}
	// Real summary_report for pane p1!
	s.records["summary_report"] = []domain.Record{
		mk("summary_report", "rep-p1", t0.Add(5*time.Minute), map[string]any{
			"paneId":     "p1",
			"sourceKind": "pane",
			"sourceId":   "p1",
			"headline":   "OAuth token store migrated",
			"summary":    "Replaced legacy session cookies with SQLite-backed OAuth tokens.",
			"nextStep":   "Run full auth integration suite",
			"status":     "done",
		}),
	}

	p.Do(FocusHub(threadTab), s)
	f := p.Facts(s)
	if f.Cursor.Size != 3 {
		t.Fatalf("pane-unique Thread cards = %d, want 3 (p1 collapsed from 3 turns + p2 + standalone)", f.Cursor.Size)
	}

	scr := renderScreen(p, s, 140, 38)
	right := sliceColumns(screenPlain(scr), max(36, 140*42/100), 140)

	// Rounded box borders matching Feed cards.
	if !strings.Contains(right, "╭") || !strings.Contains(right, "╰") {
		t.Fatalf("expected boxed Feed-style cards in Tasks > Threads:\n%s", right)
	}
	// The cards show the prompt and the answer of the turn, and nothing of the summaries.
	for _, not := range []string{"OAuth token store migrated", "Run full auth integration suite", "SUM", "Schema Audit Ready", "Verified all 12 SQLite tables"} {
		if strings.Contains(right, not) {
			t.Fatalf("Tasks > Threads card shows %q of a summary:\n%s", not, right)
		}
	}
	for _, want := range []string{
		"Latest prompt 3",
		"Latest resp 3",
		"‹3/3›",
		"Audit schema",
		"Standalone note prompt",
		"Standalone response line",
	} {
		if !strings.Contains(right, want) {
			t.Fatalf("Tasks > Threads card missing %q:\n%s", want, right)
		}
	}

	// The card of several turns begins with what happened in all of them, unless that is off.
	if !strings.Contains(right, "[Thread · 3 turns]") || !strings.Contains(right, "Old resp 1") || strings.Contains(right, "[Thread · 1") {
		t.Fatalf("the card of the thread does not sum it up:\n%s", right)
	}
	s.flags[domain.ThreadCardSummarySetting] = false
	s.version++
	if off := renderPageText(p, s, 140, 38); strings.Contains(off, "[Thread ·") {
		t.Fatalf("summary off, but it shows:\n%s", off)
	}

	// Inline expand (enter / hub_activate) reveals the underlying conversation turns.
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "hub_activate"}, s)
	scrExp := renderScreen(p, s, 140, 44)
	rightExp := sliceColumns(screenPlain(scrExp), max(36, 140*42/100), 140)
	if !strings.Contains(rightExp, "Latest prompt 3") || !strings.Contains(rightExp, "Old prompt 1") {
		t.Fatalf("expanded pane-unique Thread card should reveal underlying conversation turns:\n%s", rightExp)
	}

	// Flipping (space / hub_expand) opens the 70x70 Card modal for the focused turn.
	flipEff := p.Do(page.Command{Name: "hub_expand"}, s)
	if len(flipEff) != 1 {
		t.Fatalf("flip read card effects = %#v, want 1 OpenModal", flipEff)
	}
	if om, ok := flipEff[0].(page.OpenModal); !ok || om.Kind != "card" || om.Record.ID != "tr3" {
		t.Fatalf("flip effect = %#v, want OpenModal{Kind:card, Record:tr3}", flipEff[0])
	}

	// Opt-out via ui.tasks_thread_cards=false falls back cleanly to non-boxed per-turn list (all 5 turns).
	s.flags["ui.tasks_thread_cards"] = false
	if fOff := p.Facts(s); fOff.Cursor.Size != 5 {
		t.Fatalf("with ui.tasks_thread_cards=false, expected 5 raw turns, got %d", fOff.Cursor.Size)
	}
}

func TestInsertModeFilterImmunityPreservesEditedTaskAndAncestors(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	base := newFakeSnap()
	base.flags["ui.tasks_hub_split"] = false

	fullTree := []domain.Record{
		rec("task", "root-a", map[string]any{"title": "Alpha Epic", "status": "todo", "level": 1}),
		rec("task", "root-b", map[string]any{"title": "Beta Epic", "status": "todo", "level": 1}),
		rec("task", "child-b", map[string]any{"title": "Beta Sub", "status": "todo", "level": 2, "parentId": "root-b"}),
		rec("task", "new-b", map[string]any{"title": "", "status": "todo", "level": 3, "parentId": "child-b"}),
		rec("task", "root-c", map[string]any{"title": "Gamma Unrelated", "status": "todo", "level": 1}),
	}
	// Simulate store-filtered s.Records("task") containing only "Alpha" while TaskTree has all tasks.
	base.records["task"] = []domain.Record{fullTree[0]}
	base.taskTree = fullTree
	s := &searchFakeSnap{fakeSnap: base, search: "Alpha"}

	// Before insert mode: only store-filtered Alpha is visible.
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "root-a" {
		t.Fatalf("pre-edit filtered tasks = size %d focused %s, want 1 root-a", f.Cursor.Size, f.Focused.ID)
	}

	// Left-tree match highlighting uses non-Focus semantic highlight (Amber + Bold + Underline).
	pal := render.DefaultPalette()
	scrHL := renderSnapScreen(p, s, 80, 14)
	yAlpha, rowAlpha := findRowContaining(scrHL, "Alpha Epic")
	if yAlpha < 0 {
		t.Fatalf("expected Alpha Epic rendered:\n%s", screenPlain(scrHL))
	}
	alphaX := colOf(rowAlpha, "Alpha")
	cell := scrHL.CellAt(alphaX, yAlpha)
	if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.Attrs&vt.AttrUnderline == 0 || cell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("left-tree match highlight cell = %+v, want non-Focus bold+underline", cell)
	}
	// ui.filter_highlight=false disables match highlighting.
	base.flags["ui.filter_highlight"] = false
	scrNoHL := renderSnapScreen(p, s, 80, 14)
	yAlpha2, rowAlpha2 := findRowContaining(scrNoHL, "Alpha Epic")
	if c2 := scrNoHL.CellAt(colOf(rowAlpha2, "Alpha"), yAlpha2); c2.Attrs&vt.AttrUnderline != 0 {
		t.Fatalf("ui.filter_highlight=false must disable underline highlight, got %+v", c2)
	}
	base.flags["ui.filter_highlight"] = true

	// Creating new-b under Beta Sub -> Beta Epic enters insert mode:
	// new-b AND its entire ancestor chain (root-b, child-b) stay immune and visible,
	// while Gamma Unrelated stays filtered out!
	p.Do(page.Created{Record: fullTree[3]}, s)
	fEdit := p.Facts(s)
	if !fEdit.Editing || fEdit.Focused.ID != "new-b" {
		t.Fatalf("expected editing focused on new-b, got editing=%v focused=%s", fEdit.Editing, fEdit.Focused.ID)
	}
	if fEdit.Cursor.Size != 4 {
		t.Fatalf("expected 4 visible tasks (root-a + root-b -> child-b -> new-b), got %d", fEdit.Cursor.Size)
	}
	scrEdit := renderPageText(p, s, 80, 16)
	for _, want := range []string{"Alpha Epic", "Beta Epic", "Beta Sub"} {
		if !strings.Contains(scrEdit, want) {
			t.Fatalf("insert-mode immunity dropped %q:\n%s", want, scrEdit)
		}
	}
	if strings.Contains(scrEdit, "Gamma Unrelated") {
		t.Fatalf("insert-mode immunity leaked unrelated non-matching task:\n%s", scrEdit)
	}

	// The same holds in a list that a view, a day or a tag narrows.
	var kept []string
	for _, r := range p.(*Page).withEdited(fullTree[:1], s) {
		kept = append(kept, r.ID)
	}
	if got := strings.Join(kept, " "); got != "root-a root-b child-b new-b" {
		t.Fatalf("a narrowed list keeps %q while new-b is typed", got)
	}

	// Exiting insert mode via commit removes immunity immediately.
	p.Do(page.Command{Name: "commit"}, s)
	fAfter := p.Facts(s)
	if fAfter.Editing || fAfter.Cursor.Size != 1 || fAfter.Focused.ID != "root-a" {
		t.Fatalf("after commit expected immunity cleared (size=1 root-a), got editing=%v size=%d focused=%s",
			fAfter.Editing, fAfter.Cursor.Size, fAfter.Focused.ID)
	}
}

func renderSnapScreen(p page.Page, s page.Snapshot, w, h int) *render.Screen {
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return scr
}

func TestContextualThreadsSearchFilteringHighlightsAndEscClear(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 36, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Primary Task", "status": "in_progress", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Second Unrelated Task", "status": "todo", "level": 1}),
	}
	s.records["turn"] = []domain.Record{
		rec("turn", "tr1", map[string]any{"taskId": "t1", "paneId": "p-auth", "prompt": "Fix OAuth refresh", "response": "Fixed refresh flow", "status": "done"}),
		rec("turn", "tr2", map[string]any{"taskId": "t1", "paneId": "p-css", "prompt": "Tweak button padding", "response": "Adjusted spacing", "status": "done"}),
	}
	s.records["summary_report"] = []domain.Record{
		rec("summary_report", "rep-auth", map[string]any{
			"paneId":   "p-auth",
			"headline": "OAuth refresh token hardened",
			"summary":  "Added jittered OAuth retry logic.",
			"status":   "done",
		}),
	}

	// On left task tree, Facts.Search is nil (shell search owns left list).
	if fLeft := p.Facts(s); fLeft.Search != nil {
		t.Fatalf("expected nil Facts.Search while on left task tree, got %+v", fLeft.Search)
	}

	// Move focus into Tasks > Threads -> Facts.Search is owned by the Hub search box!
	p.Do(FocusHub(threadTab), s)
	if fHub := p.Facts(s); fHub.Search == nil || fHub.Cursor.Size != 2 {
		t.Fatalf("expected Hub searchbox with 2 thread cards, got search=%+v size=%d", fHub.Search, fHub.Cursor.Size)
	}

	// Type "OAuth" into contextual Threads search via page.Search!
	for _, r := range "OAuth" {
		p.Do(page.Search{Rune: r}, s)
	}
	fFilt := p.Facts(s)
	if fFilt.Search == nil || fFilt.Search.Text != "OAuth" || fFilt.Extra["hubFiltering"] != "true" {
		t.Fatalf("expected hub search text 'OAuth', got search=%+v extra=%+v", fFilt.Search, fFilt.Extra)
	}
	if fFilt.Cursor.Size != 1 || fFilt.Focused.ID != "tr1" {
		t.Fatalf("contextual Threads filter expected 1 matching card (tr1), got size=%d focused=%s", fFilt.Cursor.Size, fFilt.Focused.ID)
	}

	// Render and verify:
	// 1) Left task tree is UNCHANGED (both tasks visible!).
	// 2) Right Threads pane shows only p-auth card + '/ OAuth' chip, NOT p-css card!
	// 3) Matched substring "OAuth" is highlighted with non-Focus bold+underline!
	pal := render.DefaultPalette()
	scr := renderScreen(p, s, 140, 36)
	plain := screenPlain(scr)
	leftW := max(36, 140*42/100)
	left := sliceColumns(plain, 0, leftW)
	right := sliceColumns(plain, leftW, 140)

	if !strings.Contains(left, "Primary Task") || !strings.Contains(left, "Second Unrelated Task") {
		t.Fatalf("contextual Threads search must not filter left task tree:\n%s", left)
	}
	if !strings.Contains(right, "Fix OAuth refresh") || strings.Contains(right, "Tweak button padding") {
		t.Fatalf("contextual Threads search failed to filter right cards:\n%s", right)
	}
	if !strings.Contains(right, "/ OAuth") {
		t.Fatalf("expected contextual '/ OAuth' filter chip in Threads bar:\n%s", right)
	}
	yHit, rowHit := findRowContaining(scr, "Fix OAuth refresh")
	if yHit < 0 {
		t.Fatalf("missing highlighted prompt row")
	}
	hitCol := colOf(rowHit, "OAuth")
	cell := scr.CellAt(hitCol, yHit)
	if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.Attrs&vt.AttrUnderline == 0 || cell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("Threads match highlight cell = %+v, want non-Focus bold+underline", cell)
	}

	// esc clears contextual Threads filter cleanly without dropping Hub focus!
	p.Do(page.Command{Name: "esc"}, s)
	fCleared := p.Facts(s)
	if fCleared.Extra["hubFocus"] != "true" || fCleared.Search.Text != "" || fCleared.Cursor.Size != 2 {
		t.Fatalf("first esc must clear Threads filter and keep Hub focus: extra=%+v search=%+v size=%d",
			fCleared.Extra, fCleared.Search, fCleared.Cursor.Size)
	}
}

func TestActiveWorkspaceScopeFiltersTaskTreeWithAncestorsAndHeaderChip(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.scope_enabled"] = true

	s.records["setting"] = []domain.Record{
		rec("setting", "scope.active", map[string]any{"value": "sc-api"}),
	}
	s.records["scope"] = []domain.Record{
		rec("scope", "sc-api", map[string]any{
			"title":      "API Focus",
			"icon":       "◎",
			"color":      "violet",
			"projectIds": []string{"proj-api"},
			"active":     true,
		}),
	}
	s.records["task"] = []domain.Record{
		rec("task", "r-api", map[string]any{"title": "Platform Root", "status": "todo", "level": 1}),
		rec("task", "c-api", map[string]any{"title": "API Endpoint", "status": "in_progress", "level": 2, "parentId": "r-api", "projectId": "proj-api"}),
		rec("task", "r-other", map[string]any{"title": "Marketing Root", "status": "todo", "level": 1, "projectId": "proj-mkt"}),
		rec("task", "c-other", map[string]any{"title": "Landing Page", "status": "todo", "level": 2, "parentId": "r-other", "projectId": "proj-mkt"}),
	}

	// Active scope keeps c-api AND its ancestor r-api, filtering out Marketing tasks!
	f := p.Facts(s)
	if f.Cursor.Size != 2 {
		t.Fatalf("scoped tasks size = %d, want 2 (ancestor r-api + matching c-api)", f.Cursor.Size)
	}

	pal := render.DefaultPalette()
	scr := renderScreen(p, s, 100, 16)
	plain := screenPlain(scr)
	if !strings.Contains(plain, "Platform Root") || !strings.Contains(plain, "API Endpoint") {
		t.Fatalf("scoped task tree missing matching task or ancestor:\n%s", plain)
	}
	if strings.Contains(plain, "Marketing Root") || strings.Contains(plain, "Landing Page") {
		t.Fatalf("scoped task tree leaked out-of-scope tasks:\n%s", plain)
	}

	// Header shows subtle non-Focus scope chip "◎ API Focus".
	hdr := screenRow(scr, 0)
	if !strings.Contains(hdr, "◎ API Focus") {
		t.Fatalf("expected scope chip '◎ API Focus' in header, got %q", hdr)
	}
	chipX := colOf(hdr, "◎ API Focus")
	chipCell := scr.CellAt(chipX, 0)
	if chipCell.FG == pal.Focus || chipCell.BG == pal.Focus || chipCell.BG == pal.FocusBg {
		t.Fatalf("scope header chip must NEVER use pal.Focus, got %+v", chipCell)
	}

	// Opt-out via ui.scope_enabled=false restores all 4 tasks and removes scope chip.
	s.flags["ui.scope_enabled"] = false
	if fOff := p.Facts(s); fOff.Cursor.Size != 4 {
		t.Fatalf("with ui.scope_enabled=false expected 4 tasks, got %d", fOff.Cursor.Size)
	}
	scrOff := renderScreen(p, s, 100, 16)
	if strings.Contains(screenRow(scrOff, 0), "◎ API Focus") {
		t.Fatalf("opt-out scope should not render scope chip in header: %q", screenRow(scrOff, 0))
	}
}

func rowHasColor(scr *render.Screen, y, fromX, toX int, col vt.Color) bool {
	w, h := scr.Size()
	if y < 0 || y >= h {
		return false
	}
	for x := max(0, fromX); x < min(w, toX); x++ {
		c := scr.CellAt(x, y)
		if c.FG == col || c.BG == col {
			return true
		}
	}
	return false
}

type dotsFakeSnap struct {
	*fakeSnap
	dotsByRef map[domain.Ref][]domain.DotSpec
}

func (d *dotsFakeSnap) Dots(r domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	if dots := d.dotsByRef[r.Ref()]; len(dots) > 0 {
		return dots, render.DotRenderOptions{Style: domain.DotStyleLabels, FocusIdx: -1}
	}
	return nil, render.DotRenderOptions{Style: domain.DotStyleLabels, FocusIdx: -1}
}

func TestThreadsCardsDefaultPagingPeekingHeightDotsAndFlipModal(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	base := newFakeSnap()
	base.w, base.h, base.fw = 140, 46, 140
	base.flags["ui.tasks_hub_split"] = true
	base.flags["ui.dot_container_focus"] = false
	base.flags[domain.ThreadCardSummarySetting] = false // the size of a card without it
	// Intentionally DO NOT set ui.tasks_thread_cards — it must default to true!
	delete(base.flags, "ui.tasks_thread_cards")

	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	mk := func(kind, id string, at time.Time, props map[string]any) domain.Record {
		r := rec(kind, id, props)
		r.CreatedAt = at
		r.UpdatedAt = at
		return r
	}

	longPrompt := "First line of a very detailed user prompt that should wrap cleanly onto a second prompt line and then stop with an ellipsis because unflipped cards allow two prompt lines"
	longResp := strings.Join([]string{
		"resp-line-01",
		"resp-line-02",
		"resp-line-03",
		"resp-line-04",
		"resp-line-05",
		"resp-line-06",
		"resp-line-07",
		"resp-line-08",
		"resp-line-09",
		"resp-line-10",
	}, "\n")

	base.records["task"] = []domain.Record{
		mk("task", "t1", t0, map[string]any{"title": "Upgrade Cards", "status": "in_progress", "priority": "p1", "level": 1}),
	}
	base.records["turn"] = []domain.Record{
		mk("turn", "tr1", t0, map[string]any{"taskId": "t1", "paneId": "p1", "harness": "claude", "prompt": "Oldest prompt 1", "response": "Oldest reply 1", "status": "done", "unread": false}),
		mk("turn", "tr2", t0.Add(time.Minute), map[string]any{"taskId": "t1", "paneId": "p1", "harness": "claude", "prompt": "Middle prompt 2", "response": "Middle reply 2", "status": "done", "unread": true}),
		mk("turn", "tr3", t0.Add(2*time.Minute), map[string]any{"taskId": "t1", "paneId": "p1", "harness": "claude", "prompt": longPrompt, "response": longResp, "status": "done", "unread": true}),
		mk("turn", "tr4", t0.Add(3*time.Minute), map[string]any{"taskId": "t1", "paneId": "p2", "harness": "codex", "prompt": "Single pane prompt", "response": "Single pane reply", "status": "done", "unread": false}),
	}

	s := &dotsFakeSnap{
		fakeSnap: base,
		dotsByRef: map[domain.Ref][]domain.DotSpec{
			{Kind: "turn", ID: "tr3"}: {
				{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Label: "DesignDoc", Glyph: "◆", Color: "cyan"},
				{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Label: "PR42", Glyph: "●", Color: "emerald"},
			},
			{Kind: "turn", ID: "tr2"}: {
				{Ref: domain.Ref{Kind: "snippet", ID: "sn1"}, Kind: "snippet", Label: "MidSnip", Glyph: "◇", Color: "amber"},
			},
		},
	}

	// 1) Default ui.tasks_thread_cards=true collapses p1's 3 turns into 1 card (+ p2 = 2 cards total).
	p.Do(FocusHub(threadTab), s)
	f0 := p.Facts(s)
	if f0.Cursor.Size != 2 || f0.Focused.ID != "tr3" {
		t.Fatalf("default thread cards: size=%d focused=%s, want size=2 focused=tr3", f0.Cursor.Size, f0.Focused.ID)
	}

	pal := render.DefaultPalette()
	leftW := max(36, 140*42/100)
	hubX := leftW + 3

	// 2) Verify unflipped 2-line prompt ([You] ) + 6-line response, left peeking edge ONLY (‹3/3›),
	//    peeking edge never uses pal.Focus, and dots rendered directly below ╰───╯!
	scr3 := renderSnapScreen(p, s, 140, 46)
	right3 := sliceColumns(screenPlain(scr3), leftW, 140)
	if !strings.Contains(right3, "‹3/3›") {
		t.Fatalf("expected newest pager ‹3/3›:\n%s", right3)
	}
	if !strings.Contains(right3, "[You]") || !strings.Contains(right3, "[Agent · claude]") {
		t.Fatalf("expected [You] and [Agent · claude] speaker prefixes:\n%s", right3)
	}
	// Response must show exactly 6 of the 10 lines when unflipped.
	if got := strings.Count(right3, "resp-line-"); got != 6 {
		t.Fatalf("unflipped response lines = %d, want 6:\n%s", got, right3)
	}
	// Top of card 1 must have left peeking edge (─╮) and NO right peeking edge (╭─) at the end of the row.
	topY, topRow := findRowContaining(scr3, "─╮ ╭")
	if topY < 0 {
		t.Fatalf("expected left peeking edge '─╮ ╭' on newest turn 3/3:\n%s", right3)
	}
	if strings.HasSuffix(strings.TrimRight(topRow, " "), "╮ ╭─") {
		t.Fatalf("newest turn 3/3 must not draw right peeking edge:\n%s", topRow)
	}
	// Peeking edge cells must use pal.Border/pal.Surface, NEVER pal.Focus or pal.FocusBg.
	for px := hubX; px < hubX+2; px++ {
		c := scr3.CellAt(px, topY)
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("left peeking edge at (%d,%d) used focus color: %+v", px, topY, c)
		}
		if c.FG != pal.Border || c.BG != pal.Surface {
			t.Fatalf("left peeking edge at (%d,%d) = FG %v BG %v, want Border/Surface", px, topY, c.FG, c.BG)
		}
	}
	// Bottom border of card 1 (─╯ ╰...) must have tr3's dots directly below it (botY + 1)!
	botY, _ := findRowContaining(scr3, "─╯ ╰")
	if botY < 0 {
		t.Fatalf("expected left peeking bottom edge '─╯ ╰':\n%s", right3)
	}
	// Box height = top(1) + hdr(1) + 2 prompt + agent line(1) + 6 resp + bot(1) = 12 rows. The
	// agent's name has its own line (view turn.card), so that an answer that starts with a
	// heading or a table is drawn right.
	if gotH := botY - topY + 1; gotH != 12 {
		t.Fatalf("unflipped 2+1+6 card box height = %d, want 12 (topY=%d botY=%d):\n%s", gotH, topY, botY, right3)
	}
	dotRow := screenRow(scr3, botY+1)
	if !strings.Contains(dotRow, "DesignDoc") || !strings.Contains(dotRow, "PR42") {
		t.Fatalf("expected tr3 dots directly below ╰───╯ at y=%d, got %q:\n%s", botY+1, dotRow, right3)
	}

	// 3) Flip unread card (space / hub_expand) -> emits OpenModal{Kind:"card"} + Patch{unread:false}!
	flipUnread := p.Do(page.Command{Name: "hub_expand"}, s)
	if len(flipUnread) != 2 {
		t.Fatalf("flip unread card effects = %#v, want OpenModal + Patch", flipUnread)
	}
	if om, ok := flipUnread[0].(page.OpenModal); !ok || om.Kind != "card" || om.Record.ID != "tr3" {
		t.Fatalf("flipUnread[0] = %#v, want OpenModal{Kind:card, Record:tr3}", flipUnread[0])
	}
	if pt, ok := flipUnread[1].(page.Patch); !ok || pt.Ref != (domain.Ref{Kind: "turn", ID: "tr3"}) || pt.Props["unread"] != false {
		t.Fatalf("flipUnread[1] = %#v, want Patch{turn:tr3, unread:false}", flipUnread[1])
	}

	// 4) Page left with h (Column -1) -> Turn 2/3, BOTH peeking edges visible, tr2's dots shown!
	eff2 := p.Do(page.Column{Step: -1}, s)
	if len(eff2) != 1 || eff2[0] != (page.Status{Text: "Turn 2/3 (h/l page)"}) {
		t.Fatalf("h from 3/3 effects = %#v, want Turn 2/3 status", eff2)
	}
	if got := p.Facts(s).Focused.ID; got != "tr2" {
		t.Fatalf("after h, focused = %s, want tr2", got)
	}
	scr2 := renderSnapScreen(p, s, 140, 46)
	right2 := sliceColumns(screenPlain(scr2), leftW, 140)
	if !strings.Contains(right2, "‹2/3›") || !strings.Contains(right2, "Middle prompt 2") || !strings.Contains(right2, "Middle reply 2") {
		t.Fatalf("expected turn 2/3 content:\n%s", right2)
	}
	midTopY, midTopRow := findRowContaining(scr2, "─╮ ╭")
	if midTopY < 0 || !strings.HasSuffix(strings.TrimRight(midTopRow, " "), "╮ ╭─") {
		t.Fatalf("middle turn 2/3 must show BOTH left ('─╮ ╭') and right ('╮ ╭─') peeking edges:\n%s", right2)
	}
	// Right peeking edge must also NEVER use pal.Focus.
	trimmedMid := strings.TrimRight(midTopRow, " ")
	rightPeekX := len([]rune(trimmedMid)) - 2
	for px := rightPeekX; px < rightPeekX+2; px++ {
		c := scr2.CellAt(px, midTopY)
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("right peeking edge at (%d,%d) used focus color: %+v", px, midTopY, c)
		}
		if c.FG != pal.Border || c.BG != pal.Surface {
			t.Fatalf("right peeking edge at (%d,%d) = FG %v BG %v, want Border/Surface", px, midTopY, c.FG, c.BG)
		}
	}
	midBotY, _ := findRowContaining(scr2, "─╯ ╰")
	if !strings.Contains(screenRow(scr2, midBotY+1), "MidSnip") {
		t.Fatalf("expected tr2 dots ('MidSnip') directly below ╰───╯ at y=%d:\n%s", midBotY+1, right2)
	}

	// 5) Page left again -> Turn 1/3 (oldest): ONLY right peeking edge, NO left peeking edge!
	eff1 := p.Do(page.Column{Step: -1}, s)
	if len(eff1) != 1 || eff1[0] != (page.Status{Text: "Turn 1/3 (h/l page)"}) {
		t.Fatalf("h from 2/3 effects = %#v, want Turn 1/3 status", eff1)
	}
	if got := p.Facts(s).Focused.ID; got != "tr1" {
		t.Fatalf("after second h, focused = %s, want tr1", got)
	}
	scr1 := renderSnapScreen(p, s, 140, 46)
	right1 := sliceColumns(screenPlain(scr1), leftW, 140)
	if !strings.Contains(right1, "‹1/3›") || !strings.Contains(right1, "Oldest prompt 1") {
		t.Fatalf("expected turn 1/3 content:\n%s", right1)
	}
	oldTopY, oldTopRow := findRowContaining(scr1, "╮ ╭─")
	oldHubRow := strings.TrimSpace(sliceColumns(oldTopRow, leftW+1, 140))
	if oldTopY < 0 || !strings.HasSuffix(oldHubRow, "╮ ╭─") || strings.HasPrefix(oldHubRow, "─╮ ╭") {
		t.Fatalf("oldest turn 1/3 must show ONLY right peeking edge (got %q):\n%s", oldHubRow, right1)
	}

	// Flip already-read turn tr1 -> emits ONLY OpenModal{Kind:"card"} (no unread Patch).
	flipRead := p.Do(page.Command{Name: "hub_expand"}, s)
	if len(flipRead) != 1 {
		t.Fatalf("flip read card tr1 effects = %#v, want 1 OpenModal only", flipRead)
	}
	if om, ok := flipRead[0].(page.OpenModal); !ok || om.Kind != "card" || om.Record.ID != "tr1" {
		t.Fatalf("flipRead[0] = %#v, want OpenModal{Kind:card, Record:tr1}", flipRead[0])
	}

	// 6) Page right with l (Column +1) from 1/3 -> returns to 2/3!
	effRight := p.Do(page.Column{Step: 1}, s)
	if len(effRight) != 1 || effRight[0] != (page.Status{Text: "Turn 2/3 (h/l page)"}) {
		t.Fatalf("l from 1/3 effects = %#v, want Turn 2/3 status", effRight)
	}
	if got := p.Facts(s).Focused.ID; got != "tr2" {
		t.Fatalf("after l from 1/3, focused = %s, want tr2", got)
	}

	// 7) Page back to 1/3, then press h again at leftmost (!hasLeft) -> falls through to Tasks tree!
	p.Do(page.Column{Step: -1}, s) // back to 1/3
	p.Do(page.Column{Step: -1}, s) // leftmost -> stepHubDirection(-1) -> leaves Hub to Tasks tree
	if fTree := p.Facts(s); fTree.Extra["hubFocus"] == "true" {
		t.Fatalf("h at leftmost turn 1/3 must fall through to Tasks tree, got extra=%+v", fTree.Extra)
	}
}

// byTypeSnap gives every record six types of dots; the focused dot is one of holder.
type byTypeSnap struct {
	*fakeSnap
	holder domain.Ref
}

func (b byTypeSnap) Dots(r domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	var dots []domain.DotSpec
	for _, kind := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"} {
		dots = append(dots, domain.DotSpec{Kind: kind, Ref: domain.Ref{Kind: kind, ID: kind}, Glyph: "◆", Color: "cyan", Label: kind})
	}
	opts := render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, FocusIdx: -1}
	if r.Ref() == b.holder {
		opts.FocusIdx = 2
	}
	return dots, opts
}

func (b byTypeSnap) FocusedDot() (domain.DotSpec, bool) {
	return domain.DotSpec{Kind: "charlie", Label: "charlie"}, !b.holder.IsZero()
}

// With little room the dots of a task get fewer rows, and the list keeps its own. They never
// go away as a whole, also not when the focus on a dot asks for one row more.
func TestDotsOfATaskGetShorterWithLittleRoom(t *testing.T) {
	task := rec("task", "t1", map[string]any{"title": "Task", "status": "in_progress"})
	for _, holder := range []domain.Ref{{}, task.Ref()} {
		base := newFakeSnap()
		base.records["task"] = []domain.Record{task}
		s := byTypeSnap{base, holder}
		full := dotstrip.RecordRows(task, s)
		fullSpec, _ := Specs()
		p := fullSpec.New().(*Page)
		shorter := 0
		for h := 8; h <= 40; h++ {
			lay, ok := p.hubMetrics(render.Rect{W: 60, H: h}, task, 1, s)
			if !ok || lay.composer.above()-lay.tabY-1 <= 4 {
				continue
			}
			if want := min(full, lay.composer.above()-lay.tabY-1-4); lay.dotRows != want {
				t.Errorf("hub of %d rows: %d rows of dots, want %d", h, lay.dotRows, want)
			}
			if lay.dotRule || lay.bottom != lay.dotsY {
				t.Errorf("hub of %d rows: rows by type take a line of the list for a rule", h)
			}
			if lay.dotRows < full {
				shorter++
			}
		}
		if shorter == 0 {
			t.Error("no hub was small enough to test")
		}

		base.layout, base.flags["ui.tasks_hub_split"] = "lanes", false
		for h := 8; h <= 20; h++ {
			f := p.frameOf(render.Rect{W: 100, H: h}, task, s)
			if f.hasHub || !f.overlay {
				t.Fatal("want the list of the lanes layout alone")
			}
			if room := f.list.H + f.dots.H; room > 4 && f.dots.H != min(full, room-4) {
				t.Errorf("list of %d rows: %d rows of dots, want %d", room, f.dots.H, min(full, room-4))
			}
		}
	}
}

// Only the card whose own dot has the focus shows the line about it, when the card is scrolled off the top.
func TestScrolledCardShowsOnlyItsOwnFocusedDot(t *testing.T) {
	turn := rec("turn", "tr1", nil)
	for holder, want := range map[domain.Ref]bool{turn.Ref(): true, {Kind: "task", ID: "t1"}: false} {
		s := byTypeSnap{newFakeSnap(), holder}
		it := threadCardItem{card: threadCard{rep: turn, turns: []domain.Record{turn}}, cardH: 4, dotRows: dotstrip.RecordRows(turn, s)}
		it.bottom = it.cardH + it.dotRows
		scr, pal := render.NewScreen(60, 10), render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		threadCardList{items: []threadCardItem{it}, rows: []domain.Record{turn}, totalH: it.bottom}.draw(
			page.Canvas{Screen: scr, Palette: pal}, render.Rect{W: 60, H: 10}, it.cardH+1, false, "", nil, (&Page{}).hubSearchMatcher(s, "turn"), false, s)
		if got := strings.Contains(screenPlain(scr), "↳"); got != want {
			t.Errorf("focused dot on %s: line shown %v, want %v", holder.Kind, got, want)
		}
	}
}
