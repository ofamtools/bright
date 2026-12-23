package signals

import (
	"context"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestExtractorCapturesPRLinkDocSnippetAndQuestion(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	ext := NewExtractor(st)
	sample := `
Opened PR https://github.com/acme/bright/pull/99 and checked https://go.dev/doc/effective_go
Wrote design doc to docs/design-principles-and-architecture.md
` + "```go\nfunc Hello() string { return \"hi\" }\n```" + `
Should I run the full migration now? [y/n]
`
	n := ext.Scan(ctx, "pane-1", "task-01", sample)
	if n != 5 {
		t.Fatalf("expected 5 captured signals (pr, link, doc, snippet, question), got %d", n)
	}
	// Idempotent on rescan
	if n2 := ext.Scan(ctx, "pane-1", "task-01", sample); n2 != 0 {
		t.Fatalf("expected 0 duplicate captures on rescan, got %d", n2)
	}

	for _, kind := range []string{"pr", "link", "document", "snippet", "question"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil || len(recs) == 0 {
			t.Fatalf("expected captured %s record, got len=%d err=%v", kind, len(recs), err)
		}
		if recs[0].StringProp("taskId") != "task-01" || recs[0].StringProp("paneId") != "pane-1" {
			t.Fatalf("%s missing task/pane link: %+v", kind, recs[0].Props)
		}
	}
}

func TestExtractorInheritsProjectFromPaneAndTask(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	proj, _ := st.Create(ctx, "project", "proj-sig", map[string]any{"title": "Signal Project"})
	tk, _ := st.Create(ctx, "task", "task-sig", map[string]any{"title": "Signal Task", "projectId": proj.ID})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	ext := NewExtractor(st)
	if n := ext.Scan(ctx, "pane-sig", tk.ID, "See https://example.com/spec and docs/spec.md"); n != 2 {
		t.Fatalf("expected 2 captured signals, got %d", n)
	}
	for _, kind := range []string{"link", "document"} {
		recs, _ := st.List(ctx, domain.Query{Kind: kind})
		if len(recs) == 0 {
			t.Fatalf("missing %s", kind)
		}
		rels, _ := st.Related(ctx, recs[0].Ref(), "in_project")
		if len(rels) != 1 || rels[0].To != proj.Ref() {
			t.Fatalf("expected %s to inherit project %s, got rels=%+v", recs[0].Ref(), proj.ID, rels)
		}
	}
}
