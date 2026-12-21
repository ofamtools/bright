package render

import (
	"bytes"
	"io"
	"strconv"

	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// Rect defines a clipped drawing rectangle in terminal cell coordinates.
type Rect struct {
	X int
	Y int
	W int
	H int
}

// Screen is a zero-lag, double-buffered cell framebuffer with minimal run-length
// ANSI diffing and DEC Mode 2026 synchronized output. Strictly encapsulated.
type Screen struct {
	width      int
	height     int
	front      []vt.Cell
	back       []vt.Cell
	buf        bytes.Buffer
	fullRedraw bool
	cursorShow bool
	cursorX    int
	cursorY    int
}

// NewScreen allocates a double-buffered Screen of dimensions w x h.
func NewScreen(w, h int) *Screen {
	s := &Screen{}
	s.Resize(w, h)
	return s
}

// Size returns the current (width, height) in cells.
func (s *Screen) Size() (int, int) {
	return s.width, s.height
}

// Resize reallocates front/back buffers when terminal dimensions change and forces a full paint.
func (s *Screen) Resize(w, h int) {
	if w < 1 {
		w = 80
	}
	if h < 1 {
		h = 24
	}
	if w == s.width && h == s.height && len(s.back) == w*h {
		return
	}
	s.width = w
	s.height = h
	n := w * h
	s.front = make([]vt.Cell, n)
	s.back = make([]vt.Cell, n)
	s.fullRedraw = true
}

// Invalidate forces the next Flush to emit every cell (e.g., after terminal resume).
func (s *Screen) Invalidate() {
	s.fullRedraw = true
}

// BeginFrame clears the back buffer with the background color in one tight loop (zero allocations).
func (s *Screen) BeginFrame(bg vt.Color) {
	blank := vt.BlankCell(vt.ColorDefault, bg, 0)
	for i := range s.back {
		s.back[i] = blank
	}
	s.cursorShow = false
}

// SetCursor positions the hardware cursor for text editing or attached terminal passthrough.
func (s *Screen) SetCursor(x, y int, visible bool) {
	s.cursorX = x
	s.cursorY = y
	s.cursorShow = visible
}

// Cursor returns the hardware cursor requested for this frame.
func (s *Screen) Cursor() (x, y int, visible bool) {
	return s.cursorX, s.cursorY, s.cursorShow
}

// CellAt returns the cell drawn into the back buffer, or a zero Cell out of bounds.
func (s *Screen) CellAt(x, y int) vt.Cell {
	if x < 0 || y < 0 || x >= s.width || y >= s.height {
		return vt.Cell{}
	}
	return s.back[y*s.width+x]
}

// SetCell writes a single cell into the back buffer with bounds clipping.
func (s *Screen) SetCell(x, y int, c vt.Cell) {
	if x < 0 || y < 0 || x >= s.width || y >= s.height {
		return
	}
	s.back[y*s.width+x] = c
}

// FillRect fills a rectangle with a rune and colors.
func (s *Screen) FillRect(r Rect, ch rune, fg, bg vt.Color, attrs vt.Attr) {
	x0 := maxInt(r.X, 0)
	y0 := maxInt(r.Y, 0)
	x1 := minInt(r.X+r.W, s.width)
	y1 := minInt(r.Y+r.H, s.height)
	c := vt.Cell{Rune: ch, FG: fg, BG: bg, Attrs: attrs, Width: 1}
	for y := y0; y < y1; y++ {
		off := y * s.width
		for x := x0; x < x1; x++ {
			s.back[off+x] = c
		}
	}
}

// DrawText draws a UTF-8 string clipped to maxWidth cells, returning final x position.
func (s *Screen) DrawText(x, y, maxWidth int, text string, fg, bg vt.Color, attrs vt.Attr) int {
	if y < 0 || y >= s.height || maxWidth <= 0 {
		return x
	}
	cx := x
	limit := x + maxWidth
	if limit > s.width {
		limit = s.width
	}
	rowOff := y * s.width
	for _, r := range text {
		if r == '\n' || r == '\r' {
			break
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			continue
		}
		if cx+rw > limit {
			break
		}
		if cx >= 0 {
			s.back[rowOff+cx] = vt.Cell{Rune: r, FG: fg, BG: bg, Attrs: attrs, Width: uint8(rw)}
			if rw == 2 && cx+1 < limit {
				s.back[rowOff+cx+1] = vt.Cell{Rune: 0, FG: fg, BG: bg, Attrs: attrs, Width: 0}
			}
		}
		cx += rw
	}
	return cx
}

// DrawTruncated draws text truncated with "…" if it exceeds maxWidth.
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
	trunc := runewidth.Truncate(text, maxWidth, "…")
	return s.DrawText(x, y, maxWidth, trunc, fg, bg, attrs)
}

