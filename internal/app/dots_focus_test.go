package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestDotStripContainerFocusContract(t *testing.T) {
	strip := NewDotStrip()
	owner := domain.Ref{Kind: "task", ID: "t-container"}
	items := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr-1"}, Kind: "pr", Glyph: "⎇", Color: "pink", Status: "open", Label: "PR 1"},
		{Ref: domain.Ref{Kind: "document", ID: "doc-1"}, Kind: "document", Glyph: "▤", Color: "emerald", Label: "Doc 1"},
	}

	// Empty strip rejects FocusContainer and Enter.
	if strip.FocusContainer() || strip.Enter() || strip.ContainerFocused() || strip.HasBarFocus() {
		t.Fatal("empty strip must refuse container focus")
	}

	strip.Sync(owner, items)

	// Directional motion lands on outer container (no child dot focused yet).
	if !strip.FocusContainer() || !strip.ContainerFocused() || !strip.HasBarFocus() || strip.HasFocus() {
		t.Fatal("FocusContainer must highlight outer container without selecting a child")
	}
	if sum := strip.Summary(); !strings.Contains(sum, "DOTS (2)") || !strings.Contains(sum, "enter") {
		t.Fatalf("container summary = %q", sum)
	}

	// Enter moves focus inside onto the first child dot.
	if !strip.Enter() || !strip.HasFocus() || strip.ContainerFocused() || strip.FocusIndex() != 0 {
		t.Fatal("Enter must move focus from container into child 0")
	}
	// A second Enter while already on a child returns false (caller opens the dot).
	if strip.Enter() {
		t.Fatal("Enter on an already-focused child must return false so caller opens the child")
	}

	// First Leave steps back out from child to outer container.
	if !strip.Leave() || strip.HasFocus() || !strip.ContainerFocused() {
		t.Fatal("first Leave from container-entered child must return to outer container")
	}
	// Second Leave exits container focus completely.
	if !strip.Leave() || strip.HasBarFocus() || strip.ContainerFocused() {
		t.Fatal("second Leave must exit container focus back to parent")
	}
	// Leaving when already unfocused is a no-op.
	if strip.Leave() {
		t.Fatal("Leave when unfocused must return false")
	}

	// Direct stepping via ,/. keeps single-step Leave/Clear behavior.
	if !strip.Step(1) || !strip.HasFocus() || strip.ContainerFocused() {
		t.Fatal("direct Step(1) must focus child 0")
	}
	if !strip.Leave() || strip.HasBarFocus() {
		t.Fatal("Leave after direct Step must drop all dot focus")
	}

	// Changing owner drops container focus.
	strip.FocusContainer()
	strip.Sync(domain.Ref{Kind: "task", ID: "t-other"}, items)
	if strip.HasBarFocus() {
		t.Fatal("Sync with a new owner must clear container focus")
	}
}

