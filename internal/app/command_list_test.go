package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker/grouped"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/sectionhead"
)

func TestCommandListOrder(t *testing.T) {
	for _, keysFirst := range []bool{true, false} {
		a, st, _ := newFeedTestRig(t)
		if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.command_keys_first"}, "value", keysFirst); err != nil {
			t.Fatal(err)
		}
		a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
		for _, r := range "dot.prev" {
			a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
		}
		rows := frameRows(a)
		i := rowWith(rows, "Focus previous dot")
		if i < 0 {
			t.Fatalf("dot.prev is not listed:\n%s", strings.Join(rows, "\n"))
		}
		key, name, id := strings.Index(rows[i], ","), strings.Index(rows[i], "Focus previous dot"), strings.Index(rows[i], "dot.prev")
		if got := key >= 0 && key < name && name < id; got != keysFirst {
			t.Errorf("keys first %v: %q", keysFirst, rows[i])
		}
	}
}

func actionIndex(items []catalog.ActionSpec, id string) int {
	return slices.IndexFunc(items, func(sp catalog.ActionSpec) bool { return sp.ID == id })
}

func TestContextualActionsOrderNounPageGlobal(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(";")

	items := h.a.overlayActionsList(h.a.currentFacts())
	iNoun := actionIndex(items, "task.cycle_status")
	iRecord := actionIndex(items, "record.set")
	iPage := actionIndex(items, "task.hub_compose")
	iGlobal := actionIndex(items, "ui.inspector.toggle")
	if iNoun < 0 || iRecord < 0 || iPage < 0 || iGlobal < 0 {
		t.Fatalf("missing expected actions: task.cycle_status=%d record.set=%d task.hub_compose=%d ui.inspector.toggle=%d", iNoun, iRecord, iPage, iGlobal)
	}
	if !(iNoun < iRecord && iRecord < iPage && iPage < iGlobal) {
		t.Fatalf("`;` must order this record (noun + universal record) -> this page -> global; got noun=%d record=%d page=%d global=%d", iNoun, iRecord, iPage, iGlobal)
	}
	for _, otherPage := range []string{"feed.expand_all", "view.use", "pane.switch_workspace"} {
		if idx := actionIndex(items, otherPage); idx >= 0 {
			t.Errorf("`;` on tasks page must not show other-page action %q (index %d)", otherPage, idx)
		}
	}
	if scr := h.screen(); !strings.Contains(scr, "This Record") || !strings.Contains(scr, "task") {
		t.Errorf("`;` overlay must render the This Record header and focused record noun:\n%s", scr)
	}

	// Opt out of showing global actions in `;`.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_show_global"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	noGlobal := h.a.overlayActionsList(h.a.currentFacts())
	if actionIndex(noGlobal, "task.cycle_status") < 0 || actionIndex(noGlobal, "record.set") < 0 || actionIndex(noGlobal, "task.hub_compose") < 0 {
		t.Fatalf("with ui.actions_show_global=false, this record and this page actions must remain")
	}
	if idx := actionIndex(noGlobal, "ui.inspector.toggle"); idx >= 0 {
		t.Errorf("with ui.actions_show_global=false, global action ui.inspector.toggle must be omitted (got %d)", idx)
	}

	// Opt out of scope grouping in `;`: restores plain catalog order and drops scope labels.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_group_by_scope"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	if scr := h.screen(); strings.Contains(scr, "THIS PAGE") {
		t.Errorf("with ui.actions_group_by_scope=false, scope gutter must be hidden:\n%s", scr)
	}
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_group_by_scope"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()

	// Re-enable global and test focused dot: dot noun -> this page -> global.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_show_global"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.press("esc", "esc")
	h.focusDot(dotsPR)
	h.press(";")
	dotItems := h.a.overlayActionsList(h.a.currentFacts())
	iDotNoun := actionIndex(dotItems, "pr.approve")
	iDotPage := actionIndex(dotItems, "task.hub_compose")
	iDotRecord := actionIndex(dotItems, "record.set")
	iDotGlobal := actionIndex(dotItems, "ui.inspector.toggle")
	if !(iDotNoun >= 0 && iDotNoun < iDotRecord && iDotRecord < iDotPage && iDotPage < iDotGlobal) {
		t.Fatalf("`;` on focused PR dot must order pr noun -> any record -> tasks page -> global; got pr=%d record=%d page=%d global=%d", iDotNoun, iDotRecord, iDotPage, iDotGlobal)
	}
}