// DrawBadge renders a compact semantic pill (" label ") and returns the x after the badge.
func (s *Screen) DrawBadge(x, y, maxX int, label string, fg, bg vt.Color, bold bool) int {
	pill := " " + label + " "
	w := runewidth.StringWidth(pill)
	if x+w > maxX {
		return x
	}
	var attrs vt.Attr
	if bold {
		attrs = vt.AttrBold
	}
	return s.DrawText(x, y, maxX-x, pill, fg, bg, attrs)
}

// DrawBox draws a clean rounded box border around rect r and optionally fills its interior.
func (s *Screen) DrawBox(r Rect, borderFG, fillBG vt.Color, fill bool) {
	if r.W < 2 || r.H < 2 {
		return
	}
	if fill {
		s.FillRect(r, ' ', vt.ColorDefault, fillBG, 0)
	}
	s.SetCell(r.X, r.Y, vt.Cell{Rune: '╭', FG: borderFG, BG: fillBG, Width: 1})
	s.SetCell(r.X+r.W-1, r.Y, vt.Cell{Rune: '╮', FG: borderFG, BG: fillBG, Width: 1})
	s.SetCell(r.X, r.Y+r.H-1, vt.Cell{Rune: '╰', FG: borderFG, BG: fillBG, Width: 1})
	s.SetCell(r.X+r.W-1, r.Y+r.H-1, vt.Cell{Rune: '╯', FG: borderFG, BG: fillBG, Width: 1})
	for x := r.X + 1; x < r.X+r.W-1; x++ {
		s.SetCell(x, r.Y, vt.Cell{Rune: '─', FG: borderFG, BG: fillBG, Width: 1})
		s.SetCell(x, r.Y+r.H-1, vt.Cell{Rune: '─', FG: borderFG, BG: fillBG, Width: 1})
	}
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		s.SetCell(r.X, y, vt.Cell{Rune: '│', FG: borderFG, BG: fillBG, Width: 1})
		s.SetCell(r.X+r.W-1, y, vt.Cell{Rune: '│', FG: borderFG, BG: fillBG, Width: 1})
	}
}

// DrawHLine draws a horizontal subtle divider line.
func (s *Screen) DrawHLine(x, y, w int, fg, bg vt.Color) {
	for i := 0; i < w; i++ {
		s.SetCell(x+i, y, vt.Cell{Rune: '─', FG: fg, BG: bg, Width: 1})
	}
}

// DrawVLine draws a vertical subtle divider line.
func (s *Screen) DrawVLine(x, y, h int, fg, bg vt.Color) {
	for i := 0; i < h; i++ {
		s.SetCell(x, y+i, vt.Cell{Rune: '│', FG: fg, BG: bg, Width: 1})
	}
}

// BlitVT blits a live VT100 terminal snapshot directly into rectangle r with zero string allocations.
func (s *Screen) BlitVT(r Rect, snap vt.Snapshot, defaultFG, defaultBG vt.Color, showCursor bool) {
	if r.W <= 0 || r.H <= 0 || len(snap.Cells) == 0 {
		return
	}
	rows := minInt(r.H, snap.Rows)
	cols := minInt(r.W, snap.Cols)
	for y := 0; y < rows; y++ {
		srcOff := y * snap.Cols
		dstY := r.Y + y
		if dstY < 0 || dstY >= s.height {
			continue
		}
		dstOff := dstY * s.width
		for x := 0; x < cols; x++ {
			dstX := r.X + x
			if dstX < 0 || dstX >= s.width {
				continue
			}
			c := snap.Cells[srcOff+x]
			if c.FG.IsDefault() {
				c.FG = defaultFG
			}
			if c.BG.IsDefault() {
				c.BG = defaultBG
			}
			if c.Rune == 0 && c.Width != 0 {
				c.Rune = ' '
			}
			if showCursor && snap.CursorVisible && x == snap.CursorX && y == snap.CursorY {
				c.Attrs |= vt.AttrReverse
			}
			s.back[dstOff+dstX] = c
		}
	}
}

