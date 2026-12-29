package render

import (
	"bytes"
	"io"
	"strconv"

	"ofam.dev/o-term/vt"
	"ofam.dev/o-term/vt/hyperlink"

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
	width                 int
	height                int
	front                 []vt.Cell
	back                  []vt.Cell
	buf                   bytes.Buffer
	fullRedraw            bool
	cursorShow            bool
	cursorX               int
	cursorY               int
	indicators            []RenderedIndicator
	capturedIndicators    []RenderedIndicator
	recordSlots           []RecordSlot
	hits                  []HitZone
	ownerStack            []indicatorScope
	recordingPaused       bool
	compositeDepth        int
	highlightIndicatorKey string
	links                 hyperlink.Table
	linksDisabled         bool
	linkRemap             []uint32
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
	s.indicators = s.indicators[:0]
	s.recordSlots = s.recordSlots[:0]
	s.hits = s.hits[:0]
	s.ownerStack = s.ownerStack[:0]
	s.recordingPaused = false
	s.compositeDepth = 0
	if s.links.Len() > 4096 {
		s.links.Reset()
		s.fullRedraw = true
	}
}

// SetLinksEnabled toggles OSC 8 hyperlink emission during Flush (enabled by default).
func (s *Screen) SetLinksEnabled(on bool) {
	if disabled := !on; disabled != s.linksDisabled {
		s.linksDisabled = disabled
		s.fullRedraw = true
	}
}

// InternLink registers l in the screen's link table and returns its 1-based cell Link ID.
func (s *Screen) InternLink(l vt.Link) uint32 { return s.links.Intern(l) }

// LinkAt returns the OSC 8 hyperlink attached to back-buffer cell (x, y), if any.
func (s *Screen) LinkAt(x, y int) (vt.Link, bool) { return s.links.Lookup(s.CellAt(x, y).Link) }

// SetLinkRange attaches l to cells [x0, x1) on row y.
func (s *Screen) SetLinkRange(x0, x1, y int, l vt.Link) {
	if y < 0 || y >= s.height {
		return
	}
	id := s.links.Intern(l)
	for x := max(x0, 0); x < min(x1, s.width); x++ {
		s.back[y*s.width+x].Link = id
	}
}

// DrawLink draws text clipped to maxWidth cells and attaches an OSC 8 hyperlink to the drawn cells.
func (s *Screen) DrawLink(x, y, maxWidth int, text string, link vt.Link, fg, bg vt.Color, attrs vt.Attr) int {
	end := s.DrawText(x, y, maxWidth, text, fg, bg, attrs)
	s.SetLinkRange(x, end, y, link)
	return end
}

