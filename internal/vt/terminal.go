package vt

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"bright/internal/vt/hyperlink"

	"github.com/mattn/go-runewidth"
)

const maxOSCBuf = 4096

type parseState uint8

const (
	stateGround parseState = iota
	stateESC
	stateCSI
	stateOSC
	stateOSCESC
	stateString    // DCS (ESC P), APC (ESC _), PM (ESC ^), SOS (ESC X)
	stateStringESC // saw ESC inside DCS/APC/PM/SOS waiting for '\'
	stateCharset
)

// Snapshot is an immutable point-in-time view of a Terminal's visible grid.
type Snapshot struct {
	Cols          int
	Rows          int
	CursorX       int
	CursorY       int
	CursorVisible bool
	Title         string
	Epoch         uint64
	Scrollback    int
	ScrollOffset  int
	Cells         []Cell
	Links         []Link
}

// Terminal is a fast, thread-safe, strictly encapsulated VT100/ANSI virtual terminal
// emulator with alternate screen buffer and bounded ring scrollback.
// Zero exported fields.
type Terminal struct {
	mu            sync.RWMutex
	cols          int
	rows          int
	cells         []Cell
	altCells      []Cell
	inAlt         bool
	curX          int
	curY          int
	savedX        int
	savedY        int
	scrollTop     int
	scrollBot     int
	fg            Color
	bg            Color
	attrs         Attr
	link          uint32
	links         hyperlink.Table
	linkCompactAt int
	cursorVisible bool
	wrapPending   bool
	lastRune      rune
	title         string

	// DEC Mode 2026 synchronized output buffer prevents mid-frame tearing on Ink/agy/claude/codex.
	syncMode   bool
	syncStart  time.Time
	syncCells  []Cell
	syncCols   int
	syncRows   int
	syncCurX   int
	syncCurY   int
	syncCurVis bool

	scrollback [][]Cell
	maxScroll  int

	state       parseState
	csiBuf      []byte
	oscBuf      []byte
	oscOverflow bool
	utf8Buf     [4]byte
	utf8Len     int
	onReply     func([]byte)
	answers     answers
	keys        keyboard

	epoch atomic.Uint64
}

// SetReplyHandler registers a callback used to answer terminal capability queries
// (DSR CSI 6n, DA CSI c, OSC 10/11 color queries) back to the PTY master fd.
func (t *Terminal) SetReplyHandler(fn func([]byte)) {
	t.mu.Lock()
	t.onReply = fn
	t.mu.Unlock()
}

// New creates a new VT100 Terminal with the given dimensions.
func New(cols, rows int) *Terminal {
	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}
	return &Terminal{
		cols: cols, rows: rows, scrollBot: rows - 1, cursorVisible: true, maxScroll: 2000,
		csiBuf: make([]byte, 0, 64), oscBuf: make([]byte, 0, 128),
		cells: makeBlankGrid(cols, rows), altCells: makeBlankGrid(cols, rows),
	}
}

// Epoch returns the atomic mutation counter for dirty-checking without locking.
func (t *Terminal) Epoch() uint64 {
	return t.epoch.Load()
}

// Resize resizes the virtual terminal grid while preserving existing visible content.
func (t *Terminal) Resize(cols, rows int) {
	cols, rows = max(cols, 2), max(rows, 2)
	t.mu.Lock()
	defer t.mu.Unlock()
	if cols == t.cols && rows == t.rows {
		return
	}
	t.cells = resizeGrid(t.cells, t.cols, t.rows, cols, rows)
	t.altCells = resizeGrid(t.altCells, t.cols, t.rows, cols, rows)
	t.cols, t.rows, t.scrollTop, t.scrollBot = cols, rows, 0, rows-1
	t.curX, t.curY = clamp(t.curX, 0, cols-1), clamp(t.curY, 0, rows-1)
	t.wrapPending, t.syncMode, t.syncCells = false, false, nil
	t.epoch.Add(1)
}

// Write ingests raw PTY output bytes into the VT100 state machine.
func (t *Terminal) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	t.mu.Lock()
	for _, b := range p {
		t.feedByte(b)
	}
	t.mu.Unlock()
	t.epoch.Add(1)
	return len(p), nil
}

// ScrollbackLen returns the number of lines currently retained in scrollback history.
func (t *Terminal) ScrollbackLen() int {
	t.mu.RLock()
	n := len(t.scrollback)
	t.mu.RUnlock()
	return n
}

