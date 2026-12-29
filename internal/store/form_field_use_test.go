package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A property whose type is an own form field works like one of the type it is based on.
func TestAnOwnFormFieldIsReadByRelinkAndTags(t *testing.T) {
	ctx, st := seededStore(t)
	mustCreate(t, st, "form_field", "buddy", map[string]any{"title": "Buddy", "base": "ref", "targetKind": "task"})
	mustCreate(t, st, "form_field", "story", map[string]any{"title": "Story", "base": "markdown"})
	mustCreate(t, st, "noun", "trip", map[string]any{"title": "trip", "properties": []any{
		map[string]any{"name": "title", "type": "string"},
		map[string]any{"name": "withTask", "type": "buddy"},
		map[string]any{"name": "tale", "type": "story"},
	}})
	mustCreate(t, st, "task", "task-old", map[string]any{"title": "Old"})
	trip := mustCreate(t, st, "trip", "trip-1", map[string]any{"title": "Rome", "withTask": "task-old", "tale": "It was #sunny there"})
	if !trip.HasTag("sunny") {
		t.Errorf("the tag in a text of an own type was not read: %v", trip.Tags())
	}
	if _, err := st.Relink(ctx, domain.Ref{Kind: "task", ID: "task-old"}, domain.Ref{Kind: "task", ID: "task-new"}); err != nil {
		t.Fatal(err)
	}
	after, err := st.Get(ctx, trip.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if got := after.StringProp("withTask"); got != "task-new" {
		t.Errorf("after the rename the trip is with %q", got)
	}
}