// Flush diffs back vs front and writes minimal ANSI sequences wrapped in DEC Mode 2026
// synchronized output in a single write(2) call. Returns (changedCells, bytesWritten, err).
func (s *Screen) Flush(w io.Writer) (int, int, error) {
	s.buf.Reset()
	s.buf.WriteString("\x1b[?2026h\x1b[?25l")

	changed := 0
	lastX, lastY := -1, -1
	var curFG, curBG vt.Color = vt.ColorDefault, vt.ColorDefault
	var curAttrs vt.Attr = 0
	styleInit := false

	for y := 0; y < s.height; y++ {
		rowOff := y * s.width
		for x := 0; x < s.width; x++ {
			idx := rowOff + x
			cell := s.back[idx]
			if !s.fullRedraw && cell == s.front[idx] {
				continue
			}
			s.front[idx] = cell
			changed++

			if cell.Width == 0 {
				// Continuation cell of a wide rune already advanced cursor.
				continue
			}

			if y != lastY || x != lastX {
				writeCursorMove(&s.buf, y+1, x+1)
			}
			if !styleInit || cell.FG != curFG || cell.BG != curBG || cell.Attrs != curAttrs {
				writeSGR(&s.buf, cell.FG, cell.BG, cell.Attrs)
				curFG, curBG, curAttrs = cell.FG, cell.BG, cell.Attrs
				styleInit = true
			}
			r := cell.Rune
			if r == 0 {
				r = ' '
			}
			s.buf.WriteRune(r)
			step := int(cell.Width)
			if step < 1 {
				step = 1
			}
			lastX = x + step
			lastY = y
		}
	}

	s.fullRedraw = false

	if s.cursorShow {
		writeCursorMove(&s.buf, clampInt(s.cursorY+1, 1, s.height), clampInt(s.cursorX+1, 1, s.width))
		s.buf.WriteString("\x1b[?25h")
	}
	s.buf.WriteString("\x1b[?2026l")

	if changed == 0 && !s.cursorShow {
		return 0, 0, nil
	}
	data := s.buf.Bytes()
	n, err := w.Write(data)
	return changed, n, err
}

func writeCursorMove(b *bytes.Buffer, row, col int) {
	b.WriteString("\x1b[")
	writeUint(b, row)
	b.WriteByte(';')
	writeUint(b, col)
	b.WriteByte('H')
}

func writeSGR(b *bytes.Buffer, fg, bg vt.Color, attrs vt.Attr) {
	b.WriteString("\x1b[0")
	if attrs&vt.AttrBold != 0 {
		b.WriteString(";1")
	}
	if attrs&vt.AttrDim != 0 {
		b.WriteString(";2")
	}
	if attrs&vt.AttrItalic != 0 {
		b.WriteString(";3")
	}
	if attrs&vt.AttrUnderline != 0 {
		b.WriteString(";4")
	}
	if attrs&vt.AttrReverse != 0 {
		b.WriteString(";7")
	}
	if fg.IsRGB() {
		r, g, bl := fg.Components()
		b.WriteString(";38;2;")
		writeUint(b, int(r))
		b.WriteByte(';')
		writeUint(b, int(g))
		b.WriteByte(';')
		writeUint(b, int(bl))
	} else if fg.IsIndexed() {
		b.WriteString(";38;5;")
		writeUint(b, int(fg.Index()))
	}
	if bg.IsRGB() {
		r, g, bl := bg.Components()
		b.WriteString(";48;2;")
		writeUint(b, int(r))
		b.WriteByte(';')
		writeUint(b, int(g))
		b.WriteByte(';')
		writeUint(b, int(bl))
	} else if bg.IsIndexed() {
		b.WriteString(";48;5;")
		writeUint(b, int(bg.Index()))
	}
	b.WriteByte('m')
}

func writeUint(b *bytes.Buffer, n int) {
	var tmp [12]byte
	out := strconv.AppendInt(tmp[:0], int64(n), 10)
	b.Write(out)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
