package render

import (
	"io"
	"time"

	"github.com/mattn/go-runewidth"
	"ofam.dev/o-term/vt"
	oscreen "ofam.dev/o-tui/screen"
)

const (
	StarGutterWidth = oscreen.StarGutterWidth
	StarGlyph       = oscreen.StarGlyph

	RichPlain   = oscreen.RichPlain
	RichTerm    = oscreen.RichTerm
	RichSetting = oscreen.RichSetting
	RichKey     = oscreen.RichKey
)

type (
	Rect          = oscreen.Rect
	HitZone       = oscreen.HitZone
	Edge          = oscreen.Edge
	Segment       = oscreen.Segment
	RichTokenKind = oscreen.RichTokenKind
	RichSpan      = oscreen.RichSpan
)

func NewEdge(from, to, bg vt.Color, turn float64) Edge { return oscreen.NewEdge(from, to, bg, turn) }
func NewLoop(colors []vt.Color, part, turn float64) Edge {
	return oscreen.NewLoop(colors, part, turn)
}
func ParseRichText(s string) []RichSpan    { return oscreen.ParseRichText(s) }
func StripRichMarkup(s string) string      { return oscreen.StripRichMarkup(s) }
func StringWidth(s string) int             { return oscreen.StringWidth(s) }
func Truncate(s string, maxW int) string   { return oscreen.Truncate(s, maxW) }
func Wrap(text string, width int) []string { return oscreen.Wrap(text, width) }
func WrapCells(text string, cursor, width int) ([]string, int, int) {
	return oscreen.WrapCells(text, cursor, width)
}
func WrapInput(text string, cursor, width int) ([]string, int, int) {
	return oscreen.WrapInput(text, cursor, width)
}
func WindowLine(text string, cursor, width int) (string, int) {
	return oscreen.WindowLine(text, cursor, width)
}
func Clock(t time.Time) string                   { return oscreen.Clock(t) }
func Readable(c, bg vt.Color) vt.Color           { return oscreen.Readable(c, bg) }
func SegmentUnit(maxSegs, width int) (int, bool) { return oscreen.SegmentUnit(maxSegs, width) }
func SegmentsThatFit(width, unitW int, useGap bool) int {
	return oscreen.SegmentsThatFit(width, unitW, useGap)
}
func RichSpanStyle(kind RichTokenKind, baseFG vt.Color, pal Palette) (vt.Color, vt.Attr) {
	return oscreen.RichSpanStyle(kind, baseFG, oscreen.Palette(pal))
}
func StarredText(starred bool, baseFG vt.Color, baseAttr vt.Attr, pal Palette) (vt.Color, vt.Attr) {
	return oscreen.StarredText(starred, baseFG, baseAttr, oscreen.Palette(pal))
}

// Screen wraps ofam.dev/o-tui/screen.Screen with Bright's indicator and record-slot telemetry.
// Strictly encapsulated: zero exported fields and zero struct embedding.
type Screen struct {
	core                  *oscreen.Screen
	indicators            []RenderedIndicator
	capturedIndicators    []RenderedIndicator
	recordSlots           []RecordSlot
	ownerStack            []indicatorScope
	recordingPaused       bool
	compositeDepth        int
	highlightIndicatorKey string
}

// NewScreen constructs a double-buffered Screen backed by ofam.dev/o-tui/screen.
func NewScreen(w, h int) *Screen {
	return &Screen{core: oscreen.NewScreen(w, h)}
}

// Core exposes the underlying ofam.dev/o-tui/screen.Screen for generic framebuffer adapters.
func (s *Screen) Core() *oscreen.Screen { return s.core }

