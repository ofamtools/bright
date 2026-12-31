package sheet

import "ofam.dev/mabuchii/internal/render"

const (
	sideWidth = 150 // from this width the inspector stands at the right
	belowRows = 38  // from this height it stands below the lists
	sideMost  = 60
	belowMost = 14
)

// Small pages have no room beside the lists: the inspector lies over them, when it is asked for.
func (v View) Small() bool { return v.W < sideWidth && v.H < belowRows }

// Inspector is where it stands, relative to the page, or nothing while it is turned off.
func (v View) Inspector(hidden bool) render.Rect {
	switch {
	case v.Small():
		w := min(v.W, max(40, v.W*2/3))
		return render.Rect{X: v.W - w, Y: HeaderRows, W: w, H: v.H - HeaderRows}
	case hidden:
		return render.Rect{}
	case v.W >= sideWidth:
		w := min(sideMost, v.W/3)
		return render.Rect{X: v.W - w, W: w, Y: HeaderRows, H: v.H - HeaderRows}
	}
	h := min(belowMost, v.H/3)
	return render.Rect{Y: v.H - h, W: v.W, H: h}
}
