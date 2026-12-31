package picker

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker/grouped"
	"ofam.dev/mabuchii/internal/render"
)

func TestPickerPathLayoutAndOSC8Links(t *testing.T) {
	path := "/Users/demo/.local/share/bright/attachments/clipboard-20261229-204033-393aec1a.png"
	p := Spec(Ask{
		Title: "Insert from Context (ctrl+x c)",
		Items: []Item{
			{
				ID:     "attachment:att-1",
				Badge:  "attachment",
				Label:  "📎 clipboard-20261229-204033-393aec1a.png",
				Detail: "@" + path,
				Color:  "cyan",
			},
		},
		Insert: true,
	}).New().(*Page)

	sc := render.NewScreen(140, 24)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 24}, Palette: pal, Live: true}, nil)

	// 1. Check FormatDetailPath preserves trailing filename even in narrow columns.
	narrow := grouped.FormatDetailPath("@"+path, 48, "/Users/demo")
	if !strings.HasSuffix(narrow, "clipboard-20261229-204033-393aec1a.png") {
		t.Fatalf("narrow formatDetailPath dropped filename: %q", narrow)
	}

	// 2. Check OSC-8 hyperlink exists on both the item row and the bottom preview panel.
	wantURI := "file://" + path
	rowLinks, previewLinks := 0, 0
	for y := 0; y < 24; y++ {
		for x := 0; x < 140; x++ {
			if l, ok := sc.LinkAt(x, y); ok && l.URI == wantURI {
				if y < 16 {
					rowLinks++
				} else {
					previewLinks++
				}
			}
		}
	}
	if rowLinks == 0 {
		t.Fatalf("expected OSC-8 file:// link on picker item row for %s", wantURI)
	}
	if previewLinks == 0 {
		t.Fatalf("expected OSC-8 file:// link on picker preview panel for %s", wantURI)
	}
}