func TestDotNounGlyphAndColorOnlyOverridesOnActiveState(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	// Create linked records with plain/resting statuses vs active/alert states.
	must := func(kind, id string, props map[string]any) domain.Ref {
		t.Helper()
		rec, err := h.st.Create(ctx, kind, id, props)
		if err != nil {
			t.Fatalf("create %s:%s: %v", kind, id, err)
		}
		return rec.Ref()
	}

	owner := must("task", "t-glyph-owner", map[string]any{"title": "Glyph owner", "status": "todo", "level": 1, "order": 10})
	// Plain links whose status should NOT override the noun's schema color when ui.dot_noun_glyphs is true.
	plainLink := must("link", "link-fetched", map[string]any{"title": "Fetched docs", "url": "https://example.com", "status": "fetched", "taskId": owner.ID})
	answeredQ := must("question", "q-answered", map[string]any{"title": "Answered Q", "status": "answered", "taskId": owner.ID})
	readyPipe := must("pipeline", "pipe-ready", map[string]any{"title": "Ready Pipe", "status": "ready", "taskId": owner.ID})
	readRep := must("summary_report", "rep-read", map[string]any{"title": "Read Report", "read": true, "taskId": owner.ID})

	// Active/alert links that MUST override color beyond a plain link.
	openQ := must("question", "q-open", map[string]any{"title": "Open Q", "status": "open", "taskId": owner.ID})
	unreadRep := must("summary_report", "rep-unread", map[string]any{"title": "Unread Report", "read": false, "taskId": owner.ID})
	blockedTask := must("task", "t-blocked", map[string]any{"title": "Blocked Parent", "status": "blocked", "level": 1, "order": 5})
	if _, err := h.st.SetProperty(ctx, owner, "parentId", blockedTask.ID); err != nil {
		t.Fatal(err)
	}

	h.screen()
	dots := h.a.dotsForRecord(h.get("task", owner.ID))
	byRef := map[domain.Ref]domain.DotSpec{}
	for _, d := range dots {
		byRef[d.Ref] = d
	}

	// Plain links keep their noun's schema glyph & color with Status cleared so DotBlockBg uses noun color.
	for _, ref := range []domain.Ref{plainLink, answeredQ, readyPipe, readRep} {
		d, ok := byRef[ref]
		if !ok {
			t.Fatalf("missing dot for %s (got %+v)", ref, dots)
		}
		if d.Status != "" {
			t.Errorf("plain link %s kept status override %q; want empty so noun schema color %q is used", ref, d.Status, d.Color)
		}
		sc := h.noun(ref.Kind)
		if d.Glyph != sc.Icon || d.Color != sc.Color {
			t.Errorf("plain link %s = (glyph=%q color=%q), want noun schema (%q, %q)", ref, d.Glyph, d.Color, sc.Icon, sc.Color)
		}
	}

	// Active/alert links carry their alert state override.
	if got := byRef[openQ].Status; got != "open" {
		t.Errorf("open question status = %q, want open", got)
	}
	if got := byRef[unreadRep].Status; got != "needs_input" {
		t.Errorf("unread summary_report status = %q, want needs_input", got)
	}
	if got := byRef[blockedTask].Status; got != "blocked" {
		t.Errorf("blocked task status = %q, want blocked", got)
	}

	// Opt-out setting ui.dot_noun_glyphs = false restores raw status overrides on plain links.
	if _, err := h.st.Create(ctx, "setting", "ui.dot_noun_glyphs", map[string]any{
		"title": "Dot Noun Glyphs", "value": false, "valueType": "bool", "category": "appearance",
	}); err != nil {
		if _, err2 := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_noun_glyphs"}, "value", false); err2 != nil {
			t.Fatal(err2)
		}
	}
	h.screen()
	dotsOff := h.a.dotsForRecord(h.get("task", owner.ID))
	byRefOff := map[domain.Ref]domain.DotSpec{}
	for _, d := range dotsOff {
		byRefOff[d.Ref] = d
	}
	if got := byRefOff[plainLink].Status; got != "fetched" {
		t.Errorf("with ui.dot_noun_glyphs=false, plainLink status = %q, want fetched", got)
	}
	if got := byRefOff[answeredQ].Status; got != "answered" {
		t.Errorf("with ui.dot_noun_glyphs=false, answeredQ status = %q, want answered", got)
	}
}

