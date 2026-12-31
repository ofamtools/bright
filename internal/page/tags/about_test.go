package tags

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorExposesSavedTagRecordAndAdHocAbout(t *testing.T) {
	schemas := []domain.NounSchema{
		{
			Kind: "tag", Plural: "Tags",
			Properties: []domain.PropertySpec{
				{Name: "name", Type: domain.PropString, Label: "Name"},
				{Name: "description", Type: domain.PropString, Label: "Description"},
			},
		},
	}

	// Ad-hoc tag (used on records, not yet saved as a tag record) -> rich About card.
	adHocSnap := snap{
		schemas: schemas,
		uses:    map[string]int{"urgent": 4},
	}
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, adHocSnap)
	f := p.Facts(adHocSnap)
	if f.HasFocused {
		t.Fatalf("ad-hoc tag should not set HasFocused, got %+v", f.Focused)
	}
	if f.About == nil || f.About.Title != "#urgent" || len(f.About.Facts) == 0 {
		t.Fatalf("ad-hoc tag About = %+v", f.About)
	}

	// Saved tag record -> real tag domain.Record.
	savedSnap := snap{
		schemas: schemas,
		records: []domain.Record{
			{Kind: "tag", ID: "tag-urgent", Props: map[string]any{"name": "urgent", "description": "Needs action"}},
		},
		uses: map[string]int{"urgent": 4},
	}
	p2 := Spec().New()
	p2.Do(page.Settle{W: 120, H: 30}, savedSnap)
	fs := p2.Facts(savedSnap)
	if !fs.HasFocused || fs.Focused.Kind != "tag" || fs.Focused.ID != "tag-urgent" {
		t.Fatalf("saved tag Facts = HasFocused:%v Focused:%+v", fs.HasFocused, fs.Focused)
	}

	// Empty tags list -> About card.
	emptySnap := snap{schemas: schemas}
	p3 := Spec().New()
	p3.Do(page.Settle{W: 120, H: 30}, emptySnap)
	if fe := p3.Facts(emptySnap); fe.HasFocused || fe.About == nil || fe.About.Title != "Tags" {
		t.Fatalf("empty tags Facts = HasFocused:%v About:%+v", fe.HasFocused, fe.About)
	}
}