func TestContextualActionsOrderFocusedNounBeforeParentsThenPageThenGlobal(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 42)
	showAt(t, a, pageFeed, "turn-7")
	press(a, ";")

	items := a.overlayActionsList(a.currentFacts())
	iTurn := actionIndex(items, "turn.reply")
	iPane := actionIndex(items, "pane.send")
	iTask := actionIndex(items, "task.cycle_status")
	iPage := actionIndex(items, "feed.expand_all")
	iRecord := actionIndex(items, "record.set")
	iGlobal := actionIndex(items, "ui.inspector.toggle")
	if !(iTurn >= 0 && iTurn < iRecord && iRecord < iPane && iPane < iTask && iTask < iPage && iPage < iGlobal) {
		t.Fatalf("`;` on a turn must order turn -> any record -> parent pane -> grandparent task -> feed page -> global; got turn=%d record=%d pane=%d task=%d page=%d global=%d",
			iTurn, iRecord, iPane, iTask, iPage, iGlobal)
	}
	if idx := actionIndex(items, "task.hub_compose"); idx >= 0 {
		t.Errorf("`;` on feed page must not offer tasks-page action task.hub_compose (index %d)", idx)
	}
}

func TestLiveBindingOverridesFlowThroughAllSurfaces(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()

	// 1. Rebind task.cycle_status from "s" -> "g z".
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.task.cycle_status"}, "key", "g z"); err != nil {
		t.Fatal(err)
	}
	// 2. Disable record.toggle_star completely.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.record.toggle_star"}, "enabled", false); err != nil {
		t.Fatal(err)
	}
	// 3. Add a custom binding for previously unbound task.complete.
	mustCreate(t, h.st, "binding", "bind.custom.complete_task", map[string]any{
		"key":     "g !",
		"mode":    "minor.task",
		"action":  "task.complete",
		"label":   "complete now",
		"when":    "focusedKind==task",
		"enabled": true,
	})
	h.a.reloadCache()
	h.on(pageTasks, dotsOwner)

	// Verify `;` shows live rebound key, omits disabled key, and displays custom key.
	h.press(";")
	entries := h.a.overlayActionItems(h.a.currentFacts())
	findEntry := func(list []overlayActionItem, id string) (overlayActionItem, bool) {
		for _, e := range list {
			if e.spec.ID == id {
				return e, true
			}
		}
		return overlayActionItem{}, false
	}
	if e, ok := findEntry(entries, "task.cycle_status"); !ok || e.key != "g z" {
		t.Fatalf("`;` must show live rebound key 'g z' for task.cycle_status, got %+v (ok=%v)", e, ok)
	}
	if e, ok := findEntry(entries, "record.toggle_star"); !ok || e.key != "" {
		t.Fatalf("`;` must show empty key for disabled record.toggle_star, got %+v (ok=%v)", e, ok)
	}
	if e, ok := findEntry(entries, "task.complete"); !ok || e.key != "g !" {
		t.Fatalf("`;` must show custom binding key 'g !' for task.complete, got %+v (ok=%v)", e, ok)
	}
	// Searching by the rebound key matches task.cycle_status.
	h.text("g z")
	if !h.offers("task.cycle_status") {
		t.Fatalf("searching `;` by rebound key 'g z' must match task.cycle_status")
	}
	h.press("esc", "esc")

	// Verify `:` Command Palette defaults to flat, non-contextual global catalog parity
	// while still showing live configured keys.
	h.press(":")
	palEntries := h.a.overlayActionItems(h.a.currentFacts())
	palSpecs := h.a.overlayActionsList(h.a.currentFacts())
	if actionIndex(palSpecs, "task.cycle_status") < 0 || actionIndex(palSpecs, "pr.approve") < 0 || actionIndex(palSpecs, "record.set") < 0 {
		t.Fatalf("flat `:` palette must include every catalog action")
	}
	if e, ok := findEntry(palEntries, "task.cycle_status"); !ok || e.key != "g z" {
		t.Fatalf("`:` palette must show live rebound key 'g z', got %+v", e)
	}
	if e, ok := findEntry(palEntries, "record.toggle_star"); !ok || e.key != "" {
		t.Fatalf("`:` palette must show empty key for disabled record.toggle_star, got %+v", e)
	}
	if scr := h.screen(); strings.Contains(scr, "THIS PAGE") || !strings.Contains(scr, "Command Palette") {
		t.Errorf("flat `:` palette must not group by contextual scope:\n%s", scr)
	}

	// Opt in to contextual Command Palette (ui.palette_contextual=true):
	// restores ContextChain order (this record -> this page -> global -> other).
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.palette_contextual"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	ctxSpecs := h.a.overlayActionsList(h.a.currentFacts())
	iNoun := actionIndex(ctxSpecs, "task.cycle_status")
	iPage := actionIndex(ctxSpecs, "task.hub_compose")
	iGlobal := actionIndex(ctxSpecs, "ui.inspector.toggle")
	iOther := actionIndex(ctxSpecs, "pr.approve")
	if !(iNoun >= 0 && iNoun < iPage && iPage < iGlobal && iGlobal < iOther) {
		t.Fatalf("contextual `:` palette must order this record -> this page -> global -> other; got noun=%d page=%d global=%d other=%d",
			iNoun, iPage, iGlobal, iOther)
	}
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.palette_contextual"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.press("esc", "esc")

	// Verify `?` Help uses ContextChain (THIS RECORD -> THIS PAGE -> GLOBAL -> OTHER),
	// includes page-local keys under THIS PAGE, and shows live keys.
	h.press("?")
	help := h.a.helpEntries(h.a.currentFacts())
	lastScope := keymap.ScopeNoun
	seenNoun, seenPage, seenGlobal, seenRebound := false, false, false, false
	for _, e := range help {
		if e.scope < lastScope {
			t.Fatalf("`?` help broke ContextChain order at %s (%s): scope %d after %d", e.binding.Action, e.binding.Key, e.scope, lastScope)
		}
		lastScope = e.scope
		if e.scope == keymap.ScopeNoun {
			seenNoun = true
		}
		if e.scope == keymap.ScopePage {
			seenPage = true
		}
		if e.scope == keymap.ScopeGlobal {
			seenGlobal = true
		}
		if e.binding.Action == "task.cycle_status" && e.binding.Key == "g z" {
			seenRebound = true
		}
		if e.binding.Action == "record.toggle_star" {
			t.Fatalf("`?` help must not list disabled binding record.toggle_star")
		}
	}
	if !seenNoun || !seenPage || !seenGlobal || !seenRebound {
		t.Fatalf("`?` help missing expected entries: noun=%v page=%v global=%v rebound=%v", seenNoun, seenPage, seenGlobal, seenRebound)
	}
	if scr := h.screen(); !strings.Contains(scr, "This Record") || !strings.Contains(scr, "Dots owner") {
		t.Errorf("`?` help screen must name the focused record in the gutter:\n%s", scr)
	}
	h.press("esc")

	// Verify Inspector TOP ACTIONS walks ContextChain (this noun -> this page -> global) with live keys.
	top := h.a.inspectorTopActions(h.a.currentFacts(), "task")
	lastTopScope := keymap.ScopeNoun
	foundTopRebound := false
	for _, b := range top {
		sc := keymap.BindingScope(b)
		if sc < lastTopScope {
			t.Fatalf("Inspector TOP ACTIONS broke ContextChain order at %s: scope %d after %d", b.Action, sc, lastTopScope)
		}
		lastTopScope = sc
		if b.Action == "task.cycle_status" && b.Key == "g z" {
			foundTopRebound = true
		}
	}
	if !foundTopRebound {
		t.Fatalf("Inspector TOP ACTIONS must show live rebound key 'g z' for task.cycle_status")
	}
}

