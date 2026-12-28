package domain

import (
	"slices"
	"testing"
)

func TestDotPropertySchemaOverridesConventions(t *testing.T) {
	owner := Record{Kind: "case", ID: "root", Props: map[string]any{"taskId": []any{"root", 42, " lost ", " child ", "child"}, "related": []string{"more", "child"}}}
	schema := NounSchema{Properties: []PropertySpec{{Name: "taskId", Type: PropRef, TargetKind: "case"}, {Name: "related", Type: PropRef, TargetKind: "case"}}}
	got := BuildDotSpecs(owner, ParseDotProps(" taskId,\nrelated "), nil, func(ref Ref) (Record, bool) {
		return Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"title": ref.ID + " title", "state": "new"}}, ref.ID != "lost"
	}, func(kind string) (NounSchema, bool) { return schema, true })
	if len(got) != 2 || got[0].Ref != (Ref{Kind: "case", ID: "child"}) || got[1].Ref.ID != "more" || got[0].Edge != "taskId" || got[0].Status != "new" || got[0].Glyph != "◆" || got[0].Color != "cyan" {
		t.Fatalf("unexpected dots: %+v", got)
	}
	if !slices.Equal(ParseDotProps(", "), DefaultDotProps()) {
		t.Fatal("blank property list should use defaults")
	}
}

func TestDotHubRankPrioritizesDeliverablesBeforeWorkAndFineGrained(t *testing.T) {
	for _, artifact := range []string{"page", "document", "pr", "link", "context", "decision", "question", "summary_report", "service"} {
		if got := HubRank(artifact); got != 0 {
			t.Errorf("HubRank(%q) = %d, want 0", artifact, got)
		}
	}
	for _, work := range []string{"task", "lane", "pane", "run", "pipeline", "worktree", "repo", "project"} {
		if got := HubRank(work); got != 1 {
			t.Errorf("HubRank(%q) = %d, want 1", work, got)
		}
	}
	for _, fine := range []string{"file", "code_file", "dir", "snippet", "checklist_item", "check_in", "message", "answer", "change", "profile", "tag", "harness"} {
		if got := HubRank(fine); got != 2 {
			t.Errorf("HubRank(%q) = %d, want 2", fine, got)
		}
	}
}

func TestDotStandardRefTargetsResolveLaneAndArtifactRefs(t *testing.T) {
	owner := Record{
		Kind: "note",
		ID:   "n1",
		Props: map[string]any{
			"laneId":    "lane-1",
			"pageId":    "page-1",
			"linkId":    "link-1",
			"contextId": "ctx-1",
		},
	}
	dots := BuildDotSpecs(owner, []string{"pageId", "linkId", "contextId", "laneId"}, nil, func(ref Ref) (Record, bool) {
		return Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"title": ref.Kind + ":" + ref.ID}}, true
	}, func(string) (NounSchema, bool) { return NounSchema{}, false })
	want := []Ref{
		{Kind: "page", ID: "page-1"},
		{Kind: "link", ID: "link-1"},
		{Kind: "context", ID: "ctx-1"},
		{Kind: "lane", ID: "lane-1"},
	}
	if len(dots) != len(want) {
		t.Fatalf("got %d dots (%+v), want %d", len(dots), dots, len(want))
	}
	for i, w := range want {
		if dots[i].Ref != w {
			t.Errorf("dots[%d].Ref = %s, want %s", i, dots[i].Ref, w)
		}
	}
}

func TestDotOrderFewestFirstAndCoalesce(t *testing.T) {
	if got := ParseDotLayout(""); got != DotLayoutByType {
		t.Errorf("ParseDotLayout(\"\") = %q, want by_type", got)
	}
	if got := ParseDotLayout("line"); got != DotLayoutLine {
		t.Errorf("ParseDotLayout(\"line\") = %q, want line", got)
	}
	if got := ParseDotOrder(""); got != DotOrderQtyAsc {
		t.Errorf("ParseDotOrder(\"\") = %q, want qty_asc", got)
	}
	if got := ParseDotOrder("kind"); got != DotOrderKind {
		t.Errorf("ParseDotOrder(\"kind\") = %q, want kind", got)
	}

	owner := Record{Kind: "task", ID: "t1"}
	recs := map[Ref]Record{
		{Kind: "context", ID: "c1"}:  {Kind: "context", ID: "c1", Props: map[string]any{"title": "C1"}},
		{Kind: "context", ID: "c2"}:  {Kind: "context", ID: "c2", Props: map[string]any{"title": "C2"}},
		{Kind: "context", ID: "c3"}:  {Kind: "context", ID: "c3", Props: map[string]any{"title": "C3"}},
		{Kind: "document", ID: "d1"}: {Kind: "document", ID: "d1", Props: map[string]any{"title": "D1"}},
		{Kind: "document", ID: "d2"}: {Kind: "document", ID: "d2", Props: map[string]any{"title": "D2"}},
		{Kind: "pr", ID: "pr1"}:      {Kind: "pr", ID: "pr1", Props: map[string]any{"title": "PR1"}},
		{Kind: "harness", ID: "h1"}:  {Kind: "harness", ID: "h1", Props: map[string]any{"title": "Claude"}},
	}
	var rels []Relation
	for ref := range recs {
		rels = append(rels, Relation{From: owner.Ref(), Edge: "linked", To: ref})
	}
	got := BuildDotSpecs(owner, nil, rels, func(ref Ref) (Record, bool) {
		r, ok := recs[ref]
		return r, ok
	}, func(string) (NounSchema, bool) { return NounSchema{}, false })
	wantKinds := []string{"pr", "document", "document", "context", "context", "context", "harness"}
	gotKinds := make([]string, len(got))
	for i, d := range got {
		gotKinds[i] = d.Kind
	}
	if !slices.Equal(gotKinds, wantKinds) {
		t.Fatalf("qty_asc kinds = %v, want %v", gotKinds, wantKinds)
	}

	// Opt-out DotOrderKind restores HubRank + alphabetical kind order.
	OrderDotSpecs(got, 0, DotOrderKind)
	wantAlpha := []string{"context", "context", "context", "document", "document", "pr", "harness"}
	for i, d := range got {
		gotKinds[i] = d.Kind
	}
	if !slices.Equal(gotKinds, wantAlpha) {
		t.Fatalf("kind order = %v, want %v", gotKinds, wantAlpha)
	}

	// CoalesceDotKinds merges split runs while preserving first-seen kind order.
	mixed := []DotSpec{
		{Ref: Ref{Kind: "task", ID: "t-parent"}, Kind: "task"},
		{Ref: Ref{Kind: "pr", ID: "pr-1"}, Kind: "pr"},
		{Ref: Ref{Kind: "task", ID: "t-rel"}, Kind: "task"},
	}
	coalesced := CoalesceDotKinds(mixed)
	groups := GroupDotsByKind(coalesced)
	if len(groups) != 2 || groups[0].Kind != "task" || groups[0].Start != 0 || len(groups[0].Dots) != 2 || groups[1].Kind != "pr" || groups[1].Start != 2 {
		t.Fatalf("unexpected groups after coalesce: %+v", groups)
	}
}
