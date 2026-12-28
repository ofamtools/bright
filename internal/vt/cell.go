package vt

import "bright/internal/vt/hyperlink"

// Link is an immutable OSC 8 terminal hyperlink attached to one or more cells.
type Link = hyperlink.Link

// Color encodes either Default, 256-color indexed, or 24-bit TrueColor in a single uint32.
// Bit layout:
//
//	0x00000000            = Default terminal color
//	0x01000000 | idx      = 256-color palette index (0..255)
//	0x02000000 | R<<16 | G<<8 | B = 24-bit TrueColor RGB
type Color uint32

const (
	ColorDefault Color = 0
	colorIndexed Color = 0x01000000
	colorRGB     Color = 0x02000000
)

// RGB constructs a 24-bit TrueColor value.
func RGB(r, g, b uint8) Color {
	return colorRGB | Color(r)<<16 | Color(g)<<8 | Color(b)
}

// Indexed constructs an ANSI 256-color palette index value.
func Indexed(idx uint8) Color {
	return colorIndexed | Color(idx)
}

// IsDefault reports whether the color is the terminal default.
func (c Color) IsDefault() bool { return c == ColorDefault }

// IsIndexed reports whether the color is a 256-color index.
func (c Color) IsIndexed() bool { return (c & 0xFF000000) == colorIndexed }

// IsRGB reports whether the color is a 24-bit RGB color.
func (c Color) IsRGB() bool { return (c & 0xFF000000) == colorRGB }

// Index returns the 256-color palette index.
func (c Color) Index() uint8 { return uint8(c & 0xFF) }

// Components extracts R, G, B channels from an RGB Color.
func (c Color) Components() (uint8, uint8, uint8) {
	return uint8((c >> 16) & 0xFF), uint8((c >> 8) & 0xFF), uint8(c & 0xFF)
}

// Attr is a compact bitmask of SGR text styling attributes.
type Attr uint8

const (
	AttrBold Attr = 1 << iota
	AttrDim
	AttrItalic
	AttrUnderline
	AttrReverse
	AttrStrike
)

// Cell is a compact, comparable terminal character cell.
type Cell struct {
	Rune  rune
	FG    Color
	BG    Color
	Attrs Attr
	Width uint8  // 1 = normal, 2 = wide rune leading cell, 0 = wide continuation
	Link  uint32 // 0 = none; 1-based index into Snapshot.Links or screen link table
}

// BlankCell returns a space cell with the specified colors/attrs.
func BlankCell(fg, bg Color, attrs Attr) Cell {
	return Cell{Rune: ' ', FG: fg, BG: bg, Attrs: attrs, Width: 1}
}

// LinkAt returns the OSC 8 hyperlink attached to cell (x, y) in the snapshot, if any.
func (s Snapshot) LinkAt(x, y int) (Link, bool) {
	if x < 0 || y < 0 || x >= s.Cols || y >= s.Rows {
		return Link{}, false
	}
	idx := y*s.Cols + x
	if idx >= len(s.Cells) {
		return Link{}, false
	}
	id := s.Cells[idx].Link
	if id == 0 || int(id) > len(s.Links) {
		return Link{}, false
	}
	return s.Links[id-1], true
}