func (s *Screen) Size() (int, int)                { return s.core.Size() }
func (s *Screen) Resize(w, h int)                 { s.core.Resize(w, h) }
func (s *Screen) Invalidate()                     { s.core.Invalidate() }
func (s *Screen) SetLinksEnabled(on bool)         { s.core.SetLinksEnabled(on) }
func (s *Screen) InternLink(l vt.Link) uint32     { return s.core.InternLink(l) }
func (s *Screen) LinkAt(x, y int) (vt.Link, bool) { return s.core.LinkAt(x, y) }
func (s *Screen) SetLinkRange(x0, x1, y int, l vt.Link) {
	s.core.SetLinkRange(x0, x1, y, l)
}
func (s *Screen) SetCursor(x, y int, visible bool) { s.core.SetCursor(x, y, visible) }
func (s *Screen) Cursor() (int, int, bool)         { return s.core.Cursor() }
func (s *Screen) CellAt(x, y int) vt.Cell          { return s.core.CellAt(x, y) }
func (s *Screen) SetCell(x, y int, c vt.Cell)      { s.core.SetCell(x, y, c) }
func (s *Screen) FillRect(r Rect, ch rune, fg, bg vt.Color, attrs vt.Attr) {
	s.core.FillRect(r, ch, fg, bg, attrs)
}
func (s *Screen) DrawBox(r Rect, borderFG, fillBG vt.Color, fill bool) {
	s.core.DrawBox(r, borderFG, fillBG, fill)
}
func (s *Screen) DrawHeavyBox(r Rect, borderFG, fillBG vt.Color, fill bool) {
	s.core.DrawHeavyBox(r, borderFG, fillBG, fill)
}
func (s *Screen) DrawHLine(x, y, w int, fg, bg vt.Color) { s.core.DrawHLine(x, y, w, fg, bg) }
func (s *Screen) DrawVLine(x, y, h int, fg, bg vt.Color) { s.core.DrawVLine(x, y, h, fg, bg) }
func (s *Screen) BlitVT(r Rect, snap vt.Snapshot, defaultFG, defaultBG vt.Color, showCursor bool) {
	s.core.BlitVT(r, snap, defaultFG, defaultBG, showCursor)
}
func (s *Screen) BlitVTClipped(full, clip Rect, snap vt.Snapshot, defaultFG, defaultBG vt.Color, showCursor bool) {
	s.core.BlitVTClipped(full, clip, snap, defaultFG, defaultBG, showCursor)
}
func (s *Screen) BlitVTScrimClipped(full, clip Rect, snap vt.Snapshot, textFG, bg, shadeFG vt.Color) {
	s.core.BlitVTScrimClipped(full, clip, snap, textFG, bg, shadeFG)
}
func (s *Screen) Flush(w io.Writer) (int, int, error) { return s.core.Flush(w) }
func (s *Screen) AddHit(z HitZone)                    { s.core.AddHit(z) }
func (s *Screen) HitAt(x, y int) (HitZone, bool)      { return s.core.HitAt(x, y) }
func (s *Screen) HitsAt(x, y int) []HitZone           { return s.core.HitsAt(x, y) }
func (s *Screen) FindHit(scope, kind, id string, index int) (HitZone, bool) {
	return s.core.FindHit(scope, kind, id, index)
}
func (s *Screen) DrawEdge(r Rect, e Edge)                   { s.core.DrawEdge(r, e) }
func (s *Screen) FillEdge(r Rect, e Edge, inks ...vt.Color) { s.core.FillEdge(r, e, inks...) }
func (s *Screen) DrawRichText(x, y, maxWidth int, text string, baseFG, bg vt.Color, pal Palette) int {
	return s.core.DrawRichText(x, y, maxWidth, text, baseFG, bg, oscreen.Palette(pal))
}
func (s *Screen) DrawSegmentBar(x, y, width, unitW int, useGap bool, segs []Segment, bg vt.Color) int {
	return s.core.DrawSegmentBar(x, y, width, unitW, useGap, segs, bg)
}
func (s *Screen) DrawScrollBadge(rightX, y, start, rendered, total int, pal Palette, bg vt.Color) {
	s.core.DrawScrollBadge(rightX, y, start, rendered, total, oscreen.Palette(pal), bg)
}
func (s *Screen) DrawFilterChip(x, y, maxX int, label string, active bool, pal Palette) int {
	return s.core.DrawFilterChip(x, y, maxX, label, active, oscreen.Palette(pal))
}

