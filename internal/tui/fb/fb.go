// Package fb puts grids of cells on the screen of internal/render, which writes only what changed. It is the
// one part of the engine that knows that screen.
package fb

import (
	"io"
	"maps"
	"slices"

	"github.com/mattn/go-runewidth"

	"bright/internal/render"
	"bright/internal/tui/value"
	"bright/internal/vt"
)

type Framebuffer interface {
	Resize(size value.Size)
	Size() value.Size
	Blit(at value.Rect, grid value.CellGrid)
	BlitLayer(layer int, at value.Rect, grid value.CellGrid)
	ClearLayer(layer int)
	SetCursor(spec value.CursorSpec)
	DirtyRegions() []value.Rect     // what has to be blitted again
	Flush(w io.Writer) (int, error) // one synchronized write, only what changed
	Reset()
}

type buffer struct {
	screen *render.Screen
	layers map[int]value.Rect // what each layer above the page covers
	dirty  []value.Rect
}

// New is a framebuffer with a screen of its own.
func New(size value.Size) Framebuffer {
	b := On(render.NewScreen(size.W, size.H))
	b.Reset()
	return b
}

// On draws on a screen that somebody else began and will flush.
func On(screen *render.Screen) Framebuffer {
	return &buffer{screen: screen, layers: map[int]value.Rect{}}
}

func (b *buffer) Size() value.Size {
	w, h := b.screen.Size()
	return value.Size{W: w, H: h}
}

func (b *buffer) Resize(size value.Size) {
	if size != b.Size() {
		b.screen.Resize(size.W, size.H)
		b.Reset()
	}
}

func (b *buffer) Reset() {
	b.screen.Invalidate()
	clear(b.layers)
	size := b.Size()
	b.dirty = []value.Rect{{W: size.W, H: size.H}}
}

func (b *buffer) Blit(at value.Rect, grid value.CellGrid) { b.put(0, at, grid) }

func (b *buffer) BlitLayer(layer int, at value.Rect, grid value.CellGrid) {
	if old, ok := b.layers[layer]; ok && old != at {
		b.dirty = append(b.dirty, old)
	}
	b.layers[layer] = at
	b.put(layer, at, grid)
}

func (b *buffer) ClearLayer(layer int) {
	if old, ok := b.layers[layer]; ok {
		b.dirty = append(b.dirty, old)
		delete(b.layers, layer)
	}
}

// put leaves out what a higher layer covers.
func (b *buffer) put(layer int, at value.Rect, grid value.CellGrid) {
	var above []value.Rect
	for _, l := range slices.Sorted(maps.Keys(b.layers)) {
		if l > layer {
			above = append(above, b.layers[l])
		}
	}
	for y := range min(at.H, grid.H) {
		for x := range min(at.W, grid.W) {
			if len(above) == 0 || !slices.ContainsFunc(above, func(r value.Rect) bool { return r.Contains(at.X+x, at.Y+y) }) {
				b.screen.SetCell(at.X+x, at.Y+y, cellOf(grid.At(x, y)))
			}
		}
	}
	b.dirty = slices.DeleteFunc(b.dirty, func(r value.Rect) bool { return r.Clip(at) == r })
}

func cellOf(c value.Cell) vt.Cell {
	w := 0
	if c.Rune >= ' ' && c.Rune <= '~' {
		w = 1
	} else if c.Rune != 0 {
		w = max(1, runewidth.RuneWidth(c.Rune))
	}
	return vt.Cell{Rune: c.Rune, FG: vt.Color(c.Fg), BG: vt.Color(c.Bg), Attrs: vt.Attr(c.Attrs), Width: uint8(w)}
}

func (b *buffer) SetCursor(spec value.CursorSpec) {
	b.screen.SetCursor(spec.X, spec.Y, spec.Shape != "")
}

func (b *buffer) DirtyRegions() []value.Rect { return slices.Clone(b.dirty) }

func (b *buffer) Flush(w io.Writer) (int, error) {
	_, n, err := b.screen.Flush(w)
	return n, err
}