func TestSectionEntriesGroupedByActionPrefix(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)

	assertContiguousPrefixes := func(label string, ids []string) {
		t.Helper()
		seen := map[string]bool{}
		prev := ""
		for _, id := range ids {
			p := keymap.ActionPrefix(id)
			if p != prev {
				if seen[p] {
					t.Fatalf("%s: prefix %q is split across non-contiguous runs (at %s)", label, p, id)
				}
				seen[p] = true
				prev = p
			}
		}
	}

	// Verify `;` GLOBAL section keeps every prefix (record.*, ui.*, dot.*, etc.) contiguous.
	h.press(";")
	var globalIDs []string
	for _, e := range h.a.overlayActionItems(h.a.currentFacts()) {
		if e.scope == keymap.ScopeGlobal {
			globalIDs = append(globalIDs, e.spec.ID)
		}
	}
	if len(globalIDs) < 10 {
		t.Fatalf("expected global actions in `;`, got %d", len(globalIDs))
	}
	assertContiguousPrefixes("`;` GLOBAL", globalIDs)
	h.press("esc", "esc")

	// Verify `:` OTHER section keeps every prefix contiguous too.
	h.press(":")
	var otherIDs []string
	for _, e := range h.a.overlayActionItems(h.a.currentFacts()) {
		if e.scope == keymap.ScopeOther {
			otherIDs = append(otherIDs, e.spec.ID)
		}
	}
	if len(otherIDs) < 10 {
		t.Fatalf("expected other actions in `:`, got %d", len(otherIDs))
	}
	assertContiguousPrefixes("`:` OTHER", otherIDs)
	h.press("esc", "esc")

	// Verify `?` keeps every action prefix contiguous within each mode group (and across
	// flat GLOBAL when ui.help_group_by_mode is off).
	h.press("?")
	byModeGlobal := map[string][]string{}
	var normalCount int
	for _, e := range h.a.helpEntries(h.a.currentFacts()) {
		if e.scope == keymap.ScopeGlobal {
			byModeGlobal[e.mode] = append(byModeGlobal[e.mode], e.binding.Action)
			if e.mode == "normal" {
				normalCount++
			}
		}
	}
	if normalCount < 10 {
		t.Fatalf("expected normal-mode bindings in `?`, got %d", normalCount)
	}
	for mode, ids := range byModeGlobal {
		assertContiguousPrefixes("`?` "+mode, ids)
	}
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.HelpGroupByModeSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	var helpGlobalIDs []string
	for _, e := range h.a.helpEntries(h.a.currentFacts()) {
		if e.scope == keymap.ScopeGlobal {
			helpGlobalIDs = append(helpGlobalIDs, e.binding.Action)
		}
	}
	if len(helpGlobalIDs) < 10 {
		t.Fatalf("expected global bindings in `?` (coarse mode), got %d", len(helpGlobalIDs))
	}
	assertContiguousPrefixes("`?` GLOBAL", helpGlobalIDs)
}

