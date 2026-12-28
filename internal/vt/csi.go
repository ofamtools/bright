package vt

import (
	"strconv"
	"strings"
	"time"
)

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

	if prefix != 0 && inter == "" {
		t.reply([]byte(t.keys.request(prefix, final, params, t.inAlt)))
	}
	if prefix == '>' {
		if final == 'c' && inter == "" {
			t.reply([]byte("\x1b[>1;10;0c"))
		}
		return
	}
	// Every other private prefix ends here too: `CSI < u` must never act as `CSI u` (Restore Cursor)!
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
			t.keys.clear()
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
