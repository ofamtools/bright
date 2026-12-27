package fb

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"bright/internal/tui/value"
)

func filled(w, h int, r rune) value.CellGrid {
	grid := value.CellGrid{W: w, H: h, Cells: make([]value.Cell, w*h)}
	for i := range grid.Cells {
		grid.Cells[i].Rune = r
	}
	return grid
}

func TestALayerStaysOverThePageUntilItIsCleared(t *testing.T) {
	b := New(value.Size{W: 6, H: 2})
	page, top := value.Rect{W: 6, H: 2}, value.Rect{X: 2, W: 2, H: 1}
	b.BlitLayer(1, top, filled(2, 1, '#'))
	b.Blit(page, filled(6, 2, '.'))
	var out bytes.Buffer
	if n, err := b.Flush(&out); err != nil || n != out.Len() || strings.Count(out.String(), "#") != 2 || strings.Count(out.String(), ".") != 10 {
		t.Errorf("%d bytes, %v: %q", n, err, out.String())
	}
	if len(b.DirtyRegions()) != 0 {
		t.Errorf("all was drawn, but %v waits", b.DirtyRegions())
	}
	b.ClearLayer(1)
	if got := b.DirtyRegions(); len(got) != 1 || got[0] != top {
		t.Errorf("what the layer covered has to be drawn again, not %v", got)
	}
	b.Resize(value.Size{W: 4, H: 2})
	if got := b.DirtyRegions(); len(got) != 1 || got[0] != (value.Rect{W: 4, H: 2}) {
		t.Errorf("after a new size %v waits", got)
	}
}

func TestFramebufferHasNineMethods(t *testing.T) {
	if n := reflect.TypeFor[Framebuffer]().NumMethod(); n != 9 {
		t.Errorf("Framebuffer has %d methods, want 9", n)
	}
}