// Clear resets the back buffer and frame-local rendered indicator tracking for a new frame.
func (s *Screen) Clear(bg vt.Color) {
	s.BeginFrame(bg)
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
	if !s.recordingPaused && s.compositeDepth == 0 && cx > x && len(text) > 0 && len(text) <= 20 {
		s.maybeRecordTextIndicator(x, y, cx-x, text)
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
	s.beginComposite()
	endX := s.DrawText(x, y, maxX-x, pill, fg, bg, attrs)
	s.endComposite()
	if !s.recordingPaused && s.compositeDepth == 0 && endX > x {
		s.maybeRecordBadgeIndicator(x, y, endX-x, label)
	}
	return endX
}

// DrawBox draws a clean rounded box border around rect r and optionally fills its interior.
func (s *Screen) DrawBox(r Rect, borderFG, fillBG vt.Color, fill bool) {
	s.drawBorder(r, [6]rune{'╭', '╮', '╰', '╯', '─', '│'}, borderFG, fillBG, 0, fill)
}

// DrawHeavyBox draws a bold heavy-line box border around rect r and optionally fills its interior.
func (s *Screen) DrawHeavyBox(r Rect, borderFG, fillBG vt.Color, fill bool) {
	s.drawBorder(r, [6]rune{'┏', '┓', '┗', '┛', '━', '┃'}, borderFG, fillBG, vt.AttrBold, fill)
}

func (s *Screen) drawBorder(r Rect, g [6]rune, fg, bg vt.Color, attrs vt.Attr, fill bool) {
	if r.W < 2 || r.H < 2 {
		return
	}
	if fill {
		s.FillRect(r, ' ', vt.ColorDefault, bg, 0)
	}
	s.SetCell(r.X, r.Y, vt.Cell{Rune: g[0], FG: fg, BG: bg, Attrs: attrs, Width: 1})
	s.SetCell(r.X+r.W-1, r.Y, vt.Cell{Rune: g[1], FG: fg, BG: bg, Attrs: attrs, Width: 1})
	s.SetCell(r.X, r.Y+r.H-1, vt.Cell{Rune: g[2], FG: fg, BG: bg, Attrs: attrs, Width: 1})
	s.SetCell(r.X+r.W-1, r.Y+r.H-1, vt.Cell{Rune: g[3], FG: fg, BG: bg, Attrs: attrs, Width: 1})
	for x := r.X + 1; x < r.X+r.W-1; x++ {
		s.SetCell(x, r.Y, vt.Cell{Rune: g[4], FG: fg, BG: bg, Attrs: attrs, Width: 1})
		s.SetCell(x, r.Y+r.H-1, vt.Cell{Rune: g[4], FG: fg, BG: bg, Attrs: attrs, Width: 1})
	}
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		s.SetCell(r.X, y, vt.Cell{Rune: g[5], FG: fg, BG: bg, Attrs: attrs, Width: 1})
		s.SetCell(r.X+r.W-1, y, vt.Cell{Rune: g[5], FG: fg, BG: bg, Attrs: attrs, Width: 1})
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
	s.BlitVTClipped(r, r, snap, defaultFG, defaultBG, showCursor)
}

// BlitVTClipped blits a VT100 snapshot laid out in full, clipped strictly to clip.
// Cells outside clip or screen bounds are never touched.
func (s *Screen) BlitVTClipped(full, clip Rect, snap vt.Snapshot, defaultFG, defaultBG vt.Color, showCursor bool) {
	if full.W <= 0 || full.H <= 0 || clip.W <= 0 || clip.H <= 0 || len(snap.Cells) == 0 {
		return
	}
	x0 := max(max(full.X, clip.X), 0)
	y0 := max(max(full.Y, clip.Y), 0)
	x1 := min(min(full.X+full.W, clip.X+clip.W), s.width)
	y1 := min(min(full.Y+full.H, clip.Y+clip.H), s.height)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	var remap []uint32
	if len(snap.Links) > 0 {
		s.linkRemap = s.links.RemapInto(s.linkRemap, snap.Links)
		remap = s.linkRemap
	}
	for dstY := y0; dstY < y1; dstY++ {
		srcY := dstY - full.Y
		if srcY < 0 || srcY >= snap.Rows {
			continue
		}
		srcOff := srcY * snap.Cols
		dstOff := dstY * s.width
		for dstX := x0; dstX < x1; dstX++ {
			srcX := dstX - full.X
			if srcX < 0 || srcX >= snap.Cols {
				continue
			}
			c := snap.Cells[srcOff+srcX]
			if c.Width == 0 && dstX == x0 {
				c = vt.Cell{Rune: ' ', Width: 1}
			} else if c.Width == 2 && dstX+1 >= x1 {
				c = vt.Cell{Rune: ' ', Width: 1}
			}
			if c.Link != 0 {
				if int(c.Link) < len(remap) {
					c.Link = remap[c.Link]
				} else {
					c.Link = 0
				}
			}
			if c.FG.IsDefault() {
				c.FG = defaultFG
			}
			if c.BG.IsDefault() {
				c.BG = defaultBG
			}
			if c.Rune == 0 && c.Width != 0 {
				c.Rune = ' '
			}
			if showCursor && snap.CursorVisible && srcX == snap.CursorX && srcY == snap.CursorY {
				c.Attrs |= vt.AttrReverse
			}
			s.back[dstOff+dstX] = c
		}
	}
}

// BlitVTScrimClipped draws a dimmed, frosted locked overlay over clip (mapped from full),
// faintly preserving underlying VT text while shading empty cells strictly inside clip.
func (s *Screen) BlitVTScrimClipped(full, clip Rect, snap vt.Snapshot, textFG, bg, shadeFG vt.Color) {
	if full.W <= 0 || full.H <= 0 || clip.W <= 0 || clip.H <= 0 {
		return
	}
	x0 := maxInt(maxInt(full.X, clip.X), 0)
	y0 := maxInt(maxInt(full.Y, clip.Y), 0)
	x1 := minInt(minInt(full.X+full.W, clip.X+clip.W), s.width)
	y1 := minInt(minInt(full.Y+full.H, clip.Y+clip.H), s.height)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	shade := vt.Cell{Rune: '░', FG: shadeFG, BG: bg, Width: 1}
	for dstY := y0; dstY < y1; dstY++ {
		srcY := dstY - full.Y
		dstOff := dstY * s.width
		hasRow := len(snap.Cells) > 0 && srcY >= 0 && srcY < snap.Rows
		srcOff := srcY * snap.Cols
		for dstX := x0; dstX < x1; dstX++ {
			if !hasRow {
				s.back[dstOff+dstX] = shade
				continue
			}
			srcX := dstX - full.X
			if srcX < 0 || srcX >= snap.Cols {
				s.back[dstOff+dstX] = shade
				continue
			}
			c := snap.Cells[srcOff+srcX]
			if c.Width == 0 {
				if dstX == x0 {
					s.back[dstOff+dstX] = shade
				} else {
					s.back[dstOff+dstX] = vt.Cell{Rune: 0, FG: textFG, BG: bg, Attrs: vt.AttrDim, Width: 0}
				}
				continue
			}
			if c.Rune == 0 || c.Rune == ' ' {
				s.back[dstOff+dstX] = shade
				continue
			}
			if c.Width == 2 && dstX+1 >= x1 {
				s.back[dstOff+dstX] = shade
				continue
			}
			s.back[dstOff+dstX] = vt.Cell{Rune: c.Rune, FG: textFG, BG: bg, Attrs: vt.AttrDim, Width: c.Width}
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
	var curLink uint32
	styleInit := false

	for y := 0; y < s.height; y++ {
		rowOff := y * s.width
		for x := 0; x < s.width; x++ {
			idx := rowOff + x
			cell := s.back[idx]
			if s.linksDisabled {
				cell.Link = 0
			}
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
			if cell.Link != curLink {
				lnk, _ := s.links.Lookup(cell.Link)
				hyperlink.WriteOSC8(&s.buf, lnk)
				curLink = cell.Link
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
	if curLink != 0 {
		hyperlink.WriteOSC8(&s.buf, vt.Link{})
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
	if attrs&vt.AttrStrike != 0 {
		b.WriteString(";9")
	}
	writeColorSGR(b, ";38", fg)
	writeColorSGR(b, ";48", bg)
	b.WriteByte('m')
}

func writeColorSGR(b *bytes.Buffer, code string, c vt.Color) {
	if c.IsRGB() {
		r, g, bl := c.Components()
		b.WriteString(code + ";2;")
		writeUint(b, int(r))
		b.WriteByte(';')
		writeUint(b, int(g))
		b.WriteByte(';')
		writeUint(b, int(bl))
	} else if c.IsIndexed() {
		b.WriteString(code + ";5;")
		writeUint(b, int(c.Index()))
	}
}

func writeUint(b *bytes.Buffer, n int) {
	var tmp [12]byte
	out := strconv.AppendInt(tmp[:0], int64(n), 10)
	b.Write(out)
}

func minInt(a, b int) int        { return min(a, b) }
func maxInt(a, b int) int        { return max(a, b) }
func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }
