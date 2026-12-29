package prompts

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type snapWithDictations struct {
	stubSnap
	dictations []domain.Record
}

func (s snapWithDictations) Latest(kind string, limit int) []domain.Record {
	if kind == domain.DictationKind {
		if limit > 0 && len(s.dictations) > limit {
			return s.dictations[:limit]
		}
		return s.dictations
	}
	return s.stubSnap.Latest(kind, limit)
}

func TestDictationsAppearInPromptsPageUnifiedAndDeduplicated(t *testing.T) {
	base := sampleSnap()
	base.prompts = append(base.prompts, domain.Record{
		Kind: "prompt", ID: "prompt-dict-1",
		Props: map[string]any{
			"title":       "Mirrored voice prompt",
			"body":        "Ship the unified picker",
			"category":    "general",
			"source":      "dictation",
			"dictationId": "dict-1",
			"tags":        []string{"dictation"},
		},
	})
	s := snapWithDictations{
		stubSnap: base,
		dictations: []domain.Record{
			// Already mirrored by prompt-dict-1 -> must not duplicate.
			{Kind: domain.DictationKind, ID: "dict-1", Props: map[string]any{"title": "Mirrored voice prompt", "transcript": "Ship the unified picker", "promptId": "prompt-dict-1"}},
			// Legacy un-mirrored dictation -> must appear alongside saved prompts.
			{Kind: domain.DictationKind, ID: "dict-legacy", Props: map[string]any{"title": "Legacy voice note", "transcript": "Check the logs"}},
		},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Root now includes the Dictations folder at index 3.
	f := p.Facts(s)
	if f.Cursor.Size != 4 {
		t.Fatalf("root folder count with dictations = %d, want 4", f.Cursor.Size)
	}

	// Open Dictations folder (row 3) and verify both unique dictations appear with 🎙 badge.
	p.Do(page.Select{Index: 3}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f = p.Facts(s)
	if f.Extra["path"] != "dictations" || f.Cursor.Size != 3 {
		t.Fatalf("Dictations folder: path=%q size=%d, want dictations & 3 (Back + 2 unique dictations)", f.Extra["path"], f.Cursor.Size)
	}

	sc := render.NewScreen(120, 30)
	p.Do(page.Select{Index: 1}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 30}, Palette: render.DefaultPalette()}, s)
	txt := renderText(sc)
	if !strings.Contains(txt, "DICTATION") || !strings.Contains(txt, "Legacy voice note") {
		t.Fatalf("expected DICTATION badge and legacy dictation in rendered Prompts page:\n%s", txt)
	}
}
