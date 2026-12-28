package value

import (
	"strconv"
	"strings"
)

type Size struct{ W, H int }
type Rect struct{ X, Y, W, H int }

func (r Rect) Size() Size  { return Size{r.W, r.H} }
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Clip is the part of r inside o.
func (r Rect) Clip(o Rect) Rect {
	x, y := max(r.X, o.X), max(r.Y, o.Y)
	return Rect{x, y, max(0, min(r.X+r.W, o.X+o.W)-x), max(0, min(r.Y+r.H, o.Y+o.H)-y)}
}

// Style names theme tokens, never colors.
type Style struct {
	Tone   string
	Border string // rounded, heavy or empty
	Weight string // bold, dim, italic, underline, reverse, strike, or several of them
	Fill   string // the token behind the node and what is in it
}

// Theme maps the names of tokens to colors.
type Theme struct {
	ID     string
	Tokens []Token
}

// Token is a color as "#rrggbb", as "@n" for number n of the terminal, or empty for its default.
type Token struct{ Name, Color string }

// Color is the packed color of a cell. The zero value is the default of the terminal.
type Color = uint32

const (
	colorIndexed Color = 1 << 24
	colorRGB     Color = 2 << 24
)

// Color finds a token. A name that the theme does not know has the token "dim".
func (t Theme) Color(name string) Color {
	other := ""
	for _, tok := range t.Tokens {
		if tok.Name == name {
			return ParseColor(tok.Color)
		}
		if tok.Name == "dim" {
			other = tok.Color
		}
	}
	return ParseColor(other)
}

// ParseColor reads the color of a Token.
func ParseColor(s string) Color {
	if len(s) < 2 {
		return 0
	}
	if s[0] == '@' {
		n, _ := strconv.ParseUint(s[1:], 10, 8)
		return colorIndexed | Color(n)
	}
	n, _ := strconv.ParseUint(s[1:], 16, 24)
	return colorRGB | Color(n)
}

// FormatColor is the opposite of ParseColor.
func FormatColor(c Color) string {
	switch {
	case c&colorRGB != 0:
		hex := strconv.FormatUint(uint64(c&0xffffff), 16)
		return "#" + "000000"[len(hex):] + hex
	case c&colorIndexed != 0:
		return "@" + strconv.Itoa(int(c&0xff))
	}
	return ""
}

// The attributes of a cell.
const (
	Bold uint16 = 1 << iota
	Dim
	Italic
	Underline
	Reverse
	Strike
)

// Attrs reads Style.Weight.
func (s Style) Attrs() (out uint16) {
	for rest := s.Weight; rest != ""; {
		word, more, _ := strings.Cut(rest, " ")
		rest = more
		switch word {
		case "bold":
			out |= Bold
		case "dim":
			out |= Dim
		case "italic":
			out |= Italic
		case "underline":
			out |= Underline
		case "reverse":
			out |= Reverse
		case "strike":
			out |= Strike
		}
	}
	return out
}

// Cell is one cell. The rune is 0 in the second cell of a wide rune.
type Cell struct {
	Rune   rune
	Fg, Bg Color
	Attrs  uint16
}

// CellGrid is a rectangle of cells, line by line.
type CellGrid struct {
	W, H  int
	Cells []Cell
}

// At is one cell, or an empty one outside.
func (g CellGrid) At(x, y int) Cell {
	if x < 0 || y < 0 || x >= g.W || y >= g.H {
		return Cell{}
	}
	return g.Cells[y*g.W+x]
}

// CursorSpec is where the terminal shows its cursor.
type CursorSpec struct {
	X, Y  int
	Shape string // block, bar, underline, or empty to hide it
}

// ScrollWindow lets a list of 50,000 rows cost what one screen costs.
type ScrollWindow struct {
	First, Total  int // items
	Before, After int // items above and below the ones that are here
	Top           int // line offset inside the first item
}
