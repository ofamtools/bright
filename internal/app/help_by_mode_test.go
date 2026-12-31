package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/sectionhead"
)

func TestHelpGroupsByExactContextChainModeOrder(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()

	// Verify the opt-out setting is seeded with default true.
	setting, err := h.st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.HelpGroupByModeSetting})
	if err != nil {
		t.Fatalf("missing seeded setting %s: %v", domain.HelpGroupByModeSetting, err)
	}
	if !setting.BoolProp("value") {
		t.Fatalf("%s default must be true, got %v", domain.HelpGroupByModeSetting, setting.Props["value"])
	}

	// Register a sub-page minor mode on tasks and bindings in both sub-page and trait modes
	// so every ContextChain ring has active bindings on the Tasks page.
	mustCreate(t, h.st, "mode", "minor.page.tasks.outline", map[string]any{
		"title":       "Tasks Outline Mode",
		"description": "Test sub-page mode for tasks outline.",
		"when":        "page==tasks",
		"enabled":     true,
		"priority":    55,
	})
	mustCreate(t, h.st, "binding", "test.subpage.tasks.outline", map[string]any{
		"key":      "f8",
		"mode":     "minor.page.tasks.outline",
		"action":   "task.hub_compose",
		"label":    "outline action",
		"enabled":  true,
		"priority": 55,
	})
	mustCreate(t, h.st, "binding", "test.trait.tree.fold", map[string]any{
		"key":      "f9",
		"mode":     "minor.trait.tree",
		"action":   "ui.help.open",
		"label":    "tree trait action",
		"enabled":  true,
		"priority": 40,
	})
	h.a.reloadCache()
	h.on(pageTasks, dotsOwner)

	h.press("?")
	entries := h.a.helpEntries(h.a.currentFacts())
	if len(entries) == 0 {
		t.Fatalf("expected non-empty help entries")
	}

	// Extract distinct contiguous mode runs and verify no mode is fragmented and scope never decreases.
	var modeOrder []string
	seenMode := map[string]bool{}
	lastScope := keymap.ScopeNoun
	for _, e := range entries {
		if e.scope < lastScope {
			t.Fatalf("scope regressed at %s (%s): %d after %d", e.binding.Action, e.mode, e.scope, lastScope)
		}
		lastScope = e.scope
		if len(modeOrder) == 0 || modeOrder[len(modeOrder)-1] != e.mode {
			if seenMode[e.mode] {
				t.Fatalf("mode %q split into non-contiguous runs: %v", e.mode, modeOrder)
			}
			seenMode[e.mode] = true
			modeOrder = append(modeOrder, e.mode)
		}
	}

	wantOrder := []string{
		"minor.task",
		"minor.page.tasks.outline",
		"minor.page.tasks",
		"minor.trait.tree",
		"normal",
		"global",
	}
	prevIdx := -1
	for _, want := range wantOrder {
		idx := slices.Index(modeOrder, want)
		if idx < 0 {
			t.Fatalf("missing expected mode %q in ContextChain order %v", want, modeOrder)
		}
		if idx <= prevIdx {
			t.Fatalf("mode %q at index %d must follow previous mode at %d (order: %v)", want, idx, prevIdx, modeOrder)
		}
		prevIdx = idx
	}
	// Other inactive major modes (e.g. insert, picker) must come strictly after global.
	for _, other := range []string{"insert", "picker"} {
		if idx := slices.Index(modeOrder, other); idx >= 0 && idx <= prevIdx {
			t.Fatalf("other mode %q at index %d must appear after global (%d) in %v", other, idx, prevIdx, modeOrder)
		}
	}

	// Verify rendered `?` Help screen draws distinct mode headers with title, exact mode ID, ring cue, and count.
	h.resize(160, 140)
	scr := h.screen()
	for _, want := range []string{
		"▸ Task Mode", "minor.task", "THIS RECORD",
		"▸ Tasks Outline Mode", "minor.page.tasks.outline", "SUB-PAGE",
		"▸ Tasks Page Mode", "minor.page.tasks", "THIS PAGE",
		"▸ Tree View Trait Mode", "minor.trait.tree", "TRAIT",
		"▸ Normal Mode", "normal", "MAJOR",
	} {
		if !strings.Contains(scr, want) {
			t.Errorf("rendered `?` Help screen missing %q:\n%s", want, scr)
		}
	}
	// Scroll to the global entry so Global and Insert headers render on screen,
	// and to bottom (G) so Picker renders too.
	globalIdx := slices.IndexFunc(entries, func(e helpBindingItem) bool { return e.mode == "global" })
	if globalIdx < 0 {
		t.Fatalf("missing global entry")
	}
	*h.a.ui.overlayCursor() = globalIdx
	globalScr := h.screen()
	for _, want := range []string{"▸ Global", "global", "GLOBAL", "▸ Insert Mode", "insert", "OTHER"} {
		if !strings.Contains(globalScr, want) {
			t.Errorf("global-scrolled `?` Help screen missing %q:\n%s", want, globalScr)
		}
	}
	h.press("G")
	bottomScr := h.screen()
	for _, want := range []string{"▸ Picker Mode", "picker", "OTHER"} {
		if !strings.Contains(bottomScr, want) {
			t.Errorf("bottom-scrolled `?` Help screen missing %q:\n%s", want, bottomScr)
		}
	}
}