func TestFilteringPreservesScopeAndPrefixOrderInPlace(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)

	// Filtering `;` with a broad query must keep THIS RECORD -> THIS PAGE -> GLOBAL intact
	// (no score-based interleaving of GLOBAL and THIS RECORD) and keep prefixes contiguous.
	h.press(";")
	h.text("t")
	entries := h.a.overlayActionItems(h.a.currentFacts())
	if len(entries) < 5 {
		t.Fatalf("expected multiple matches for query 't', got %d", len(entries))
	}
	lastScope := keymap.ScopeNoun
	seenPrefixByScope := map[keymap.Scope]map[string]bool{}
	prevPrefixByScope := map[keymap.Scope]string{}
	for _, e := range entries {
		if e.scope < lastScope {
			t.Fatalf("filtered `;` broke ContextChain order at %s: scope %d after %d", e.spec.ID, e.scope, lastScope)
		}
		lastScope = e.scope
		p := keymap.ActionPrefix(e.spec.ID)
		if seenPrefixByScope[e.scope] == nil {
			seenPrefixByScope[e.scope] = map[string]bool{}
		}
		if p != prevPrefixByScope[e.scope] {
			if seenPrefixByScope[e.scope][p] {
				t.Fatalf("filtered `;` split prefix %q inside scope %d at %s", p, e.scope, e.spec.ID)
			}
			seenPrefixByScope[e.scope][p] = true
			prevPrefixByScope[e.scope] = p
		}
	}
	h.press("esc", "esc")

	// Filtering `:` with a broad query must also preserve THIS RECORD -> THIS PAGE -> GLOBAL -> OTHER.
	h.press(":")
	h.text("a")
	palEntries := h.a.overlayActionItems(h.a.currentFacts())
	if len(palEntries) < 10 {
		t.Fatalf("expected multiple palette matches for 'a', got %d", len(palEntries))
	}
	lastScope = keymap.ScopeNoun
	for _, e := range palEntries {
		if e.scope < lastScope {
			t.Fatalf("filtered `:` broke ContextChain order at %s: scope %d after %d", e.spec.ID, e.scope, lastScope)
		}
		lastScope = e.scope
	}
}

