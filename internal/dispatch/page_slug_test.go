package dispatch

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestWritingAPageAgainKeepsItsPinAndSummary(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := New(st, catalog.NewDefault(), nil, nil)
	for _, args := range []map[string]any{
		{"title": "Audit", "slug": "audit", "body": "one", "summary": "All fine", "pinned": true},
		{"title": "Audit", "slug": "audit", "body": "two"},
	} {
		if _, err := d.Execute(t.Context(), "page.create", args); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := st.Get(t.Context(), domain.Ref{Kind: "page", ID: "audit"})
	if err != nil {
		t.Fatal(err)
	}
	if !rec.BoolProp("pinned") || rec.StringProp("summary") != "All fine" || rec.StringProp("body") != "two" {
		t.Errorf("the page is now %v", rec.Props)
	}
}
