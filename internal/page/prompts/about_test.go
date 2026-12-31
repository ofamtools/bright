package prompts

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorAboutForFoldersBackAndEmpty(t *testing.T) {
	s := &stubSnap{
		prompts: []domain.Record{
			{Kind: "prompt", ID: "p1", Props: map[string]any{"title": "Code Review", "category": "general", "body": "Review diff"}},
		},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 110, H: 30}, s)

	// Root starts on a folder row -> HasFocused=false (preserves !hasFocus enter binding) + non-nil About.
	f := p.Facts(s)
	if f.HasFocused {
		t.Fatalf("folder row must keep HasFocused=false, got %+v", f.Focused)
	}
	if f.About == nil || f.About.Title == "" || len(f.About.Facts) == 0 {
		t.Fatalf("folder row About = %+v, want non-empty About card", f.About)
	}

	// Drill into folder -> first row is Back -> About card for parent navigation.
	p.Do(page.Command{Name: "activate"}, s)
	fb := p.Facts(s)
	if fb.HasFocused || fb.Extra["rowKind"] != "back" || fb.About == nil || fb.About.Line != "Return to parent folder" {
		t.Fatalf("back row Facts = HasFocused:%v rowKind:%q About:%+v", fb.HasFocused, fb.Extra["rowKind"], fb.About)
	}

	// Return to root, then empty search -> About card explaining empty filter.
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Search{Paste: "zzzz-no-match"}, s)
	p.Do(page.Settle{W: 110, H: 30}, s)
	fe := p.Facts(s)
	if fe.HasFocused || fe.About == nil || fe.About.Title != "Prompts" {
		t.Fatalf("empty search Facts = HasFocused:%v About:%+v", fe.HasFocused, fe.About)
	}
}
