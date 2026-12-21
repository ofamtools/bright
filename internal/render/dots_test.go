package render

import (
	"bytes"
	"strings"
	"testing"

	"bright/internal/domain"
)

func TestDrawDotStripLoading(t *testing.T) {
	s := NewScreen(32, 1)
	pal := DefaultPalette()
	s.BeginFrame(pal.Bg)
	opts := DotRenderOptions{Loading: true, RowBG: pal.Bg}
	DrawDotStrip(s, 0, 0, 32, []domain.DotSpec{{Glyph: "X"}}, pal, opts)
	var out bytes.Buffer
	if _, _, err := s.Flush(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "··· loading dots") || strings.Contains(out.String(), "X") {
		t.Fatalf("loading row: %q", out.String())
	}
}