// Snapshot copies the visible cell grid into a Snapshot (reusing dst if large enough).
func (t *Terminal) Snapshot(dst []Cell) Snapshot {
	return t.SnapshotAt(0, dst)
}

// SnapshotAt captures the terminal grid scrolled back by scrollOffset lines into
// scrollback history (0 = live bottom). ScrollOffset is clamped to [0, len(scrollback)].
func (t *Terminal) SnapshotAt(scrollOffset int, dst []Cell) Snapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	sbLen := len(t.scrollback)
	if scrollOffset <= 0 {
		if t.syncMode && len(t.syncCells) == t.syncCols*t.syncRows && time.Since(t.syncStart) < 120*time.Millisecond {
			dst = fitCells(dst, len(t.syncCells))
			copy(dst, t.syncCells)
			return Snapshot{
				Cols: t.syncCols, Rows: t.syncRows, CursorX: t.syncCurX, CursorY: t.syncCurY,
				CursorVisible: t.syncCurVis, Title: t.title, Epoch: t.epoch.Load(),
				Scrollback: sbLen, Cells: dst, Links: t.extractCellLinks(dst),
			}
		}
		dst = fitCells(dst, t.cols*t.rows)
		copy(dst, t.activeGrid())
		return Snapshot{
			Cols: t.cols, Rows: t.rows, CursorX: t.curX, CursorY: t.curY,
			CursorVisible: t.cursorVisible, Title: t.title, Epoch: t.epoch.Load(),
			Scrollback: sbLen, Cells: dst, Links: t.extractCellLinks(dst),
		}
	}

	scrollOffset = min(scrollOffset, sbLen)
	dst = fitCells(dst, t.cols*t.rows)
	blank := BlankCell(ColorDefault, ColorDefault, 0)
	grid := t.activeGrid()
	startRow := sbLen - scrollOffset
	for y := 0; y < t.rows; y++ {
		dstOff := y * t.cols
		virtRow := startRow + y
		if virtRow < sbLen {
			src := t.scrollback[virtRow]
			copied := min(len(src), t.cols)
			copy(dst[dstOff:dstOff+copied], src[:copied])
			for x := copied; x < t.cols; x++ {
				dst[dstOff+x] = blank
			}
		} else {
			screenRow := virtRow - sbLen
			if screenRow >= 0 && screenRow < t.rows {
				srcOff := screenRow * t.cols
				copy(dst[dstOff:dstOff+t.cols], grid[srcOff:srcOff+t.cols])
			} else {
				for x := 0; x < t.cols; x++ {
					dst[dstOff+x] = blank
				}
			}
		}
	}
	return Snapshot{
		Cols:          t.cols,
		Rows:          t.rows,
		CursorX:       t.curX,
		CursorY:       t.curY,
		CursorVisible: false,
		Title:         t.title,
		Epoch:         t.epoch.Load(),
		Scrollback:    sbLen,
		ScrollOffset:  scrollOffset,
		Cells:         dst,
		Links:         t.extractCellLinks(dst),
	}
}

// HistoryLines returns all scrollback lines followed by the current visible grid
// lines (each trimmed of trailing spaces), plus terminal dimensions and cursor
// coordinates (curY offset into the returned slice). Used by terminal copy mode.
func (t *Terminal) HistoryLines() (lines []string, cols, rows, curX, curY, scrollback int) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cols, rows, curX, scrollback = t.cols, t.rows, t.curX, len(t.scrollback)
	curY = scrollback + t.curY
	lines = make([]string, 0, scrollback+rows)
	for _, sbRow := range t.scrollback {
		lines = append(lines, RowPlainText(sbRow))
	}
	grid := t.activeGrid()
	for y := 0; y < rows; y++ {
		lines = append(lines, RowPlainText(grid[y*cols:(y+1)*cols]))
	}
	return lines, cols, rows, curX, curY, scrollback
}

// PlainText returns trimmed visible lines from the terminal for snapshots, Feed cards, and MCP.
func (t *Terminal) PlainText() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	grid := t.activeGrid()
	lines := make([]string, t.rows)
	lastNonEmpty := -1
	for y := 0; y < t.rows; y++ {
		trimmed := RowPlainText(grid[y*t.cols : (y+1)*t.cols])
		lines[y] = trimmed
		if trimmed != "" {
			lastNonEmpty = y
		}
	}
	if lastNonEmpty < 0 {
		return ""
	}
	return strings.Join(lines[:lastNonEmpty+1], "\n")
}

