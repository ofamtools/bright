package page

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// Inset is something the shell shows inside a page's list, right below the row of one
// record. A page that sets Facts.Insets leaves Height lines below its cursor's row and calls
// Draw there. It does not know what is in it. The zero value is no inset.
type Inset struct {
	below domain.Ref
	size  func(w, room int) (now, full int)
	draw  func(render.Rect)
}

// NewInset makes an inset below one record. size gives its lines for a width and the most
// lines it may take: now, and once it has stopped moving.
func NewInset(below domain.Ref, size func(w, room int) (now, full int), draw func(render.Rect)) Inset {
	return Inset{below: below, size: size, draw: draw}
}

// Target returns the record Ref that this inset is attached below, or the zero Ref if none.
func (i Inset) Target() domain.Ref { return i.below }

// Height is the number of lines to leave below rec now. It is 0 for every other record.
func (i Inset) Height(rec domain.Ref, w, room int) int {
	now, _ := i.sizeBelow(rec, w, room)
	return now
}

// FullHeight is the Height once the inset has stopped moving, for a page that wants to make
// room only once.
func (i Inset) FullHeight(rec domain.Ref, w, room int) int {
	_, full := i.sizeBelow(rec, w, room)
	return full
}

func (i Inset) sizeBelow(rec domain.Ref, w, room int) (now, full int) {
	if i.size == nil || rec != i.below {
		return 0, 0
	}
	return i.size(w, room)
}

// Draw paints the inset below rec at the top of r, where r.H is the room for it. It returns
// the lines it took.
func (i Inset) Draw(rec domain.Ref, r render.Rect) int {
	r.H = i.Height(rec, r.W, r.H)
	if r.H > 0 {
		i.draw(r)
	}
	return r.H
}
