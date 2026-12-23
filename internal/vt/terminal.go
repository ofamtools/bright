package vt

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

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

	state   parseState
	csiBuf  []byte
	oscBuf  []byte
	utf8Buf [4]byte
	utf8Len int
	onReply func([]byte)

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
	t := &Terminal{
		cols:          cols,
		rows:          rows,
		scrollTop:     0,
		scrollBot:     rows - 1,
		cursorVisible: true,
		maxScroll:     2000,
		csiBuf:        make([]byte, 0, 64),
		oscBuf:        make([]byte, 0, 128),
	}
	t.cells = makeBlankGrid(cols, rows)
	t.altCells = makeBlankGrid(cols, rows)
	return t
}

// Epoch returns the atomic mutation counter for dirty-checking without locking.
func (t *Terminal) Epoch() uint64 {
	return t.epoch.Load()
}

// Resize resizes the virtual terminal grid while preserving existing visible content.
func (t *Terminal) Resize(cols, rows int) {
	if cols < 2 {
		cols = 2
	}
	if rows < 2 {
		rows = 2
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if cols == t.cols && rows == t.rows {
		return
	}
	t.cells = resizeGrid(t.cells, t.cols, t.rows, cols, rows)
	t.altCells = resizeGrid(t.altCells, t.cols, t.rows, cols, rows)
	t.cols = cols
	t.rows = rows
	t.scrollTop = 0
	t.scrollBot = rows - 1
	t.curX = clamp(t.curX, 0, cols-1)
	t.curY = clamp(t.curY, 0, rows-1)
	t.wrapPending = false
	t.syncMode = false
	t.syncCells = nil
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
			n := len(t.syncCells)
			if cap(dst) < n {
				dst = make([]Cell, n)
			} else {
				dst = dst[:n]
			}
			copy(dst, t.syncCells)
			return Snapshot{
				Cols:          t.syncCols,
				Rows:          t.syncRows,
				CursorX:       t.syncCurX,
				CursorY:       t.syncCurY,
				CursorVisible: t.syncCurVis,
				Title:         t.title,
				Epoch:         t.epoch.Load(),
				Scrollback:    sbLen,
				ScrollOffset:  0,
				Cells:         dst,
			}
		}
		n := t.cols * t.rows
		if cap(dst) < n {
			dst = make([]Cell, n)
		} else {
			dst = dst[:n]
		}
		copy(dst, t.activeGrid())
		return Snapshot{
			Cols:          t.cols,
			Rows:          t.rows,
			CursorX:       t.curX,
			CursorY:       t.curY,
			CursorVisible: t.cursorVisible,
			Title:         t.title,
			Epoch:         t.epoch.Load(),
			Scrollback:    sbLen,
			ScrollOffset:  0,
			Cells:         dst,
		}
	}

	if scrollOffset > sbLen {
		scrollOffset = sbLen
	}
	n := t.cols * t.rows
	if cap(dst) < n {
		dst = make([]Cell, n)
	} else {
		dst = dst[:n]
	}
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
	}
}

