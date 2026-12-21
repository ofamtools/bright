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