// DrawFilterChipHit draws a filter chip and registers its clickable HitZone when zone.Kind != "".
func (s *Screen) DrawFilterChipHit(x, y, maxX int, label string, active bool, pal Palette, zone HitZone) int {
	endX := s.DrawFilterChip(x, y, maxX, label, active, pal)
	if endX > x && zone.Kind != "" {
		zone.Rect = Rect{X: x, Y: y, W: endX - x, H: 1}
		s.AddHit(zone)
	}
	return endX
}

// DrawBadgeHit draws a padded pill badge and registers its clickable HitZone when zone.Kind != "".
func (s *Screen) DrawBadgeHit(x, y, maxX int, label string, fg, bg vt.Color, bold bool, zone HitZone) int {
	endX := s.DrawBadge(x, y, maxX, label, fg, bg, bold)
	if endX > x && zone.Kind != "" {
		zone.Rect = Rect{X: x, Y: y, W: endX - x, H: 1}
		s.AddHit(zone)
	}
	return endX
}
func (s *Screen) DrawModalPreview(x, y, w, h int, heading string, lines []string, pal Palette) {
	s.core.DrawModalPreview(x, y, w, h, heading, lines, oscreen.Palette(pal))
}

// BeginFrame prepares the back buffer for a fresh frame and resets Bright's frame telemetry.
func (s *Screen) BeginFrame(bg vt.Color) {
	s.core.BeginFrame(bg)
	s.indicators = s.indicators[:0]
	s.recordSlots = s.recordSlots[:0]
	s.ownerStack = s.ownerStack[:0]
	s.recordingPaused = false
	s.compositeDepth = 0
}

// Clear resets the frame with bg.
func (s *Screen) Clear(bg vt.Color) { s.BeginFrame(bg) }

// DrawLink draws text attached to an OSC 8 hyperlink.
func (s *Screen) DrawLink(x, y, maxWidth int, text string, link vt.Link, fg, bg vt.Color, attrs vt.Attr) int {
	endX := s.DrawText(x, y, maxWidth, text, fg, bg, attrs)
	s.core.SetLinkRange(x, endX, y, link)
	return endX
}

// DrawText draws text and records any matching Bright status indicator.
func (s *Screen) DrawText(x, y, maxWidth int, text string, fg, bg vt.Color, attrs vt.Attr) int {
	cx := s.core.DrawText(x, y, maxWidth, text, fg, bg, attrs)
	if !s.recordingPaused && s.compositeDepth == 0 && cx > x && len(text) > 0 && len(text) <= 20 {
		s.maybeRecordTextIndicator(x, y, cx-x, text)
	}
	return cx
}

// DrawTruncated draws text cut to maxWidth cells, with "…" as the last cell when it
// was cut. It goes through DrawText so that Bright's indicators are recorded.
func (s *Screen) DrawTruncated(x, y, maxWidth int, text string, fg, bg vt.Color, attrs vt.Attr) int {
	if maxWidth <= 0 {
		return x
	}
	if runewidth.StringWidth(text) <= maxWidth {
		return s.DrawText(x, y, maxWidth, text, fg, bg, attrs)
	}
	if maxWidth == 1 {
		return s.DrawText(x, y, 1, "…", fg, bg, attrs)
	}
	return s.DrawText(x, y, maxWidth, runewidth.Truncate(text, maxWidth, "…"), fg, bg, attrs)
}

