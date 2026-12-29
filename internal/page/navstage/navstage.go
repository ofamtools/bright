// Package navstage is the page template with a list on the left and the content beside it, as
// the Prototypes page has it. A page gives it the names of its parts; the rail follows the
// cursor of the content, and has the focus until enter or l goes into the content.
package navstage

import (
	"fmt"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	railW    = 28
	stageMin = 46
)

// Item is one part of a page: its name, how deep it is, and its colour.
type Item struct {
	Title string
	Depth int
	Color vt.Color
}

// Rail is whether the list is there, and whether it has the focus.
type Rail struct {
	shown   bool
	inStage bool
}

// Fit shows the list when the page wants it, has at least two parts, and is wide enough.
func (r *Rail) Fit(width int, wanted bool, items int) {
	r.shown = wanted && items > 1 && width >= railW+stageMin
}

// Reset gives the focus back to the list, for a page that opens.
func (r *Rail) Reset() { r.inStage = false }

// Shown is false when the page is one column.
func (r *Rail) Shown() bool { return r.shown }

// Focused is true while the list has the focus.
func (r *Rail) Focused() bool { return r.shown && !r.inStage }

// Enter goes from the list into the content.
func (r *Rail) Enter() bool {
	moved := r.Focused()
	r.inStage = true
	return moved
}

// Leave goes from the content back to the list.
func (r *Rail) Leave() bool {
	moved := r.shown && r.inStage
	r.inStage = r.inStage && !moved
	return moved
}

// Split is the area of the list and that of the content. Without a list the content has it all.
func (r *Rail) Split(area render.Rect) (rail, stage render.Rect) {
	if !r.shown {
		return render.Rect{}, area
	}
	rail, stage = area, area
	rail.W = railW
	stage.X, stage.W = area.X+railW, area.W-railW
	return rail, stage
}

// Draw paints the list. at is the part that the cursor of the content is in. Each part is a
// place to click, of the kind "nav".
func (r *Rail) Draw(s *render.Screen, area render.Rect, items []Item, at int, live bool, pal render.Palette) {
	if !r.shown || area.H < 3 {
		return
	}
	s.FillRect(area, ' ', pal.Text, pal.Surface, 0)
	tag := fmt.Sprintf("%d/%d", at+1, len(items))
	s.DrawTruncated(area.X+2, area.Y, area.W-4-len(tag), "SECTIONS", pal.Muted, pal.Surface, vt.AttrBold)
	s.DrawText(area.X+area.W-len(tag)-2, area.Y, len(tag), tag, pal.Accent, pal.Surface, vt.AttrBold)
	s.DrawHLine(area.X+1, area.Y+1, area.W-2, pal.Border, pal.Surface)
	room := area.H - 2
	start := max(0, at-room+1)
	for i := start; i < len(items) && i < start+room; i++ {
		it, y := items[i], area.Y+2+i-start
		fg, bg, attrs := pal.TextDim, pal.Surface, vt.Attr(0)
		if i == at {
			fg, bg, attrs = pal.Text, pal.SurfaceHi, vt.AttrBold
			if live && r.Focused() {
				bg = pal.FocusBg
			}
			s.FillRect(render.Rect{X: area.X, Y: y, W: area.W, H: 1}, ' ', fg, bg, 0)
			if live && r.Focused() {
				s.SetCell(area.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		x := area.X + 2 + 2*min(3, max(0, it.Depth))
		x = s.DrawText(x, y, 2, "▪ ", it.Color, bg, 0)
		s.DrawTruncated(x, y, area.X+area.W-1-x, it.Title, fg, bg, attrs)
		s.AddHit(render.HitZone{Rect: render.Rect{X: area.X, Y: y, W: area.W, H: 1}, Scope: "page", Kind: "nav", Index: i})
	}
}
