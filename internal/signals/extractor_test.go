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
