// Package brandicon shows the Mabuchii lantern as a picture in the brand badge, in terminals
// that know the Kitty Graphics Protocol.
package brandicon

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	imageID           uint32 = 1
	placementID       uint32 = 1
	splashImageID     uint32 = 2
	splashPlacementID uint32 = 2
	cols                     = 2
	rows                     = 1
)

// slotCells are the cells below the picture.
type slotCells [cols * rows]vt.Cell

// Icon is the picture of the lantern: where this frame wants it, and what the terminal has.
type Icon struct {
	active         bool
	want           bool
	wantRect       render.Rect
	uploaded       bool
	placed         bool
	lastRect       render.Rect
	lastCells      slotCells
	forceSync      bool
	splashActive   bool
	splashWant     bool
	splashRect     render.Rect
	splashUploaded bool
	splashPlaced   bool
	lastSplashRect render.Rect
}

// Begin starts a frame, in which the badge may not be drawn.
func (b *Icon) Begin(active bool) {
	b.active, b.want, b.wantRect = active, false, render.Rect{}
}

// BeginSplash starts a splash frame, in which the custom splash lantern PNG may be placed.
func (b *Icon) BeginSplash(active bool) {
	b.splashActive, b.splashWant, b.splashRect = active, false, render.Rect{}
}

// MarkSplash records the blank screen rectangle reserved for the splash lantern PNG in this frame.
func (b *Icon) MarkSplash(r render.Rect) {
	if b.splashActive && r.W > 0 && r.H > 0 {
		b.splashWant, b.splashRect = true, r
	}
}

// Label is text as this frame draws it: the picture needs the two cells of the lantern blank.
func (b *Icon) Label(text string) string {
	if !b.active {
		return text
	}
	return strings.Replace(text, "🏮", "  ", 1)
}

// Mark says that the two cells from x on are kept free for the picture in this frame.
func (b *Icon) Mark(x, y int) {
	if b.active {
		b.want, b.wantRect = true, render.Rect{X: x, Y: y, W: cols, H: rows}
	}
}

// Invalidate makes the next Sync place the picture again, for example after a resize.
func (b *Icon) Invalidate() { b.forceSync = true }

// Sync brings the terminal in line with the frame. It belongs right after Screen.Flush, and
// flushed is the number of cells that Flush wrote. WezTerm keeps a picture in the cells, so
// that writing them again wipes it: then it is placed again.
func (b *Icon) Sync(w io.Writer, s *render.Screen, flushed int) {
	cells, clear := readSlot(s, b.wantRect)
	if !b.active || !b.want || !clear {
		if b.placed {
			_, _ = io.WriteString(w, encodeDeletePlacement(imageID, placementID))
		}
		b.placed, b.forceSync = false, false
		return
	}
	sw, sh := s.Size()
	rewritten := cells != b.lastCells || flushed >= sw*sh
	if b.placed && b.lastRect == b.wantRect && !rewritten && !b.forceSync {
		return
	}

	var buf bytes.Buffer
	buf.WriteString("\x1b[?2026h\x1b[?25l")
	if !b.uploaded {
		buf.WriteString(encodeTransmit(imageID, iconPNG))
	}
	buf.WriteString(encodePlace(imageID, placementID, b.wantRect))
	restoreCursor(&buf, s)
	buf.WriteString("\x1b[?2026l")
	_, _ = w.Write(buf.Bytes())

	b.uploaded, b.placed, b.forceSync = true, true, false
	b.lastRect, b.lastCells = b.wantRect, cells
}

// SyncSplash transmits and places the custom splash lantern PNG into the reserved splash slot.
func (b *Icon) SyncSplash(w io.Writer, s *render.Screen, flushed int) {
	clear := b.splashActive && b.splashWant && rectClear(s, b.splashRect)
	if !clear {
		if b.splashPlaced {
			_, _ = io.WriteString(w, encodeDeletePlacement(splashImageID, splashPlacementID))
		}
		b.splashPlaced = false
		return
	}
	sw, sh := s.Size()
	if b.splashPlaced && b.lastSplashRect == b.splashRect && flushed < sw*sh && !b.forceSync {
		return
	}

	var buf bytes.Buffer
	buf.WriteString("\x1b[?2026h\x1b[?25l")
	if !b.splashUploaded {
		buf.WriteString(encodeTransmit(splashImageID, splashPNG))
	}
	buf.WriteString(encodePlace(splashImageID, splashPlacementID, b.splashRect))
	restoreCursor(&buf, s)
	buf.WriteString("\x1b[?2026l")
	_, _ = w.Write(buf.Bytes())

	b.splashUploaded, b.splashPlaced, b.forceSync = true, true, false
	b.lastSplashRect = b.splashRect
}

// ClearSplash removes and frees the splash lantern image when leaving the splash screen.
func (b *Icon) ClearSplash(w io.Writer) {
	if !b.splashUploaded && !b.splashPlaced {
		return
	}
	_, _ = io.WriteString(w, encodeDeleteImage(splashImageID))
	b.splashUploaded, b.splashPlaced, b.splashWant = false, false, false
}

// Cleanup takes the picture out of the terminal, before the alt screen is left.
func (b *Icon) Cleanup(w io.Writer) {
	b.ClearSplash(w)
	if !b.uploaded {
		return
	}
	_, _ = io.WriteString(w, encodeDeleteImage(imageID))
	b.uploaded, b.placed = false, false
}

// rectClear reports whether every cell inside r is on screen and blank.
func rectClear(s *render.Screen, r render.Rect) bool {
	if s == nil || r.W <= 0 || r.H <= 0 {
		return false
	}
	sw, sh := s.Size()
	if r.X < 0 || r.Y < 0 || r.X+r.W > sw || r.Y+r.H > sh {
		return false
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c := s.CellAt(x, y)
			if c.Rune != 0 && c.Rune != ' ' {
				return false
			}
		}
	}
	return true
}

// readSlot returns the cells at r, and whether they are all on the screen and blank.
func readSlot(s *render.Screen, r render.Rect) (cells slotCells, clear bool) {
	sw, sh := s.Size()
	if r.X < 0 || r.Y < 0 || r.X+cols > sw || r.Y+rows > sh {
		return cells, false
	}
	clear = true
	for i := range cells {
		cells[i] = s.CellAt(r.X+i%cols, r.Y+i/cols)
		clear = clear && (cells[i].Rune == 0 || cells[i].Rune == ' ')
	}
	return cells, clear
}

func restoreCursor(buf *bytes.Buffer, s *render.Screen) {
	cx, cy, visible := s.Cursor()
	if !visible {
		return
	}
	sw, sh := s.Size()
	fmt.Fprintf(buf, "\x1b[%d;%dH\x1b[?25h", max(1, min(cy+1, sh)), max(1, min(cx+1, sw)))
}
