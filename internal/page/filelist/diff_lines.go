package filelist

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// Lines is how many lines the diff has, for a page that scrolls as a whole and gives the diff
// all the lines it needs.
func (v *DiffView) Lines() int { return len(v.lines) }

// Note is what the diff does not show, and why.
func (v *DiffView) Note() string {
	if v.err != "" {
		return "Could not read the diff: " + v.err
	}
	return v.diff.Note
}

// DrawLine draws one line of the diff at y.
func (v *DiffView) DrawLine(c page.Canvas, at render.Rect, i, y int) {
	if i >= 0 && i < len(v.lines) {
		v.lines[i].draw(c, at, y)
	}
}
