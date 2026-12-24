package tasks

import (
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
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

	// Same round-trip via ctrl+w directional Window intents.
	p.Do(page.Window{Step: 1}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("Window +1 from Tasks tree must focus Panes dropdown")
	}
	p.Do(page.Window{Step: 1}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["paneFilterFocus"] == "true" {
		t.Fatalf("Window +1 from Panes dropdown must focus Threads cards, got %+v", f.Extra)
	}
	p.Do(page.Window{Step: -1}, s)
	if p.Facts(s).Extra["paneFilterFocus"] != "true" {
		t.Fatalf("Window -1 from Threads cards must focus Panes dropdown")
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

func TestThreadsBoxedPaneUniqueCardsWithRealSummaryOutput(t *testing.T) {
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
	// Real summarization output from summary_report AND turn summary/headline on card front!
	for _, want := range []string{
		"OAuth token store migrated",
		"Replaced legacy session cookies",
		"Run full auth integration suite",
		"‹3 turns›",
		"SUM",
		"Schema Audit Ready",
		"Verified all 12 SQLite tables",
		"Standalone note prompt",
	} {
		if !strings.Contains(right, want) {
			t.Fatalf("Tasks > Threads card missing %q:\n%s", want, right)
		}
	}

	// Expanding p1's card shows the underlying conversation turns too!
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "hub_expand"}, s)
	scrExp := renderScreen(p, s, 140, 44)
	rightExp := sliceColumns(screenPlain(scrExp), max(36, 140*42/100), 140)
	if !strings.Contains(rightExp, "Latest prompt 3") || !strings.Contains(rightExp, "Old prompt 1") {
		t.Fatalf("expanded pane-unique Thread card should reveal underlying conversation turns:\n%s", rightExp)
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
	if !strings.Contains(right, "OAuth refresh token hardened") || strings.Contains(right, "Tweak button padding") {
		t.Fatalf("contextual Threads search failed to filter right cards:\n%s", right)
	}
	if !strings.Contains(right, "/ OAuth") {
		t.Fatalf("expected contextual '/ OAuth' filter chip in Threads bar:\n%s", right)
	}
	yHit, rowHit := findRowContaining(scr, "OAuth refresh token hardened")
	if yHit < 0 {
		t.Fatalf("missing highlighted summary headline row")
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