func TestContextualActionsSectionHeaderVariantsAndWhitespace(t *testing.T) {
	// Verify exact row heights for first and subsequent scope headers across all variants.
	sampleItems := []grouped.Entry{
		{ID: "a", Label: "Action A", Group: "Dots owner", GroupSubtitle: "task", GroupRing: "THIS RECORD", GroupTone: "amber"},
		{ID: "b", Label: "Action B", Group: "Dots owner", GroupSubtitle: "task", GroupRing: "THIS RECORD", GroupTone: "amber"},
		{ID: "c", Label: "Action C", Group: "Tasks", GroupSubtitle: "tasks", GroupRing: "THIS PAGE", GroupTone: "blue"},
	}
	pal := render.DefaultPalette()
	for _, tc := range []struct {
		variant   sectionhead.Variant
		firstH    int
		secondH   int
		totalLine int
	}{
		{sectionhead.VariantRoomy, 3, 3, 9},
		{sectionhead.VariantRule, 2, 2, 7},
		{sectionhead.VariantCompact, 1, 1, 5},
	} {
		lay := grouped.BuildWith(sampleItems, 0, tc.variant, pal, false)
		if lay.Placed[0].Height != tc.firstH || lay.Placed[3].Height != tc.secondH || lay.TotalLines != tc.totalLine {
			t.Errorf("variant %q: got firstH=%d secondH=%d total=%d, want %d %d %d",
				tc.variant, lay.Placed[0].Height, lay.Placed[3].Height, lay.TotalLines, tc.firstH, tc.secondH, tc.totalLine)
		}
	}

	h := newDotsUI(t)
	ctx := context.Background()
	h.on(pageTasks, dotsOwner)
	h.resize(160, 140)
	h.press(";")

	box := h.a.modalBox(h.a.chrome.modalBounds())
	innerX, innerW := box.X+2, max(0, box.W-4)
	_, scrH := h.a.screen.Size()
	rowText := func(y int) string {
		var b strings.Builder
		for x := innerX; x < innerX+innerW; x++ {
			r := h.a.screen.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	findHeaderRow := func(needle string) int {
		for y := box.Y + 1; y < min(scrH, box.Y+box.H-1); y++ {
			if strings.Contains(rowText(y), needle) {
				return y
			}
		}
		return -1
	}

	roomyScr := h.screen()
	for _, want := range []string{"▸", "Dots owner", "THIS RECORD ·", "▸ Tasks", "THIS PAGE ·"} {
		if !strings.Contains(roomyScr, want) {
			t.Errorf("roomy `;` actions screen missing %q:\n%s", want, roomyScr)
		}
	}

	// Both the first header (THIS RECORD) and subsequent headers (THIS PAGE) must have
	// blank whitespace above and below, >=2 cells horizontal whitespace on both edges,
	// and must never use pal.Focus.
	activePal := h.a.ui.currentPalette()
	for _, needle := range []string{"THIS RECORD ·", "▸ Tasks"} {
		headerY := findHeaderRow(needle)
		if headerY < box.Y+2 || headerY+1 >= box.Y+box.H-1 {
			t.Fatalf("roomy `;` screen did not render header %q with room above/below:\n%s", needle, roomyScr)
		}
		if strings.TrimSpace(rowText(headerY-1)) != "" {
			t.Errorf("roomy header %q must have blank whitespace row above it, got %q", needle, rowText(headerY-1))
		}
		if strings.TrimSpace(rowText(headerY+1)) != "" {
			t.Errorf("roomy header %q must have blank whitespace row below it, got %q", needle, rowText(headerY+1))
		}
		hdrLine := rowText(headerY)
		if !strings.HasPrefix(hdrLine, "  ") || !strings.HasSuffix(hdrLine, "  ") {
			t.Errorf("roomy header %q must have >=2 cells horizontal whitespace on both sides: %q", needle, hdrLine)
		}
		for x := innerX; x < innerX+innerW; x++ {
			c := h.a.screen.CellAt(x, headerY)
			if c.FG == activePal.Focus || c.BG == activePal.Focus {
				t.Fatalf("action section header %q cell at (%d,%d) used pal.Focus", needle, x, headerY)
			}
		}
	}

	// Jump to first GLOBAL entry to confirm its section header pulls into view too.
	allEntries := h.a.overlayActionItems(h.a.currentFacts())
	globalIdx := slices.IndexFunc(allEntries, func(e overlayActionItem) bool { return e.scope == keymap.ScopeGlobal })
	if globalIdx < 0 {
		t.Fatalf("missing global action in `;`")
	}
	h.a.tellOpenModal(page.Select{Index: globalIdx})
	globalScr := h.screen()
	for _, want := range []string{"▸ Global", "GLOBAL ·"} {
		if !strings.Contains(globalScr, want) {
			t.Errorf("global-scrolled `;` screen missing %q:\n%s", want, globalScr)
		}
	}
	h.a.tellOpenModal(page.Select{Index: 0})

	// Switch to rule variant: draws subtle horizontal hairline '─'.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "rule"); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	ruleScr := h.screen()
	ruleY := findHeaderRow("▸ Tasks")
	if ruleY < 0 {
		t.Fatalf("rule `;` screen missing Tasks header:\n%s", ruleScr)
	}
	if ruleLine := rowText(ruleY); !strings.Contains(ruleLine, "─") {
		t.Errorf("rule variant header must include hairline '─', got %q", ruleLine)
	}

	// Switch to compact variant: single-row header with action immediately below.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "compact"); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	compactScr := h.screen()
	cHeaderY := findHeaderRow("▸ Tasks")
	if cHeaderY < 0 || cHeaderY+1 >= box.Y+box.H-1 {
		t.Fatalf("compact `;` screen missing Tasks header:\n%s", compactScr)
	}
	if strings.TrimSpace(rowText(cHeaderY+1)) == "" {
		t.Errorf("compact header should be single-row with action immediately below, got blank row")
	}

	// Narrow modal width (iw < 56) still renders sectionhead headers cleanly.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "roomy"); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.resize(58, 30)
	narrowScr := h.screen()
	if !strings.Contains(narrowScr, "▸") || !strings.Contains(narrowScr, "THIS RECORD") {
		t.Errorf("narrow modal `;` must still render sectionhead headers:\n%s", narrowScr)
	}

	// Opt-out ui.actions_group_by_scope=false falls back cleanly to flat list without section headers.
	h.resize(140, 50)
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.actions_group_by_scope"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	flatScr := h.screen()
	for _, forbid := range []string{"THIS RECORD ·", "THIS PAGE ·", "GLOBAL ·", "▸ Tasks", "▸ Global"} {
		if strings.Contains(flatScr, forbid) {
			t.Errorf("with ui.actions_group_by_scope=false, section header %q must be hidden:\n%s", forbid, flatScr)
		}
	}
}

func TestContextualActionsMultiRowHeaderScrollingInShortViewport(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.resize(100, 22)
	h.press(";")
	if h.a.ui.isOverlayInsert() {
		h.press("esc")
	}

	entries := h.a.overlayActionItems(h.a.currentFacts())
	if len(entries) < 10 {
		t.Fatalf("expected >=10 contextual actions, got %d", len(entries))
	}

	// Step down through several actions, step back up, jump to bottom (G), and back to top (g g).
	for range 8 {
		h.press("j")
	}
	_ = h.screen()
	h.press("k")
	_ = h.screen()

	h.press("G")
	bottomScr := h.screen()
	last := entries[len(entries)-1].spec
	if !strings.Contains(bottomScr, last.ID) {
		t.Errorf("bottom-scrolled short viewport missing last action %q:\n%s", last.ID, bottomScr)
	}

	h.press("g")
	h.press("g")
	topScr := h.screen()
	first := entries[0].spec
	if !strings.Contains(topScr, "THIS RECORD") || !strings.Contains(topScr, first.ID) {
		t.Errorf("top-scrolled short viewport missing first header or action %q:\n%s", first.ID, topScr)
	}
}

func TestContextualPaletteSectionHeadersVsFlatDefault(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()
	h.on(pageTasks, dotsOwner)
	h.resize(160, 140)

	// Default flat `:` Command Palette renders zero section headers.
	h.press(":")
	flatScr := h.screen()
	for _, forbid := range []string{"THIS RECORD ·", "THIS PAGE ·", "GLOBAL ·", "OTHER ·"} {
		if strings.Contains(flatScr, forbid) {
			t.Errorf("flat `:` palette must not render section header %q:\n%s", forbid, flatScr)
		}
	}

	// Opt-in contextual `:` Command Palette (ui.palette_contextual=true) renders sectionhead headers.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.palette_contextual"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	if h.a.ui.isOverlayInsert() {
		h.press("esc")
	}
	ctxScr := h.screen()
	for _, want := range []string{"THIS RECORD ·", "▸ Tasks", "THIS PAGE ·"} {
		if !strings.Contains(ctxScr, want) {
			t.Errorf("contextual `:` palette missing section header %q:\n%s", want, ctxScr)
		}
	}
	palEntries := h.a.overlayActionItems(h.a.currentFacts())
	for _, tc := range []struct {
		scope keymap.Scope
		want  []string
	}{
		{keymap.ScopeGlobal, []string{"▸ Global", "GLOBAL ·"}},
		{keymap.ScopeOther, []string{"▸ Other", "OTHER ·"}},
	} {
		idx := slices.IndexFunc(palEntries, func(e overlayActionItem) bool { return e.scope == tc.scope })
		if idx < 0 {
			t.Fatalf("contextual `:` palette missing scope %v", tc.scope)
		}
		h.a.tellOpenModal(page.Select{Index: idx})
		scr := h.screen()
		for _, want := range tc.want {
			if !strings.Contains(scr, want) {
				t.Errorf("contextual `:` palette scrolled to %v missing %q:\n%s", tc.scope, want, scr)
			}
		}
	}
}

func TestContextualActionsRelatedScopeSectionHeader(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 100)
	showAt(t, a, pageFeed, "turn-7")
	press(a, ";")

	entries := a.overlayActionItems(a.currentFacts())
	scr := strings.Join(frameRows(a), "\n")
	if !strings.Contains(scr, "THIS RECORD ·") {
		t.Errorf("`;` on turn missing THIS RECORD header:\n%s", scr)
	}
	for _, tc := range []struct {
		scope keymap.Scope
		want  []string
	}{
		{keymap.ScopeRelated, []string{"▸ Related", "RELATED ·"}},
		{keymap.ScopePage, []string{"▸ Feed", "THIS PAGE ·"}},
	} {
		idx := slices.IndexFunc(entries, func(e overlayActionItem) bool { return e.scope == tc.scope })
		if idx < 0 {
			t.Fatalf("`;` on turn missing scope %v", tc.scope)
		}
		a.tellOpenModal(page.Select{Index: idx})
		scrolled := strings.Join(frameRows(a), "\n")
		for _, want := range tc.want {
			if !strings.Contains(scrolled, want) {
				t.Errorf("`;` on turn scrolled to %v missing %q:\n%s", tc.scope, want, scrolled)
			}
		}
	}
}
