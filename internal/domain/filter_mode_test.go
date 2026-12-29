package domain

import (
	"slices"
	"testing"
)

func TestMatchSpansAcrossModes(t *testing.T) {
	// Substring mode: case-insensitive, multiple non-overlapping hits.
	got := MatchSpans("go", "Go tools for golang", "substring")
	want := []Span{{Start: 0, End: 2}, {Start: 13, End: 15}}
	if !slices.Equal(got, want) {
		t.Fatalf("substring spans = %+v, want %+v", got, want)
	}

	// Fuzzy mode: prefers contiguous substring when present.
	got = MatchSpans("out", "Alpha Outliner", "fuzzy")
	want = []Span{{Start: 6, End: 9}}
	if !slices.Equal(got, want) {
		t.Fatalf("fuzzy contiguous spans = %+v, want %+v", got, want)
	}

	// Fuzzy mode: tightest subsequence spans merged when consecutive.
	got = MatchSpans("aou", "Alpha Outliner", "fuzzy")
	want = []Span{{Start: 0, End: 1}, {Start: 6, End: 8}}
	if !slices.Equal(got, want) {
		t.Fatalf("fuzzy subsequence spans = %+v, want %+v", got, want)
	}

	// Regex mode: Unicode-safe rune offsets.
	got = MatchSpans(`gamma\s+\d+`, "◆ Gamma 42 ready", "regex")
	want = []Span{{Start: 2, End: 10}}
	if !slices.Equal(got, want) {
		t.Fatalf("regex unicode spans = %+v, want %+v", got, want)
	}

	// Invalid regex never panics and yields nil spans.
	if spans := MatchSpans("[unclosed", "Alpha", "regex"); len(spans) != 0 {
		t.Fatalf("invalid regex must return no spans, got %+v", spans)
	}

	// Exact mode: highlights entire string on case-insensitive equality only.
	got = MatchSpans("ctrl+r", "CTRL+R", "exact")
	want = []Span{{Start: 0, End: 6}}
	if !slices.Equal(got, want) {
		t.Fatalf("exact spans = %+v, want %+v", got, want)
	}
	if spans := MatchSpans("ctrl", "ctrl+r", "exact"); len(spans) != 0 {
		t.Fatalf("exact mode must not match partial string, got %+v", spans)
	}
}

func TestApplicableAndCycleFilterModesForBindings(t *testing.T) {
	globalModes := ApplicableFilterModes(nil, "")
	if len(globalModes) != 5 {
		t.Fatalf("expected 5 default global modes (fuzzy/substring/regex/exact/facet), got %d: %+v", len(globalModes), globalModes)
	}
	wantGlobal := []string{"fuzzy", "substring", "regex", "exact", "facet"}
	for i, id := range wantGlobal {
		if globalModes[i].ID != id {
			t.Fatalf("global mode[%d] = %q, want %q (%+v)", i, globalModes[i].ID, id, globalModes)
		}
	}

	bindingModes := ApplicableFilterModes(nil, "binding")
	if len(bindingModes) != 7 {
		t.Fatalf("expected 7 binding modes (5 global + key + action), got %d: %+v", len(bindingModes), bindingModes)
	}
	cur := bindingModes[0].ID
	var seen []string
	for range bindingModes {
		seen = append(seen, cur)
		cur = CycleFilterMode(bindingModes, cur).ID
	}
	wantCycle := []string{"fuzzy", "substring", "regex", "exact", "facet", "binding.key", "binding.action"}
	if !slices.Equal(seen, wantCycle) {
		t.Fatalf("binding cycle = %v, want %v", seen, wantCycle)
	}
	if cur != "fuzzy" {
		t.Fatalf("expected wrap back to fuzzy, got %q", cur)
	}
}

