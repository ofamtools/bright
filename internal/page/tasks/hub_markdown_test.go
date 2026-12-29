package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
)

func TestAPillInAHubLineIsDrawnWithATagAndWhileSearching(t *testing.T) {
	pal := render.DefaultPalette()
	s := newFakeSnap()
	turn := domain.Record{Kind: "turn", ID: "t", Props: map[string]any{"captureSource": domain.FromHook, "response": "see **the** @/tmp/shot.png now", "status": "done"}}
	matcher := func(q string) domain.FilterMatcher {
		return domain.CompileFilterMode(s.FilterMode("turn"), q)
	}
	for _, markdown := range []bool{true, false} {
		s.flags[view.MarkdownSetting] = markdown
		want := "see the [📎 shot.png] now"
		if !markdown {
			want = "see **the** [📎 shot.png] now"
		}
		for _, tag := range []string{"", "done"} {
			for _, query := range []string{"", "shot"} {
				var line hubLine
				for _, ln := range (rowView{s: s, pal: pal, w: 80, expanded: true}).lines(turn) {
					if ln.md != nil {
						line = ln
					}
				}
				line.tag = tag
				scr := render.NewScreen(80, 1)
				drawHubLine(page.Canvas{Screen: scr, Palette: pal}, line, hubColumns{}, 0, 0, 80, pal.Bg, matcher(query), true)
				var row strings.Builder
				marked := ""
				for x := range 80 {
					cell := scr.CellAt(x, 0)
					if cell.Rune >= '\u206a' && cell.Rune <= '\u206e' {
						t.Fatalf("a mark of a pill is on the screen at %d", x)
					}
					if cell.Rune != 0 {
						row.WriteRune(cell.Rune)
					}
					if cell.Attrs&vt.AttrUnderline != 0 {
						marked += string(cell.Rune)
					}
				}
				if !strings.Contains(row.String(), want) || tag != "" && !strings.Contains(row.String(), tag) {
					t.Errorf("markdown %v, tag %q, search %q: drawn %q", markdown, tag, query, row.String())
				}
				if marked != query {
					t.Errorf("markdown %v, tag %q, search %q: %q is highlighted", markdown, tag, query, marked)
				}
			}
		}
	}
}