// DrawBadge draws a padded pill badge and records any matching Bright indicator.
func (s *Screen) DrawBadge(x, y, maxX int, label string, fg, bg vt.Color, bold bool) int {
	endX := s.core.DrawBadge(x, y, maxX, label, fg, bg, bold)
	if !s.recordingPaused && s.compositeDepth == 0 && endX > x {
		s.maybeRecordBadgeIndicator(x, y, endX-x, label)
	}
	return endX
}

// DrawBadgeHitZone draws a padded pill badge and registers a clickable HitZone over its bounds.
func (s *Screen) DrawBadgeHitZone(x, y, maxX int, label string, fg, bg vt.Color, bold bool, scope, kind, id string, index int) int {
	endX := s.DrawBadge(x, y, maxX, label, fg, bg, bold)
	if endX > x {
		s.core.AddHit(HitZone{Rect: Rect{X: x, Y: y, W: endX - x, H: 1}, Scope: scope, Kind: kind, ID: id, Index: index})
	}
	return endX
}

// DrawFilterChipHitZone draws a filter chip and registers a clickable HitZone over its bounds.
func (s *Screen) DrawFilterChipHitZone(x, y, maxX int, label string, active bool, pal Palette, scope, kind, id string, index int) int {
	endX := s.DrawFilterChip(x, y, maxX, label, active, pal)
	if endX > x {
		s.core.AddHit(HitZone{Rect: Rect{X: x, Y: y, W: endX - x, H: 1}, Scope: scope, Kind: kind, ID: id, Index: index})
	}
	return endX
}

// DrawCardBoxHitClipped draws a rounded card box clipped to clip and registers a clickable HitZone
// over the visible intersection.
func (s *Screen) DrawCardBoxHitClipped(r, clip Rect, borderFG, fillBG vt.Color, scope, kind, id string, index int) {
	if r.W < 2 || r.H < 2 || clip.W <= 0 || clip.H <= 0 {
		return
	}
	x0, y0 := max(r.X, clip.X), max(r.Y, clip.Y)
	x1, y1 := min(r.X+r.W, clip.X+clip.W), min(r.Y+r.H, clip.Y+clip.H)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	if x0 == r.X && y0 == r.Y && x1 == r.X+r.W && y1 == r.Y+r.H {
		s.core.DrawBox(r, borderFG, fillBG, true)
	} else {
		s.core.FillRect(Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, ' ', borderFG, fillBG, 0)
		left, right, top, bot := r.X, r.X+r.W-1, r.Y, r.Y+r.H-1
		set := func(x, y int, ch rune) {
			if x >= x0 && x < x1 && y >= y0 && y < y1 {
				s.core.SetCell(x, y, vt.Cell{Rune: ch, FG: borderFG, BG: fillBG, Width: 1})
			}
		}
		if top >= y0 && top < y1 {
			set(left, top, '╭')
			set(right, top, '╮')
			for x := max(left+1, x0); x < min(right, x1); x++ {
				set(x, top, '─')
			}
		}
		if bot >= y0 && bot < y1 {
			set(left, bot, '╰')
			set(right, bot, '╯')
			for x := max(left+1, x0); x < min(right, x1); x++ {
				set(x, bot, '─')
			}
		}
		for y := max(top+1, y0); y < min(bot, y1); y++ {
			set(left, y, '│')
			set(right, y, '│')
		}
	}
	s.core.AddHit(HitZone{Rect: Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, Scope: scope, Kind: kind, ID: id, Index: index})
}

// DrawStarGutter draws the 2-cell left star gutter and records Bright's star indicator.
func (s *Screen) DrawStarGutter(x, y int, starred bool, bg vt.Color, pal Palette) int {
	if starred {
		s.beginComposite()
		endX := s.core.DrawStarGutter(x, y, true, bg, oscreen.Palette(pal))
		s.endComposite()
		s.recordStarIndicator(Rect{X: x, Y: y, W: 1, H: 1})
		return endX
	}
	return s.core.DrawStarGutter(x, y, false, bg, oscreen.Palette(pal))
}