func TestHelpGroupByModeOptOutFallsBackToCoarseScopes(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()
	h.on(pageTasks, dotsOwner)

	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.HelpGroupByModeSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()

	h.press("?")
	h.resize(160, 120)
	scr := h.screen()
	if strings.Contains(scr, "▸ Task Mode") || strings.Contains(scr, "▸ Tasks Page Mode") {
		t.Errorf("with %s=false, per-mode section headers must be hidden:\n%s", domain.HelpGroupByModeSetting, scr)
	}
	for _, want := range []string{"THIS PAGE", "GLOBAL", "[minor.task]"} {
		if !strings.Contains(scr, want) {
			t.Errorf("with %s=false, coarse scope view missing %q:\n%s", domain.HelpGroupByModeSetting, want, scr)
		}
	}
}

func TestHelpSectionHeaderSettingAndVariants(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()

	setting, err := h.st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting})
	if err != nil {
		t.Fatalf("missing seeded setting %s: %v", domain.SectionHeaderStyleSetting, err)
	}
	if got := setting.StringProp("value"); got != string(sectionhead.VariantRoomy) {
		t.Fatalf("%s default = %q, want %q", domain.SectionHeaderStyleSetting, got, sectionhead.VariantRoomy)
	}
	if got := setting.StringProp("valueType"); got != "enum" {
		t.Fatalf("%s valueType = %q, want enum", domain.SectionHeaderStyleSetting, got)
	}
	opts, _ := setting.Props["options"].([]any)
	wantOpts := []string{"roomy", "compact", "rule"}
	if len(opts) != len(wantOpts) {
		t.Fatalf("%s options = %v, want %v", domain.SectionHeaderStyleSetting, opts, wantOpts)
	}
	for i, w := range wantOpts {
		if opts[i] != w {
			t.Fatalf("%s options[%d] = %v, want %q", domain.SectionHeaderStyleSetting, i, opts[i], w)
		}
	}

	// Verify exact row heights for first vs subsequent headers across all variants.
	sampleRows := []helpDisplayRow{
		{isHeader: true, header: helpModeHeader{modeID: "minor.task", title: "Task Mode", ringCue: "THIS RECORD", count: 2, tone: "cyan"}},
		{entryIdx: 0},
		{entryIdx: 1},
		{isHeader: true, header: helpModeHeader{modeID: "normal", title: "Normal Mode", ringCue: "MAJOR", count: 1, tone: "cyan"}},
		{entryIdx: 2},
	}
	pal := render.DefaultPalette()
	for _, tc := range []struct {
		variant   sectionhead.Variant
		firstH    int
		secondH   int
		totalLine int
	}{
		{sectionhead.VariantRoomy, 2, 3, 8},
		{sectionhead.VariantRule, 1, 2, 6},
		{sectionhead.VariantCompact, 1, 1, 5},
	} {
		placed, total := layoutHelpDisplayRows(sampleRows, tc.variant, pal)
		if placed[0].height != tc.firstH || placed[3].height != tc.secondH || total != tc.totalLine {
			t.Errorf("variant %q: got firstH=%d secondH=%d total=%d, want %d %d %d",
				tc.variant, placed[0].height, placed[3].height, total, tc.firstH, tc.secondH, tc.totalLine)
		}
	}

	h.on(pageTasks, dotsOwner)
	h.resize(160, 140)
	h.press("?")

	// Roomy (default): whitespace rows above and below mode headers, horizontal padding on both sides, never pal.Focus.
	roomyScr := h.screen()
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

	headerY := findHeaderRow("▸ Tasks Page Mode")
	if headerY < box.Y+2 || headerY+1 >= box.Y+box.H-1 {
		t.Fatalf("roomy help screen did not render subsequent mode header with room above/below:\n%s", roomyScr)
	}
	if strings.TrimSpace(rowText(headerY-1)) != "" {
		t.Errorf("roomy mode header must have blank whitespace row above it, got %q", rowText(headerY-1))
	}
	if strings.TrimSpace(rowText(headerY+1)) != "" {
		t.Errorf("roomy mode header must have blank whitespace row below it, got %q", rowText(headerY+1))
	}
	hdrLine := rowText(headerY)
	if !strings.HasPrefix(hdrLine, "  ") || !strings.HasSuffix(hdrLine, "  ") {
		t.Errorf("roomy mode header must have >=2 cells horizontal whitespace on both sides: %q", hdrLine)
	}
	activePal := h.a.ui.currentPalette()
	for x := innerX; x < innerX+innerW; x++ {
		c := h.a.screen.CellAt(x, headerY)
		if c.FG == activePal.Focus || c.BG == activePal.Focus {
			t.Fatalf("help mode header cell at (%d,%d) used pal.Focus", x, headerY)
		}
	}

	// Switch to rule variant: draws subtle horizontal hairline '─' between title/subtitle and right metadata.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "rule"); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	ruleScr := h.screen()
	ruleY := findHeaderRow("▸ Tasks Page Mode")
	if ruleY < 0 {
		t.Fatalf("rule help screen missing Tasks Page Mode header:\n%s", ruleScr)
	}
	if ruleLine := rowText(ruleY); !strings.Contains(ruleLine, "─") {
		t.Errorf("rule variant header must include hairline '─', got %q", ruleLine)
	}

	// Switch to compact variant: single-row header with no blank row immediately below it.
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "compact"); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	compactScr := h.screen()
	cHeaderY := findHeaderRow("▸ Tasks Page Mode")
	if cHeaderY < 0 || cHeaderY+1 >= box.Y+box.H-1 {
		t.Fatalf("compact help screen missing Tasks Page Mode header:\n%s", compactScr)
	}
	if strings.TrimSpace(rowText(cHeaderY+1)) == "" {
		t.Errorf("compact mode header should be single-row with binding immediately below, got blank row")
	}
}

func TestHelpMultiRowHeaderScrollingInShortViewport(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.resize(100, 22)
	h.press("?")

	entries := h.a.helpEntries(h.a.currentFacts())
	if len(entries) < 10 {
		t.Fatalf("expected >=10 help entries, got %d", len(entries))
	}

	// Step down through several entries, jump to bottom (G), and jump back to top (g g).
	for range 8 {
		h.press("j")
	}
	_ = h.screen()
	h.press("k")
	_ = h.screen()

	h.press("G")
	bottomScr := h.screen()
	last := entries[len(entries)-1].binding
	if !strings.Contains(bottomScr, last.Action) {
		t.Errorf("bottom-scrolled short viewport missing last binding %q:\n%s", last.Action, bottomScr)
	}

	h.press("g")
	h.press("g")
	topScr := h.screen()
	first := entries[0].binding
	if !strings.Contains(topScr, first.Action) {
		t.Errorf("top-scrolled short viewport missing first binding %q:\n%s", first.Action, topScr)
	}
}
