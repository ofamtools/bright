package app

import (
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// viewportShown is where a viewport is on the screen.
func viewportShown(vp termViewport) render.Rect {
	if vp.window.W > 0 && vp.window.H > 0 {
		return vp.window
	}
	return vp.rect
}

// viewportPlaced is where the whole terminal lies, so that its window shows the row with the last text
// at the bottom, and always the cursor.
func viewportPlaced(vp termViewport, snap vt.Snapshot, lastRow int) render.Rect {
	if vp.window.W <= 0 || vp.window.H <= 0 {
		return vp.rect
	}
	first := lastRow - vp.window.H + 1
	if snap.CursorVisible {
		first = min(max(first, snap.CursorY-vp.window.H+1), snap.CursorY)
	}
	full := vp.rect
	full.X, full.Y = vp.window.X, vp.window.Y-max(0, first)
	return full
}

func lastTextRow(snap vt.Snapshot) int {
	for i := len(snap.Cells) - 1; i >= 0 && snap.Cols > 0; i-- {
		if r := snap.Cells[i].Rune; r != 0 && r != ' ' {
			return i / snap.Cols
		}
	}
	return 0
}