func TestFilterMatcherFieldScopedBindings(t *testing.T) {
	recKeyHit := Record{
		ID:   "bind.modal.filter_mode.insert",
		Kind: "binding",
		Props: map[string]any{
			"key":    "ctrl+r",
			"action": "ui.filter_mode.cycle",
			"label":  "filter mode",
		},
	}
	recActionHit := Record{
		ID:   "bind.other",
		Kind: "binding",
		Props: map[string]any{
			"key":    "g f",
			"action": "ctrl+r.helper",
			"label":  "Open ctrl+r docs",
		},
	}

	modes := ApplicableFilterModes(nil, "binding")
	keySpec := ResolveFilterMode(modes, "binding.key")
	keyMatcher := CompileFilterMode(keySpec, "ctrl+r")

	if _, ok := keyMatcher.MatchRecord(recKeyHit, "label"); !ok {
		t.Fatal("binding.key mode must match binding whose key is ctrl+r")
	}
	if _, ok := keyMatcher.MatchRecord(recActionHit, "label"); ok {
		t.Fatal("binding.key mode must NOT match binding whose key is 'g f' even when action/label contains 'ctrl+r'")
	}
	if spans := keyMatcher.SpansForField("key", "ctrl+r"); len(spans) != 1 || spans[0] != (Span{Start: 0, End: 6}) {
		t.Fatalf("expected full highlight on key field, got %+v", spans)
	}
	if spans := keyMatcher.SpansForField("action", "ctrl+r.helper"); len(spans) != 0 {
		t.Fatalf("binding.key mode must not highlight non-key fields, got %+v", spans)
	}

	actionSpec := ResolveFilterMode(modes, "binding.action")
	actionMatcher := CompileFilterMode(actionSpec, "filter")
	if _, ok := actionMatcher.MatchRecord(recKeyHit, "label"); !ok {
		t.Fatal("binding.action mode must match action/label containing 'filter'")
	}
	if spans := actionMatcher.SpansForField("key", "filter"); len(spans) != 0 {
		t.Fatalf("binding.action mode must not highlight key field, got %+v", spans)
	}
	if spans := actionMatcher.SpansForField("label", "filter mode"); len(spans) != 1 {
		t.Fatalf("binding.action mode must highlight label field, got %+v", spans)
	}
}

func TestFilterModeFromRecordRespectsCustomAndNeverFocusColor(t *testing.T) {
	custom := Record{
		ID:   "task.exact_title",
		Kind: "filter_mode",
		Props: map[string]any{
			"name":       "Exact Title",
			"targetKind": "task",
			"matchType":  "exact",
			"fields":     []any{"title", "body"},
			"badge":      "EXACT",
			"color":      "focus", // forbidden color must be sanitized
			"order":      25,
			"enabled":    true,
		},
	}
	spec := FilterModeFromRecord(custom)
	if spec.MatchType != "exact" || !slices.Equal(spec.Fields, []string{"title", "body"}) {
		t.Fatalf("unexpected parsed spec: %+v", spec)
	}
	if spec.EffectiveColor() == "focus" {
		t.Fatal("filter mode color must never resolve to exclusive Focus token")
	}
}

func TestFilterImmunityPreservesInsertTargetAndAncestors(t *testing.T) {
	records := []Record{
		{ID: "root-a", Kind: "task", Props: map[string]any{"title": "Alpha Root"}},
		{ID: "child-a1", Kind: "task", Props: map[string]any{"title": "Unrelated draft", "parentId": "root-a"}},
		{ID: "root-b", Kind: "task", Props: map[string]any{"title": "Beta Match"}},
		{ID: "root-c", Kind: "task", Props: map[string]any{"title": "Gamma Hidden"}},
	}
	matcher := CompileFilterMode(ResolveFilterMode(nil, "substring"), "beta")

	// Outside insert mode: only "Beta Match" survives.
	normal := FilterRecordsWithImmunity(records, matcher, "title", "parentId", FilterImmunity{Editing: false, ActiveID: "child-a1"})
	if len(normal) != 1 || normal[0].ID != "root-b" {
		t.Fatalf("non-editing filter expected [root-b], got %+v", normal)
	}

	// Inside insert mode editing "child-a1": child-a1 AND its ancestor root-a stay visible alongside Beta Match!
	editing := FilterRecordsWithImmunity(records, matcher, "title", "parentId", FilterImmunity{Editing: true, ActiveID: "child-a1"})
	gotIDs := make([]string, len(editing))
	for i, r := range editing {
		gotIDs[i] = r.ID
	}
	wantIDs := []string{"root-a", "child-a1", "root-b"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("insert-mode immunity expected %v, got %v", wantIDs, gotIDs)
	}
}

