// Package brandicon shows the Mabuchii lantern as a picture in the brand badge and splash screen,
// delegating Kitty Graphics Protocol transport and slot tracking to ofam.dev/o-term/kittyimage.
package brandicon

import (
	_ "embed"
	"io"
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/kittyimage"
)

//go:embed mabuchii_icon.png
var iconPNG []byte

//go:embed mabuchii_splash.png
var splashPNG []byte

const (
	imageID           uint32 = 1
	placementID       uint32 = 1
	splashImageID     uint32 = 2
	splashPlacementID uint32 = 2
	cols                     = 2
	rows                     = 1
)

// Wanted reports whether the setting ui.brand_icon asks for the picture in this terminal.
func Wanted(setting string, getenv func(string) string) bool {
	return kittyimage.Wanted(setting, getenv, "MABUCHII_PANE_ID", "MAB_PANE_ID")
}

// Icon is the picture of the lantern: where this frame wants it, and what the terminal has.
type Icon struct {
	badge  kittyimage.Slot
	splash kittyimage.Slot
}

// Begin starts a frame, in which the badge may not be drawn.
func (b *Icon) Begin(active bool) {
	b.badge.Configure(imageID, placementID, iconPNG)
	b.badge.Begin(active)
}

// BeginSplash starts a splash frame, in which the custom splash lantern PNG may be placed.
func (b *Icon) BeginSplash(active bool) {
	b.splash.Configure(splashImageID, splashPlacementID, splashPNG)
	b.splash.Begin(active)
}

// MarkSplash records the blank screen rectangle reserved for the splash lantern PNG in this frame.
func (b *Icon) MarkSplash(r render.Rect) {
	b.splash.Mark(kittyimage.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H})
}

// Label is text as this frame draws it: the picture needs the two cells of the lantern blank.
func (b *Icon) Label(text string) string {
	if !b.badge.Active() {
		return text
	}
	return strings.Replace(text, "🏮", "  ", 1)
}

// Mark says that the two cells from x on are kept free for the picture in this frame.
func (b *Icon) Mark(x, y int) {
	b.badge.Mark(kittyimage.Rect{X: x, Y: y, W: cols, H: rows})
}

// Invalidate makes the next Sync place the picture again, for example after a resize.
func (b *Icon) Invalidate() {
	b.badge.Invalidate()
	b.splash.Invalidate()
}

// Sync brings the terminal in line with the frame. It belongs right after Screen.Flush.
func (b *Icon) Sync(w io.Writer, s *render.Screen, flushed int) {
	b.badge.Sync(w, s, flushed)
}

// SyncSplash transmits and places the custom splash lantern PNG into the reserved splash slot.
func (b *Icon) SyncSplash(w io.Writer, s *render.Screen, flushed int) {
	b.splash.Sync(w, s, flushed)
}

// ClearSplash removes and frees the splash lantern image when leaving the splash screen.
func (b *Icon) ClearSplash(w io.Writer) {
	b.splash.Clear(w)
}

// Cleanup takes the picture out of the terminal, before the alt screen is left.
func (b *Icon) Cleanup(w io.Writer) {
	b.splash.Clear(w)
	b.badge.Clear(w)
}
