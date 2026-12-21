package catalog

import "testing"

func TestCatalogSearchAndLookup(t *testing.T) {
	cat := NewDefault()
	all := cat.All()
	if len(all) < 35 {
		t.Fatalf("expected rich built-in catalog, got %d actions", len(all))
	}
	spec, ok := cat.FindByNounVerb("pr", "review")
	if !ok || spec.ID != "pr.review" {
		t.Fatalf("expected pr.review, got %+v ok=%v", spec, ok)
	}
	hits := cat.Search("transcribe")
	if len(hits) == 0 || hits[0].ID != "video.transcribe" {
		t.Fatalf("expected video.transcribe search hit, got %+v", hits)
	}
	// Verify every minor mode has actions
	for _, mode := range []string{"minor.pr", "minor.slack_message", "minor.video", "minor.link", "minor.task", "minor.pane", "minor.turn", "minor.pipeline"} {
		if len(cat.ForMode(mode)) == 0 {
			t.Fatalf("expected actions for %s", mode)
		}
	}
}