// As a search a mode lets every text through and still marks what matches.
func TestKeepingRowsMarksAndHidesNothing(t *testing.T) {
	fuzzy := ResolveFilterMode(nil, "fuzzy")
	search := CompileFilterMode(fuzzy.KeepingRows().KeepingRows(), "beta")
	if _, ok := search.MatchText("Alpha"); !ok || len(search.Spans("Beta Bug")) == 0 {
		t.Fatal("a search hides a row or does not mark its match")
	}
	if back := fuzzy.KeepingRows().Narrowing(); back.ID != fuzzy.ID || back.KeepsRows() {
		t.Fatalf("back as a filter it is %+v", back)
	}
	if _, ok := CompileFilterMode(fuzzy, "beta").MatchText("Alpha"); ok {
		t.Fatal("the filter lets a row through that does not match")
	}
}

func TestMatchFilterAndStructuredFacetMode(t *testing.T) {
	tasks := []Record{
		{
			ID:   "t-1",
			Kind: "task",
			Props: map[string]any{
				"title":     "Fix login redirect crash",
				"status":    "todo",
				"projectId": "bright",
				"tags":      []any{"bug", "auth"},
			},
		},
		{
			ID:   "t-2",
			Kind: "task",
			Props: map[string]any{
				"title":     "Finish login cleanup",
				"status":    "done",
				"projectId": "bright",
				"tags":      []any{"bug"},
			},
		},
		{
			ID:   "t-3",
			Kind: "lane",
			Props: map[string]any{
				"title":      "Login performance lane",
				"laneStatus": "running",
				"projectId":  "other",
				"tags":       []any{"perf"},
			},
		},
	}

	// Canonical MatchFilter covers Fuzzy, Contains/Substring, Exact, Regex, and Facet.
	if _, ok := MatchFilter(ResolveFilterMode(nil, "fuzzy"), "flrc", "Fix login redirect crash"); !ok {
		t.Fatal("fuzzy MatchFilter must match subsequence")
	}
	if _, ok := MatchFilter(ResolveFilterMode(nil, "contains"), "redirect", "Fix login redirect crash"); !ok {
		t.Fatal("contains alias must normalize to substring and match")
	}
	if _, ok := MatchFilter(ResolveFilterMode(nil, "exact"), "fix login redirect crash", "Fix login redirect crash"); !ok {
		t.Fatal("exact MatchFilter must match case-insensitive exact text")
	}
	if _, ok := MatchFilter(ResolveFilterMode(nil, "exact"), "redirect", "Fix login redirect crash"); ok {
		t.Fatal("exact MatchFilter must reject partial match")
	}
	if _, ok := MatchFilter(ResolveFilterMode(nil, "regex"), `login\s+redirect`, "Fix login redirect crash"); !ok {
		t.Fatal("regex MatchFilter must match RE2 pattern")
	}

	facetSpec := ResolveFilterMode(nil, "facet")
	// Combined key:val + #tag + !negation + free-text term.
	m := CompileFilterMode(facetSpec, `status:todo kind:task project:bright #bug !done login`)
	if _, ok := m.MatchRecord(tasks[0], "title"); !ok {
		t.Fatal("facet query must match t-1")
	}
	if _, ok := m.MatchRecord(tasks[1], "title"); ok {
		t.Fatal("facet query with status:todo and !done must exclude t-2")
	}
	if _, ok := m.MatchRecord(tasks[2], "title"); ok {
		t.Fatal("facet query with kind:task must exclude lane t-3")
	}

	// Negated tag & comma-OR field values.
	mOr := CompileFilterMode(facetSpec, `status:todo,running !#perf`)
	if _, ok := mOr.MatchRecord(tasks[0], "title"); !ok {
		t.Fatal("status:todo,running !#perf must match t-1")
	}
	if _, ok := mOr.MatchRecord(tasks[1], "title"); ok {
		t.Fatal("status:todo,running must exclude done t-2")
	}
	if _, ok := mOr.MatchRecord(tasks[2], "title"); ok {
		t.Fatal("!#perf must exclude t-3")
	}

	// Pure negation query keeps non-matching items.
	mNeg := CompileFilterMode(facetSpec, `!done`)
	if _, ok := mNeg.MatchRecord(tasks[0], "title"); !ok {
		t.Fatal("!done must keep todo task t-1")
	}
	if _, ok := mNeg.MatchRecord(tasks[1], "title"); ok {
		t.Fatal("!done must exclude done task t-2")
	}

	// Facet pills and pill badge rendering.
	pills := m.FacetPills()
	wantPills := []string{"status:todo", "kind:task", "project:bright", "#bug", "!done"}
	gotPills := make([]string, len(pills))
	for i, p := range pills {
		gotPills[i] = p.Label
	}
	if !slices.Equal(gotPills, wantPills) {
		t.Fatalf("FacetPills() = %v, want %v", gotPills, wantPills)
	}
	if lbl, col := m.PillBadge("^k"); lbl != "⌕ FACET · ^k" || col != "blue" {
		t.Fatalf("PillBadge() = (%q, %q), want (%q, %q)", lbl, col, "⌕ FACET · ^k", "blue")
	}
	if lbl, _ := m.PillBadge(""); lbl != "⌕ FACET" {
		t.Fatalf("PillBadge without a key = %q", lbl)
	}

	// Spans highlight positive terms and never highlight negated exclusions.
	spans := m.Spans("Fix login bug done")
	if len(spans) == 0 {
		t.Fatal("facet Spans must highlight positive terms")
	}
	for _, sp := range spans {
		if sp.Start >= 14 { // "done" starts at 14
			t.Fatalf("facet Spans must not highlight negated !done term: %+v", spans)
		}
	}

	// MatchText / MatchFields also support facet queries for pickers and Show spots.
	mText := CompileFilterMode(facetSpec, `login !cleanup #bug`)
	if _, ok := mText.MatchText("Fix login #bug crash"); !ok {
		t.Fatal("facet MatchText must match positive text + #tag without negated word")
	}
	if _, ok := mText.MatchText("Finish login #bug cleanup"); ok {
		t.Fatal("facet MatchText must exclude negated word")
	}
}

func TestCustomFilterModeRecordsCreateReorderDisable(t *testing.T) {
	recs := append(DefaultFilterModeRecords(),
		Record{
			ID:   "custom.priority",
			Kind: "filter_mode",
			Props: map[string]any{
				"name":       "Priority Exact",
				"targetKind": "*",
				"matchType":  "exact",
				"badge":      "PRIO",
				"color":      "rose",
				"order":      5,
				"enabled":    true,
			},
		},
		Record{
			ID:   "custom.disabled",
			Kind: "filter_mode",
			Props: map[string]any{
				"name":       "Disabled Mode",
				"targetKind": "*",
				"matchType":  "substring",
				"badge":      "OFF",
				"order":      1,
				"enabled":    false,
			},
		},
	)
	modes := ApplicableFilterModes(recs, "task")
	if modes[0].ID != "custom.priority" {
		t.Fatalf("expected custom.priority (order 5) first, got %q", modes[0].ID)
	}
	for _, m := range modes {
		if m.ID == "custom.disabled" {
			t.Fatal("disabled custom filter_mode must not appear in ApplicableFilterModes")
		}
	}
}
