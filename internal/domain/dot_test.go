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