// RecentLines returns the last n non-empty lines from scrollback + screen.
func (t *Terminal) RecentLines(n int) []string {
	text := t.PlainText()
	if text == "" {
		return nil
	}
	all := strings.Split(text, "\n")
	var nonEmpty []string
	for _, line := range all {
		if strings.TrimSpace(line) != "" {
			nonEmpty = append(nonEmpty, line)
		}
	}
	if n > 0 && len(nonEmpty) > n {
		nonEmpty = nonEmpty[len(nonEmpty)-n:]
	}
	return nonEmpty
}

func (t *Terminal) activeGrid() []Cell {
	if t.inAlt {
		return t.altCells
	}
	return t.cells
}

func (t *Terminal) feedByte(b byte) {
	switch t.state {
	case stateGround:
		t.feedGround(b)
	case stateESC:
		t.feedESC(b)
	case stateCSI:
		t.feedCSI(b)
	case stateOSC:
		t.feedOSC(b)
	case stateOSCESC:
		if b == '\\' {
			t.applyOSC()
			t.state = stateGround
		} else if b == 0x1b {
			// Stay in stateOSCESC waiting for '\'
		} else {
			// Unterminated OSC aborted by a new ESC sequence (e.g. ESC [): dispatch the new ESC cleanly.
			t.state = stateESC
			t.feedESC(b)
		}
	case stateString:
		if b == 0x1b {
			t.state = stateStringESC
		}
	case stateStringESC:
		if b == '\\' {
			t.state = stateGround
		} else if b != 0x1b {
			t.state = stateString
		}
	case stateCharset:
		t.state = stateGround
	}
}

func (t *Terminal) feedGround(b byte) {
	if t.utf8Len > 0 {
		if b&0xC0 == 0x80 {
			t.utf8Buf[t.utf8Len] = b
			t.utf8Len++
			if utf8.FullRune(t.utf8Buf[:t.utf8Len]) {
				r, _ := utf8.DecodeRune(t.utf8Buf[:t.utf8Len])
				t.utf8Len = 0
				t.putRune(r)
			}
			return
		}
		t.utf8Len = 0
	}

	switch b {
	case 0x1b:
		t.state = stateESC
	case '\r':
		t.curX = 0
		t.wrapPending = false
	case '\n', 0x0b, 0x0c:
		t.lineFeed()
	case '\b':
		t.wrapPending = false
		if t.curX > 0 {
			t.curX--
		}
	case '\t':
		t.wrapPending = false
		next := ((t.curX / 8) + 1) * 8
		if next >= t.cols {
			next = t.cols - 1
		}
		t.curX = next
	case 0x07, 0x00, 0x0e, 0x0f:
		// Bell / NUL / shift in-out ignored
	default:
		if b < 0x20 {
			return
		}
		if b < 0x80 {
			t.putRune(rune(b))
			return
		}
		t.utf8Buf[0] = b
		t.utf8Len = 1
	}
}

func (t *Terminal) feedESC(b byte) {
	switch b {
	case '[':
		t.csiBuf = t.csiBuf[:0]
		t.state = stateCSI
	case ']':
		t.oscBuf = t.oscBuf[:0]
		t.oscOverflow = false
		t.state = stateOSC
	case 'P', '_', '^', 'X':
		// DCS, APC, PM, SOS string sequences — consume cleanly until ST (ESC \).
		t.state = stateString
	case '(', ')', '*', '+', '#':
		t.state = stateCharset
	case '7':
		t.savedX, t.savedY = t.curX, t.curY
		t.state = stateGround
	case '8':
		t.curX, t.curY = clamp(t.savedX, 0, t.cols-1), clamp(t.savedY, 0, t.rows-1)
		t.wrapPending = false
		t.state = stateGround
	case 'E':
		// NEL: Next Line (CR + LF)
		t.curX = 0
		t.lineFeed()
		t.state = stateGround
	case 'M':
		t.reverseIndex()
		t.state = stateGround
	case 'D':
		t.lineFeed()
		t.state = stateGround
	case 'c':
		t.reset()
		t.state = stateGround
	case '=', '>':
		// Application / normal keypad mode
		t.state = stateGround
	default:
		t.state = stateGround
	}
}