// HistoryLines returns all scrollback lines followed by the current visible grid
// lines (each trimmed of trailing spaces), plus terminal dimensions and cursor
// coordinates (curY offset into the returned slice). Used by terminal copy mode.
func (t *Terminal) HistoryLines() (lines []string, cols, rows, curX, curY, scrollback int) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cols, rows = t.cols, t.rows
	curX = t.curX
	scrollback = len(t.scrollback)
	curY = scrollback + t.curY
	lines = make([]string, 0, scrollback+rows)

	rowToString := func(cells []Cell) string {
		var sb strings.Builder
		for _, c := range cells {
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		return strings.TrimRight(sb.String(), " ")
	}

	for _, sbRow := range t.scrollback {
		lines = append(lines, rowToString(sbRow))
	}
	grid := t.activeGrid()
	for y := 0; y < rows; y++ {
		off := y * cols
		lines = append(lines, rowToString(grid[off:off+cols]))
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
		var sb strings.Builder
		rowOff := y * t.cols
		for x := 0; x < t.cols; x++ {
			c := grid[rowOff+x]
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		trimmed := strings.TrimRight(sb.String(), " ")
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
	if len(t.oscBuf) < 512 {
		t.oscBuf = append(t.oscBuf, b)
	}
}

func (t *Terminal) reply(data []byte) {
	if t.onReply != nil && len(data) > 0 {
		cp := append([]byte(nil), data...)
		go t.onReply(cp)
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
		grid[idx] = Cell{Rune: r, FG: t.fg, BG: t.bg, Attrs: t.attrs, Width: uint8(w)}
		if w == 2 && t.curX+1 < t.cols {
			grid[idx+1] = Cell{Rune: 0, FG: t.fg, BG: t.bg, Attrs: t.attrs, Width: 0}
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

func (t *Terminal) applyCSI(final byte, raw string) {
	// Parse ECMA-48 CSI components: optional prefix (`?`, `>`, `<`, `=`),
	// parameter bytes (`0-9`, `;`, `:`), and optional intermediate bytes (`0x20..0x2f`).
	var prefix byte
	if len(raw) > 0 && (raw[0] == '?' || raw[0] == '>' || raw[0] == '<' || raw[0] == '=') {
		prefix = raw[0]
		raw = raw[1:]
	}
	paramStr := raw
	inter := ""
	for i := 0; i < len(raw); i++ {
		if raw[i] >= 0x20 && raw[i] <= 0x2f {
			paramStr = raw[:i]
			inter = raw[i:]
			break
		}
	}

	params := parseCSIParams(paramStr)
	p0 := func(def int) int {
		if len(params) == 0 || params[0] == 0 {
			return def
		}
		return params[0]
	}

	if prefix == '>' {
		if final == 'c' && inter == "" {
			t.reply([]byte("\x1b[>1;10;0c"))
		}
		return
	}
	// Ignore Kitty keyboard push/pop/set (`<`, `=`) and unknown private prefixes —
	// crucially prevents `CSI < u` from colliding with `CSI u` (Restore Cursor)!
	if prefix == '<' || prefix == '=' {
		return
	}

	if prefix == '?' {
		if inter == "$" && final == 'p' {
			// DECRQM: Query DEC Private Mode
			mode := 0
			if len(params) > 0 {
				mode = params[0]
			}
			state := 0 // 0=not recognized, 1=set, 2=reset
			switch mode {
			case 25:
				if t.cursorVisible {
					state = 1
				} else {
					state = 2
				}
			case 1049, 47, 1047:
				if t.inAlt {
					state = 1
				} else {
					state = 2
				}
			case 2026:
				if t.syncMode {
					state = 1
				} else {
					state = 2
				}
			case 2004:
				state = 2
			}
			t.reply([]byte("\x1b[?" + strconv.Itoa(mode) + ";" + strconv.Itoa(state) + "$y"))
			return
		}
		if inter != "" {
			return
		}
		switch final {
		case 'u':
			// Kitty keyboard protocol query -> report legacy mode 0 so CLIs use standard CSI keys.
			t.reply([]byte("\x1b[?0u"))
		case 'n':
			if len(params) > 0 && params[0] == 6 {
				t.reply([]byte("\x1b[?" + strconv.Itoa(t.curY+1) + ";" + strconv.Itoa(t.curX+1) + "R"))
			}
		case 'h':
			for _, p := range params {
				switch p {
				case 25:
					t.cursorVisible = true
				case 1049:
					t.savedX, t.savedY = t.curX, t.curY
					t.inAlt = true
					t.altCells = makeBlankGrid(t.cols, t.rows)
					t.curX, t.curY = 0, 0
					t.wrapPending = false
				case 47, 1047:
					t.inAlt = true
					t.altCells = makeBlankGrid(t.cols, t.rows)
					t.curX, t.curY = 0, 0
					t.wrapPending = false
				case 2026:
					// Begin synchronized output: freeze snapshot until ?2026l so no half-drawn frame renders.
					if !t.syncMode {
						grid := t.activeGrid()
						t.syncCells = append(t.syncCells[:0], grid...)
						t.syncCols = t.cols
						t.syncRows = t.rows
						t.syncCurX = t.curX
						t.syncCurY = t.curY
						t.syncCurVis = t.cursorVisible
					}
					t.syncMode = true
					t.syncStart = time.Now()
				}
			}
		case 'l':
			for _, p := range params {
				switch p {
				case 25:
					t.cursorVisible = false
				case 1049:
					t.inAlt = false
					t.curX, t.curY = clamp(t.savedX, 0, t.cols-1), clamp(t.savedY, 0, t.rows-1)
					t.wrapPending = false
				case 47, 1047:
					t.inAlt = false
					t.wrapPending = false
				case 2026:
					t.syncMode = false
				}
			}
		}
		return
	}

	if inter != "" {
		if inter == "!" && final == 'p' {
			// DECSTR: soft terminal reset
			t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
			t.scrollTop, t.scrollBot = 0, t.rows-1
			t.cursorVisible = true
			t.wrapPending = false
		}
		return
	}

	grid := t.activeGrid()
	blank := BlankCell(t.fg, t.bg, 0)

	switch final {
	case 'A':
		t.wrapPending = false
		lo := 0
		if t.curY >= t.scrollTop {
			lo = t.scrollTop
		}
		t.curY = clamp(t.curY-p0(1), lo, t.rows-1)
	case 'B', 'e':
		t.wrapPending = false
		hi := t.rows - 1
		if t.curY <= t.scrollBot {
			hi = t.scrollBot
		}
		t.curY = clamp(t.curY+p0(1), 0, hi)
	case 'C', 'a':
		t.wrapPending = false
		t.curX = clamp(t.curX+p0(1), 0, t.cols-1)
	case 'D':
		t.wrapPending = false
		t.curX = clamp(t.curX-p0(1), 0, t.cols-1)
	case 'E':
		// CNL: Cursor Next Line (move down n lines and to column 0)
		t.wrapPending = false
		hi := t.rows - 1
		if t.curY <= t.scrollBot {
			hi = t.scrollBot
		}
		t.curY = clamp(t.curY+p0(1), 0, hi)
		t.curX = 0
	case 'F':
		// CPL: Cursor Previous Line (move up n lines and to column 0)
		t.wrapPending = false
		lo := 0
		if t.curY >= t.scrollTop {
			lo = t.scrollTop
		}
		t.curY = clamp(t.curY-p0(1), lo, t.rows-1)
		t.curX = 0
	case 'G', '`':
		t.wrapPending = false
		t.curX = clamp(p0(1)-1, 0, t.cols-1)
	case 'd':
		t.wrapPending = false
		t.curY = clamp(p0(1)-1, 0, t.rows-1)
	case 'H', 'f':
		t.wrapPending = false
		row := 1
		col := 1
		if len(params) >= 1 && params[0] > 0 {
			row = params[0]
		}
		if len(params) >= 2 && params[1] > 0 {
			col = params[1]
		}
		t.curY = clamp(row-1, 0, t.rows-1)
		t.curX = clamp(col-1, 0, t.cols-1)
	case 'I':
		// CHT: Cursor Forward Tabulation
		t.wrapPending = false
		for n := p0(1); n > 0; n-- {
			next := ((t.curX / 8) + 1) * 8
			if next >= t.cols {
				t.curX = t.cols - 1
				break
			}
			t.curX = next
		}
	case 'Z':
		// CBT: Cursor Backward Tabulation
		t.wrapPending = false
		for n := p0(1); n > 0; n-- {
			if t.curX == 0 {
				break
			}
			t.curX = ((t.curX - 1) / 8) * 8
		}
	case 'b':
		// REP: Repeat preceding graphic character n times (heavily used by Ink/agy/ultraviolet)
		if t.lastRune != 0 {
			n := p0(1)
			if n > t.cols*t.rows {
				n = t.cols * t.rows
			}
			for i := 0; i < n; i++ {
				t.putRune(t.lastRune)
			}
		}
	case 'J':
		t.wrapPending = false
		mode := 0
		if len(params) > 0 {
			mode = params[0]
		}
		switch mode {
		case 0:
			t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
			for x := t.curX; x < t.cols; x++ {
				grid[t.curY*t.cols+x] = blank
			}
			for y := t.curY + 1; y < t.rows; y++ {
				fillRow(grid, y, t.cols, blank)
			}
		case 1:
			for y := 0; y < t.curY; y++ {
				fillRow(grid, y, t.cols, blank)
			}
			t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
			for x := 0; x <= t.curX; x++ {
				grid[t.curY*t.cols+x] = blank
			}
		case 2, 3:
			for y := 0; y < t.rows; y++ {
				fillRow(grid, y, t.cols, blank)
			}
		}
	case 'K':
		t.wrapPending = false
		mode := 0
		if len(params) > 0 {
			mode = params[0]
		}
		rowOff := t.curY * t.cols
		switch mode {
		case 0:
			t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
			for x := t.curX; x < t.cols; x++ {
				grid[rowOff+x] = blank
			}
		case 1:
			t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
			for x := 0; x <= t.curX; x++ {
				grid[rowOff+x] = blank
			}
		case 2:
			fillRow(grid, t.curY, t.cols, blank)
		}
	case 'X':
		// ECH: Erase Characters — replace n cells from cursor with blanks (used by Ink/agy)
		t.wrapPending = false
		n := p0(1)
		rowOff := t.curY * t.cols
		end := t.curX + n
		if end > t.cols {
			end = t.cols
		}
		for x := t.curX; x < end; x++ {
			t.sanitizeWideOverwrite(grid, x, t.curY, blank)
			grid[rowOff+x] = blank
		}
	case 'S':
		t.scrollUp(p0(1))
	case 'T':
		t.scrollDown(p0(1))
	case 'L':
		t.wrapPending = false
		n := p0(1)
		oldTop := t.scrollTop
		t.scrollTop = t.curY
		t.scrollDown(n)
		t.scrollTop = oldTop
	case 'M':
		t.wrapPending = false
		n := p0(1)
		oldTop := t.scrollTop
		t.scrollTop = t.curY
		t.scrollUp(n)
		t.scrollTop = oldTop
	case 'P':
		t.wrapPending = false
		n := p0(1)
		rowOff := t.curY * t.cols
		t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
		for x := t.curX; x < t.cols; x++ {
			if x+n < t.cols {
				grid[rowOff+x] = grid[rowOff+x+n]
			} else {
				grid[rowOff+x] = blank
			}
		}
		if t.curX < t.cols && grid[rowOff+t.curX].Width == 0 {
			grid[rowOff+t.curX] = blank
		}
	case '@':
		t.wrapPending = false
		n := p0(1)
		rowOff := t.curY * t.cols
		t.sanitizeWideOverwrite(grid, t.curX, t.curY, blank)
		for x := t.cols - 1; x >= t.curX; x-- {
			if x-n >= t.curX {
				grid[rowOff+x] = grid[rowOff+x-n]
			} else {
				grid[rowOff+x] = blank
			}
		}
		if grid[rowOff+t.cols-1].Width == 2 {
			grid[rowOff+t.cols-1] = blank
		}
	case 'r':
		top := 1
		bot := t.rows
		if len(params) >= 1 && params[0] > 0 {
			top = params[0]
		}
		if len(params) >= 2 && params[1] > 0 {
			bot = params[1]
		}
		if top < bot && bot <= t.rows {
			t.scrollTop = top - 1
			t.scrollBot = bot - 1
			t.curX, t.curY = 0, 0
			t.wrapPending = false
		}
	case 's':
		t.savedX, t.savedY = t.curX, t.curY
	case 'u':
		t.curX, t.curY = clamp(t.savedX, 0, t.cols-1), clamp(t.savedY, 0, t.rows-1)
		t.wrapPending = false
	case 'n':
		if len(params) > 0 {
			switch params[0] {
			case 5:
				t.reply([]byte("\x1b[0n"))
			case 6:
				t.reply([]byte("\x1b[" + strconv.Itoa(t.curY+1) + ";" + strconv.Itoa(t.curX+1) + "R"))
			}
		}
	case 'c':
		if len(params) == 0 || params[0] == 0 {
			t.reply([]byte("\x1b[?62;22c"))
		}
	case 'm':
		t.applySGRRaw(paramStr)
	}
}

// applySGRRaw handles both standard semicolon SGR (`38;2;r;g;b`) and modern colon
// subparameter SGR (`4:3`, `4:0`, `38:2::r:g:b`, `58:2::r:g:b`) without falsely resetting.
func (t *Terminal) applySGRRaw(paramStr string) {
	if paramStr == "" {
		t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
		return
	}
	tokens := strings.Split(paramStr, ";")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.Contains(tok, ":") {
			subs := strings.Split(tok, ":")
			head, _ := strconv.Atoi(subs[0])
			switch head {
			case 4:
				style := 1
				if len(subs) > 1 {
					style, _ = strconv.Atoi(subs[1])
				}
				if style == 0 {
					t.attrs &^= AttrUnderline
				} else {
					t.attrs |= AttrUnderline
				}
			case 38, 48:
				isFG := head == 38
				if len(subs) >= 3 && subs[1] == "5" {
					idx, _ := strconv.Atoi(subs[2])
					c := Indexed(uint8(clamp(idx, 0, 255)))
					if isFG {
						t.fg = c
					} else {
						t.bg = c
					}
				} else if len(subs) >= 5 && subs[1] == "2" {
					// Support both 38:2:r:g:b (5 parts) and ITU T.416 38:2:cs:r:g:b (6 parts)
					off := 2
					if len(subs) >= 6 {
						off = 3
					}
					r, _ := strconv.Atoi(subs[off])
					g, _ := strconv.Atoi(subs[off+1])
					b, _ := strconv.Atoi(subs[off+2])
					c := RGB(uint8(clamp(r, 0, 255)), uint8(clamp(g, 0, 255)), uint8(clamp(b, 0, 255)))
					if isFG {
						t.fg = c
					} else {
						t.bg = c
					}
				}
			case 58:
				// Underline color — consume cleanly without resetting attributes.
			}
			continue
		}

		p := 0
		if tok != "" {
			p, _ = strconv.Atoi(tok)
		}
		switch {
		case p == 0:
			t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
		case p == 1:
			t.attrs |= AttrBold
		case p == 2:
			t.attrs |= AttrDim
		case p == 3:
			t.attrs |= AttrItalic
		case p == 4:
			t.attrs |= AttrUnderline
		case p == 7:
			t.attrs |= AttrReverse
		case p == 22:
			t.attrs &^= AttrBold | AttrDim
		case p == 23:
			t.attrs &^= AttrItalic
		case p == 24:
			t.attrs &^= AttrUnderline
		case p == 27:
			t.attrs &^= AttrReverse
		case p >= 30 && p <= 37:
			t.fg = Indexed(uint8(p - 30))
		case p == 39:
			t.fg = ColorDefault
		case p >= 40 && p <= 47:
			t.bg = Indexed(uint8(p - 40))
		case p == 49:
			t.bg = ColorDefault
		case p >= 90 && p <= 97:
			t.fg = Indexed(uint8(p - 90 + 8))
		case p >= 100 && p <= 107:
			t.bg = Indexed(uint8(p - 100 + 8))
		case p == 38 || p == 48 || p == 58:
			isFG := p == 38
			isBG := p == 48
			if i+2 < len(tokens) && tokens[i+1] == "5" {
				idx, _ := strconv.Atoi(tokens[i+2])
				c := Indexed(uint8(clamp(idx, 0, 255)))
				if isFG {
					t.fg = c
				} else if isBG {
					t.bg = c
				}
				i += 2
			} else if i+4 < len(tokens) && tokens[i+1] == "2" {
				r, _ := strconv.Atoi(tokens[i+2])
				g, _ := strconv.Atoi(tokens[i+3])
				b, _ := strconv.Atoi(tokens[i+4])
				c := RGB(uint8(clamp(r, 0, 255)), uint8(clamp(g, 0, 255)), uint8(clamp(b, 0, 255)))
				if isFG {
					t.fg = c
				} else if isBG {
					t.bg = c
				}
				i += 4
			}
		case p == 59:
			// Default underline color
		}
	}
}

func (t *Terminal) reset() {
	t.cells = makeBlankGrid(t.cols, t.rows)
	t.altCells = makeBlankGrid(t.cols, t.rows)
	t.inAlt = false
	t.curX, t.curY = 0, 0
	t.scrollTop, t.scrollBot = 0, t.rows-1
	t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
	t.cursorVisible = true
	t.wrapPending = false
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
	copyRows := oldRows
	if newRows < copyRows {
		copyRows = newRows
	}
	copyCols := oldCols
	if newCols < copyCols {
		copyCols = newCols
	}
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

func parseCSIParams(s string) []int {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			continue
		}
		v, _ := strconv.Atoi(part)
		out[i] = v
	}
	return out
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
