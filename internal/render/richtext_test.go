package render

import (
	"testing"

	"bright/internal/vt"
)

func TestParseRichTextAndDrawHighlightsTermsSettingsAndKeys(t *testing.T) {
	line := "Added [[Thread Cards]] (`ui.tasks_thread_cards`) and **Indicators Help** (g ?) + ui.about_changelog"
	spans := ParseRichText(line)

	got := map[string]RichTokenKind{}
	for _, sp := range spans {
		if sp.Kind != RichPlain {
			got[sp.Text] = sp.Kind
		}
	}
	want := map[string]RichTokenKind{
		"Thread Cards":          RichTerm,
		"ui.tasks_thread_cards": RichSetting,
		"Indicators Help":       RichTerm,
		"g ?":                   RichKey,
		"ui.about_changelog":    RichSetting,
	}
	for k, wk := range want {
		if gk, ok := got[k]; !ok || gk != wk {
			t.Errorf("span %q kind = %v (ok=%v), want %v (spans=%+v)", k, gk, ok, wk, spans)
		}
	}

	scr := NewScreen(100, 4)
	pal := DefaultPalette()
	scr.Clear(pal.Surface)
	scr.DrawRichText(0, 0, 100, line, pal.TextDim, pal.Surface, pal)

	// Verify key term uses Cyan + Bold + Underline (never pal.Focus).
	termCell := scr.CellAt(6, 0) // 'T' of "Thread Cards"
	if termCell.Rune != 'T' || termCell.FG != pal.Cyan || termCell.Attrs != (vt.AttrBold|vt.AttrUnderline) {
		t.Fatalf("key term cell = %+v, want 'T' Cyan Bold+Underline", termCell)
	}
	// Verify zero cells use pal.Focus.
	for x := 0; x < 100; x++ {
		c := scr.CellAt(x, 0)
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("rich text cell at x=%d illegally used Focus color: %+v", x, c)
		}
	}
}