func (t *Terminal) feedCSI(b byte) {
	// C0 controls inside CSI execute immediately without aborting the sequence (ECMA-48).
	switch b {
	case 0x18, 0x1a:
		t.state = stateGround
		return
	case 0x1b:
		t.state = stateESC
		return
	case '\r':
		t.curX = 0
		t.wrapPending = false
		return
	case '\n', 0x0b, 0x0c:
		t.lineFeed()
		return
	case '\b':
		t.wrapPending = false
		if t.curX > 0 {
			t.curX--
		}
		return
	case 0x07, 0x00:
		return
	}
	if b >= 0x40 && b <= 0x7e {
		t.applyCSI(b, string(t.csiBuf))
		t.state = stateGround
		return
	}
	if len(t.csiBuf) < 128 {
		t.csiBuf = append(t.csiBuf, b)
	}
}

func (t *Terminal) feedOSC(b byte) {
	if b == 0x07 {
		t.applyOSC()
		t.state = stateGround
		return
	}
	if b == 0x1b {
		t.state = stateOSCESC
		return
	}
	if len(t.oscBuf) < maxOSCBuf {
		t.oscBuf = append(t.oscBuf, b)
	} else {
		t.oscOverflow = true
	}
}

func (t *Terminal) reply(data []byte) {
	if t.onReply != nil && len(data) > 0 {
		t.answers.add(data, t.onReply)
	}
}

func (t *Terminal) applyOSC() {
	s := string(t.oscBuf)
	if idx := strings.IndexByte(s, ';'); idx > 0 {
		code := s[:idx]
		val := s[idx+1:]
		switch code {
		case "0", "2":
			t.title = val
		case "8":
			if !t.oscOverflow {
				t.applyOSC8(val)
			}
		case "10":
			if val == "?" {
				t.reply([]byte("\x1b]10;rgb:e2e2/e8e8/f0f0\x1b\\"))
			}
		case "11":
			if val == "?" {
				t.reply([]byte("\x1b]11;rgb:1111/1111/1b1b\x1b\\"))
			}
		}
	}
}

// sanitizeWideOverwrite ensures overwriting cell (x, y) never leaves an orphaned
// wide-character lead cell (Width==2) or continuation cell (Width==0) in the row.
func (t *Terminal) sanitizeWideOverwrite(grid []Cell, x, y int, blank Cell) {
	if y < 0 || y >= t.rows || x < 0 || x >= t.cols {
		return
	}
	rowOff := y * t.cols
	cur := grid[rowOff+x]
	if cur.Width == 2 && x+1 < t.cols {
		grid[rowOff+x+1] = blank
	} else if cur.Width == 0 && x-1 >= 0 {
		grid[rowOff+x-1] = blank
	}
}

func (t *Terminal) putRune(r rune) {
	w := runewidth.RuneWidth(r)
	if w <= 0 {
		return
	}
	t.lastRune = r
	if t.wrapPending {
		t.curX = 0
		t.lineFeed()
		t.wrapPending = false
	}
	blank := BlankCell(t.fg, t.bg, 0)
	if w == 2 && t.curX == t.cols-1 {
		grid := t.activeGrid()
		t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
		grid[t.curY*t.cols+t.curX] = blank
		t.curX = 0
		t.lineFeed()
	}
	grid := t.activeGrid()
	idx := t.curY*t.cols + t.curX
	if idx >= 0 && idx < len(grid) {
		t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
		if w == 2 && t.curX+1 < t.cols {
			t.sanitizeWideOverwrite(grid, t.curX+1, t.curY, blank)
		}
		grid[idx] = Cell{Rune: r, FG: t.fg, BG: t.bg, Attrs: t.attrs, Width: uint8(w), Link: t.link}
		if w == 2 && t.curX+1 < t.cols {
			grid[idx+1] = Cell{Rune: 0, FG: t.fg, BG: t.bg, Attrs: t.attrs, Width: 0, Link: t.link}
		}
	}
	t.curX += w
	if t.curX >= t.cols {
		t.curX = t.cols - 1
		t.wrapPending = true
	}
}

func (t *Terminal) lineFeed() {
	t.wrapPending = false
	if t.curY == t.scrollBot {
		t.scrollUp(1)
		return
	}
	if t.curY < t.rows-1 {
		t.curY++
	}
}

func (t *Terminal) reverseIndex() {
	t.wrapPending = false
	if t.curY == t.scrollTop {
		t.scrollDown(1)
		return
	}
	if t.curY > 0 {
		t.curY--
	}
}

