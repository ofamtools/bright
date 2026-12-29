package pipeline

import "testing"

func TestLookupFieldParsesTrailingJSONAfterStderrPrefix(t *testing.T) {
	out := "put-news: not_news_fault (not the fault of news; deferring to full test)\n{\n  \"commit\": \"fa7be77a7f96cf46e54204424198ee10fbf86c09\"\n}\n"
	got, ok := lookupField(out, "commit")
	if !ok || got != "fa7be77a7f96cf46e54204424198ee10fbf86c09" {
		t.Fatalf("lookupField(trailing JSON, commit) = (%v, %v), want commit SHA", got, ok)
	}
	plain, ok := lookupField(`{"commit":"abc123"}`, "commit")
	if !ok || plain != "abc123" {
		t.Fatalf("lookupField(pure JSON, commit) = (%v, %v), want abc123", plain, ok)
	}
	if _, ok := lookupField("not json at all", "commit"); ok {
		t.Fatalf("expected non-JSON output to return ok=false")
	}
}
