package releases

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorAboutForEarlierFoldHeaderAndEmpty(t *testing.T) {
	// Empty releases -> About card.
	empty := &store{recs: map[string][]domain.Record{}}
	pEmpty := Spec().New()
	pEmpty.Do(page.Settle{W: 120, H: 30}, empty)
	if f := pEmpty.Facts(empty); f.HasFocused || f.About == nil || f.About.Title != "Releases" {
		t.Fatalf("empty releases Facts = HasFocused:%v About:%+v", f.HasFocused, f.About)
	}

	// Folded EARLIER header row -> About card describing folded group.
	old := now.Add(-48 * time.Hour)
	st := &store{
		recs: map[string][]domain.Record{
			"repo": {
				{Kind: "repo", ID: "repo-1", Props: map[string]any{"title": "mabuchii"}},
			},
			"release": {
				{
					Kind: "release", ID: "rel-old", UpdatedAt: old, CreatedAt: old,
					Props: map[string]any{
						"repoId": "repo-1", "version": "v0.1.0",
						"state": domain.ReleaseOut, "brought": "Initial",
						"finishedAt": old.Format(time.RFC3339),
					},
				},
			},
		},
	}
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, st)
	f := p.Facts(st)
	if f.HasFocused {
		t.Fatalf("EARLIER fold header must keep HasFocused=false, got %+v", f.Focused)
	}
	if f.About == nil || f.About.Title != "Earlier Releases" || f.About.Line != "Folded group" {
		t.Fatalf("EARLIER fold header About = %+v", f.About)
	}
}