func TestDotExcludedKindsFiltersUIAndDispatch(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()

	// Add a live pane linked to dotsOwner alongside pr, document, question, parent task.
	h.a.mux.SetStateChangeCallback(nil)
	if _, err := h.a.mux.Spawn(mux.SpawnOptions{
		ID: "pane-excl", Title: "Live Pane", TaskID: dotsOwner.ID, Command: "cat", Cwd: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	h.on(pageTasks, dotsOwner)
	if f := h.dotFacts(); f.Count != 4 {
		t.Fatalf("default dotCount = %d, want 4 (4 links; live pane excluded by noun:pane.showInDotBar=never)", f.Count)
	}

	// Configure ui.dot_excluded_kinds = "pane, pr, harness, turn".
	setExcluded := func(val string) {
		t.Helper()
		ref := domain.Ref{Kind: "setting", ID: "ui.dot_excluded_kinds"}
		if _, err := h.st.Get(ctx, ref); err != nil {
			if _, err := h.st.Create(ctx, "setting", "ui.dot_excluded_kinds", map[string]any{
				"title": "Excluded Dot Kinds", "value": val, "valueType": "string", "category": "appearance",
			}); err != nil {
				t.Fatal(err)
			}
		} else if _, err := h.st.SetProperty(ctx, ref, "value", val); err != nil {
			t.Fatal(err)
		}
		h.screen()
	}

	setExcluded("pane, pr, harness, turn")
	if f := h.dotFacts(); f.Count != 3 {
		t.Fatalf("after excluding pane,pr: dotCount = %d, want 3 (doc, question, peer)", f.Count)
	}
	for _, d := range h.a.dotsForRecord(h.get("task", dotsOwner.ID)) {
		if d.Kind == "pane" || d.Kind == "pr" || d.Kind == "harness" || d.Kind == "turn" {
			t.Errorf("excluded kind %q leaked into dotsForRecord", d.Kind)
		}
	}

	// Verify dispatch dot.list honors ui.dot_excluded_kinds too.
	res, err := h.a.dispatcher.Execute(ctx, "dot.list", map[string]any{"kind": dotsOwner.Kind, "id": dotsOwner.ID})
	if err != nil {
		t.Fatalf("dot.list: %v", err)
	}
	raw, _ := json.Marshal(res.Data)
	var list struct {
		Count int
		Dots  []domain.DotSpec
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if list.Count != 3 {
		t.Fatalf("dispatch dot.list count = %d, want 3 (dots=%+v)", list.Count, list.Dots)
	}
	for _, d := range list.Dots {
		if slices.Contains([]string{"pane", "pr", "harness", "turn"}, d.Kind) {
			t.Errorf("dispatch dot.list leaked excluded kind %q", d.Kind)
		}
	}

	// Verify toggle helper adds and removes cleanly.
	got := toggleDotExcludedKind("pane,harness", "turn")
	if got != "pane,harness,turn" {
		t.Errorf("toggle add = %q, want pane,harness,turn", got)
	}
	got = toggleDotExcludedKind(got, "Harness")
	if got != "pane,turn" {
		t.Errorf("toggle remove = %q, want pane,turn", got)
	}
}

func TestDotStripContainerHighlightRendersFocusChrome(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)

	// Place outer container focus on the synchronized DotStrip and render.
	if !h.a.dots.FocusContainer() {
		t.Fatal("expected FocusContainer to succeed on dotsOwner")
	}
	pal := h.a.ui.cache.palette
	h.a.screen.BeginFrame(pal.Bg)
	h.a.drawRecordDotStrip(4, 2, 60, 1, h.get("task", dotsOwner.ID), true, pal.Bg, pal, "")
	bar := h.a.screen.CellAt(3, 2)
	if bar.Rune != '▌' || bar.FG != pal.Focus || bar.BG != pal.FocusBg {
		t.Fatalf("container focus bar cell = %+v, want ▌ with pal.Focus on pal.FocusBg", bar)
	}
	// Verify child dot blocks stay non-Focus while outer container holds focus.
	for x := 4; x < 30; x++ {
		c := h.a.screen.CellAt(x, 2)
		if c.BG == pal.Focus {
			t.Fatalf("unfocused child dot at x=%d must not use pal.Focus bg", x)
		}
	}
}

func TestFocusPageDirectionalFilterBarIntegration(t *testing.T) {
	h := newUI(t)
	h.press("g", "1")
	h.screen()

	// At top of Focus page, pressing k moves directional focus into the Filter Bar container.
	h.press("k")
	if scr := h.screen(); !strings.Contains(scr, "FILTER BAR") {
		t.Fatalf("expected FILTER BAR container highlight after k at top:\n%s", scr)
	}
	// Pressing enter moves inside the filter bar container.
	h.press("enter")
	if scr := h.screen(); !strings.Contains(scr, "h/l pick") {
		t.Fatalf("expected inside filter bar hint after enter:\n%s", scr)
	}
	// First esc steps back out to outer filter bar container.
	h.press("esc")
	if scr := h.screen(); !strings.Contains(scr, "FILTER BAR") {
		t.Fatalf("first esc must step back to outer FILTER BAR:\n%s", scr)
	}
	// Second esc leaves filter bar back to Focus list.
	h.press("esc")
	if scr := h.screen(); strings.Contains(scr, "FILTER BAR") {
		t.Fatalf("second esc must leave FILTER BAR back to list:\n%s", scr)
	}
}
