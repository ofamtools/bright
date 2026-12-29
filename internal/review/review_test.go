package review

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/dedup"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openReviewStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestCheckCaptureDedupAndIgnore(t *testing.T) {
	ctx := context.Background()
	st := openReviewStore(t)

	// Default glob rule drops bright pipeline run files.
	chk := CheckCapture(ctx, st, "document", map[string]any{"path": "/Users/me/.local/share/bright/runs/run-1/out.md"}, nil)
	if !chk.Ignored {
		t.Fatalf("expected default bright runs glob to ignore capture, got %+v", chk)
	}

	// Content-hash dedup reuses existing record for identical long content.
	body := strings.Repeat("important architectural context invariant ", 3)
	props := map[string]any{"title": "Auth Rule", "body": body}
	c1 := CheckCapture(ctx, st, "context", props, []string{"proj-1"})
	if c1.Ignored || c1.Duplicate || c1.ContentHash == "" {
		t.Fatalf("first capture check = %+v, want fresh hash", c1)
	}
	StampCapture("context", props, c1.ContentHash)
	created, err := st.Create(ctx, "context", "", props)
	if err != nil {
		t.Fatal(err)
	}

	c2 := CheckCapture(ctx, st, "context", map[string]any{"title": "Duplicate Auth Rule", "body": body}, []string{"proj-2"})
	if !c2.Duplicate || c2.Existing.ID != created.ID {
		t.Fatalf("second capture check = %+v, want duplicate of %s", c2, created.ID)
	}

	// Reviewing as ignored creates a hash ignore_rule and blocks future captures.
	updated, rule, _, err := ReviewItem(ctx, st, map[string]any{
		"kind": "context", "id": created.ID, "status": dedup.ReviewIgnored,
	})
	if err != nil || updated.StringProp("reviewStatus") != dedup.ReviewIgnored || rule == nil {
		t.Fatalf("ReviewItem ignored = (%+v, %+v, %v)", updated, rule, err)
	}
	if rule.StringProp("matchKind") != dedup.MatchKindHash || rule.StringProp("pattern") != c1.ContentHash {
		t.Fatalf("auto ignore rule = %+v, want hash %s", rule.Props, c1.ContentHash)
	}
	c3 := CheckCapture(ctx, st, "context", map[string]any{"title": "Again", "body": body}, nil)
	if !c3.Ignored {
		t.Fatalf("expected ignored capture after ReviewItem(ignored), got %+v", c3)
	}
}

func TestReviewItemTriageActions(t *testing.T) {
	ctx := context.Background()
	st := openReviewStore(t)
	proj, err := st.Create(ctx, "project", "proj-demo", map[string]any{"title": "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := st.Create(ctx, "document", "doc-1", map[string]any{"title": "Spec", "body": "hello spec"})
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _, err := ReviewItem(ctx, st, map[string]any{
		"kind": "document", "id": doc.ID, "status": dedup.ReviewAdded, "pin": true, "star": true, "projectId": proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.StringProp("reviewStatus") != dedup.ReviewAdded || !rec.BoolProp("pinned") || !rec.BoolProp("starred") {
		t.Fatalf("unexpected reviewed record props: %+v", rec.Props)
	}
	rels, _ := st.Related(ctx, doc.Ref(), "in_project")
	if len(rels) == 0 {
		t.Fatal("expected in_project relation after ReviewItem(added)")
	}
	if ExcludeFromProjectContext(rec, false) {
		t.Fatal("added item should not be excluded from project context")
	}
	dismissed, _, _, err := ReviewItem(ctx, st, map[string]any{"kind": "document", "id": doc.ID, "status": dedup.ReviewDismissed})
	if err != nil {
		t.Fatal(err)
	}
	if !ExcludeFromProjectContext(dismissed, false) || ExcludeFromProjectContext(dismissed, true) {
		t.Fatal("dismissed item exclusion mismatch")
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "document", ID: doc.ID}); err != nil {
		t.Fatal(err)
	}
}
