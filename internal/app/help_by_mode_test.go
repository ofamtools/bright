package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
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
