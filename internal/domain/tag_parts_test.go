package domain

import (
	"slices"
	"testing"
)

func TestSharedSchemaEveryNounSortsFieldNamesAlphabetically(t *testing.T) {
	schemas := []NounSchema{
		{
			Kind: "task",
			Properties: []PropertySpec{
				{Name: "title", Type: PropString},
				{Name: "status", Type: PropString},
				{Name: "path", Label: "File Path", Type: PropPath},
				{Name: "description", Type: PropText},
			},
		},
		{
			Kind: "queue_entry",
			Properties: []PropertySpec{
				{Name: "title", Type: PropString},
				{Name: "status", Type: PropString},
				{Name: "path", Label: "Folder", Type: PropPath},
				{Name: "description", Type: PropText},
			},
		},
		{
			Kind: "document",
			Properties: []PropertySpec{
				{Name: "title", Type: PropString},
				{Name: "description", Type: PropText},
			},
		},
	}

	got, ok := TagPartSchema(schemas, TagFills, TagEveryNoun)
	if !ok {
		t.Fatal("TagPartSchema(EveryNoun) returned ok=false")
	}
	names := make([]string, len(got.Properties))
	for i, p := range got.Properties {
		names[i] = p.Name
	}
	want := []string{"description", "path", "status", "title"}
	if !slices.Equal(names, want) {
		t.Fatalf("Every noun properties = %v, want alphabetical %v", names, want)
	}
	// Conflicting noun-specific labels ("File Path" vs "Folder") must not leak into Every noun.
	if ps, found := got.PropertySpec("path"); !found || ps.Label != "" {
		t.Fatalf("path spec in Every noun should clear conflicting noun-specific label, got %+v", ps)
	}
}