func (t *Terminal) scrollUp(n int) {
	if n < 1 {
		return
	}
	grid := t.activeGrid()
	top, bot := t.scrollTop, t.scrollBot
	if n > bot-top+1 {
		n = bot - top + 1
	}
	// Save evicted top lines to scrollback when on primary buffer.
	if !t.inAlt && top == 0 {
		for y := 0; y < n; y++ {
			line := make([]Cell, t.cols)
			copy(line, grid[y*t.cols:(y+1)*t.cols])
			t.scrollback = append(t.scrollback, line)
		}
		if len(t.scrollback) > t.maxScroll {
			t.scrollback = t.scrollback[len(t.scrollback)-t.maxScroll:]
		}
	}
	for y := top; y <= bot-n; y++ {
		copy(grid[y*t.cols:(y+1)*t.cols], grid[(y+n)*t.cols:(y+n+1)*t.cols])
	}
	blank := BlankCell(t.fg, t.bg, 0)
	for y := bot - n + 1; y <= bot; y++ {
		fillRow(grid, y, t.cols, blank)
	}
}

func (t *Terminal) scrollDown(n int) {
	if n < 1 {
		return
	}
	grid := t.activeGrid()
	top, bot := t.scrollTop, t.scrollBot
	if n > bot-top+1 {
		n = bot - top + 1
	}
	for y := bot; y >= top+n; y-- {
		copy(grid[y*t.cols:(y+1)*t.cols], grid[(y-n)*t.cols:(y-n+1)*t.cols])
	}
	blank := BlankCell(t.fg, t.bg, 0)
	for y := top; y < top+n; y++ {
		fillRow(grid, y, t.cols, blank)
	}
}

func (t *Terminal) reset() {
	t.cells = makeBlankGrid(t.cols, t.rows)
	t.altCells = makeBlankGrid(t.cols, t.rows)
	t.inAlt = false
	t.curX, t.curY = 0, 0
	t.scrollTop, t.scrollBot = 0, t.rows-1
	t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
	t.link = 0
	t.cursorVisible = true
	t.wrapPending = false
	t.keys.clear()
	if t.links.Len() > 0 {
		t.compactLinks()
	}
}

func (t *Terminal) applyOSC8(val string) {
	l, ok := hyperlink.ParseOSC8(val)
	if !ok {
		return
	}
	if l.Empty() {
		t.link = 0
		return
	}
	t.link = t.links.Intern(l)
	if limit := max(1024, t.linkCompactAt); t.links.Len() > limit {
		t.compactLinks()
		t.linkCompactAt = max(1024, t.links.Len()*2)
	}
}

func (t *Terminal) compactLinks() {
	t.links.Compact(func(remap func(uint32) uint32) {
		t.link = remap(t.link)
		remapCells(t.cells, remap)
		remapCells(t.altCells, remap)
		remapCells(t.syncCells, remap)
		for _, row := range t.scrollback {
			remapCells(row, remap)
		}
	})
}

func (t *Terminal) extractCellLinks(cells []Cell) []Link {
	return t.links.Extract(func(remap func(uint32) uint32) { remapCells(cells, remap) })
}

func remapCells(cells []Cell, remap func(uint32) uint32) {
	for i := range cells {
		if cells[i].Link != 0 {
			cells[i].Link = remap(cells[i].Link)
		}
	}
}

func fitCells(dst []Cell, n int) []Cell {
	if cap(dst) < n {
		return make([]Cell, n)
	}
	return dst[:n]
}

func makeBlankGrid(cols, rows int) []Cell {
	grid := make([]Cell, cols*rows)
	blank := BlankCell(ColorDefault, ColorDefault, 0)
	for i := range grid {
		grid[i] = blank
	}
	return grid
}

func resizeGrid(old []Cell, oldCols, oldRows, newCols, newRows int) []Cell {
	dst := makeBlankGrid(newCols, newRows)
	copyRows, copyCols := min(oldRows, newRows), min(oldCols, newCols)
	for y := 0; y < copyRows; y++ {
		copy(dst[y*newCols:y*newCols+copyCols], old[y*oldCols:y*oldCols+copyCols])
	}
	return dst
}

func fillRow(grid []Cell, y, cols int, blank Cell) {
	off := y * cols
	for x := 0; x < cols; x++ {
		grid[off+x] = blank
	}
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
