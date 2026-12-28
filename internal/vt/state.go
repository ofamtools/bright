package vt

import (
	"encoding/base64"
	"encoding/binary"
	"slices"

	"bright/internal/vt/hyperlink"
)

const encodedCellBytes = 14

// State is a serializable lossless snapshot of a Terminal's full screen state,
// alternate screen buffer, cursor, SGR state, and scrollback ring for zero-loss
// daemon exec handoff.
type State struct {
	Cols          int      `json:"cols"`
	Rows          int      `json:"rows"`
	CellsB64      string   `json:"cellsB64,omitempty"`
	AltCellsB64   string   `json:"altCellsB64,omitempty"`
	InAlt         bool     `json:"inAlt,omitempty"`
	CurX          int      `json:"curX"`
	CurY          int      `json:"curY"`
	SavedX        int      `json:"savedX,omitempty"`
	SavedY        int      `json:"savedY,omitempty"`
	ScrollTop     int      `json:"scrollTop,omitempty"`
	ScrollBot     int      `json:"scrollBot,omitempty"`
	FG            Color    `json:"fg,omitempty"`
	BG            Color    `json:"bg,omitempty"`
	Attrs         Attr     `json:"attrs,omitempty"`
	CursorVisible bool     `json:"cursorVisible"`
	WrapPending   bool     `json:"wrapPending,omitempty"`
	Title         string   `json:"title,omitempty"`
	Epoch         uint64   `json:"epoch,omitempty"`
	ScrollbackB64 []string `json:"scrollbackB64,omitempty"`
	// The beginning of a letter or a control sequence of which the rest has not come yet.
	Parse       int    `json:"parse,omitempty"`
	CSI         []byte `json:"csi,omitempty"`
	OSC         []byte `json:"osc,omitempty"`
	OSCOverflow bool   `json:"oscOverflow,omitempty"`
	UTF8        []byte `json:"utf8,omitempty"`
	// Keyboard is missing in a state that an older Bright saved.
	Keyboard   *KeyboardState   `json:"keyboard,omitempty"`
	Hyperlinks *hyperlink.State `json:"hyperlinks,omitempty"`
}

// EncodeCellLinks packs non-zero Cell.Link IDs into a compact sparse base64 string.
func EncodeCellLinks(cells []Cell) string {
	return hyperlink.EncodeRuns(len(cells), func(i int) uint32 { return cells[i].Link })
}

// DecodeCellLinks unpacks a sparse base64 link string encoded by EncodeCellLinks onto cells.
func DecodeCellLinks(b64 string, cells []Cell) error {
	return hyperlink.DecodeRuns(b64, len(cells), func(i int, id uint32) { cells[i].Link = id })
}

// EncodeCells packs a slice of Cell into a compact binary base64 string (14 bytes/cell).
func EncodeCells(cells []Cell) string {
	if len(cells) == 0 {
		return ""
	}
	buf := make([]byte, len(cells)*encodedCellBytes)
	for i, c := range cells {
		off := i * encodedCellBytes
		binary.LittleEndian.PutUint32(buf[off:], uint32(c.Rune))
		binary.LittleEndian.PutUint32(buf[off+4:], uint32(c.FG))
		binary.LittleEndian.PutUint32(buf[off+8:], uint32(c.BG))
		buf[off+12] = byte(c.Attrs)
		buf[off+13] = c.Width
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// DecodeCells unpacks a base64 binary cell slice into dst (reusing capacity when possible).
func DecodeCells(b64 string, dst []Cell) ([]Cell, error) {
	if b64 == "" {
		return dst[:0], nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	n := len(raw) / encodedCellBytes
	dst = fitCells(dst, n)
	for i := 0; i < n; i++ {
		off := i * encodedCellBytes
		dst[i] = Cell{
			Rune:  rune(binary.LittleEndian.Uint32(raw[off:])),
			FG:    Color(binary.LittleEndian.Uint32(raw[off+4:])),
			BG:    Color(binary.LittleEndian.Uint32(raw[off+8:])),
			Attrs: Attr(raw[off+12]),
			Width: raw[off+13],
		}
	}
	return dst, nil
}

// ExportState captures the Terminal's complete screen state for zero-loss handoff.
func (t *Terminal) ExportState() State {
	t.mu.RLock()
	defer t.mu.RUnlock()

	scrollB64 := make([]string, len(t.scrollback))
	trimmed := make([][]Cell, len(t.scrollback))
	for i, row := range t.scrollback {
		trimmed[i] = trimTrailingBlankCells(row)
		scrollB64[i] = EncodeCells(trimmed[i])
	}
	hl := t.links.Export(
		t.link, len(t.cells), func(i int) uint32 { return t.cells[i].Link },
		len(t.altCells), func(i int) uint32 { return t.altCells[i].Link },
		len(trimmed), func(r int) int { return len(trimmed[r]) }, func(r, c int) uint32 { return trimmed[r][c].Link },
	)

	keys := t.keys.state()
	return State{
		Keyboard: &keys, Hyperlinks: hl, Cols: t.cols, Rows: t.rows,
		CellsB64: EncodeCells(t.cells), AltCellsB64: EncodeCells(t.altCells), InAlt: t.inAlt,
		CurX: t.curX, CurY: t.curY, SavedX: t.savedX, SavedY: t.savedY,
		ScrollTop: t.scrollTop, ScrollBot: t.scrollBot, FG: t.fg, BG: t.bg, Attrs: t.attrs,
		CursorVisible: t.cursorVisible, WrapPending: t.wrapPending, Title: t.title, Epoch: t.epoch.Load(),
		ScrollbackB64: scrollB64, Parse: int(t.state), CSI: slices.Clone(t.csiBuf),
		OSC: slices.Clone(t.oscBuf), OSCOverflow: t.oscOverflow, UTF8: slices.Clone(t.utf8Buf[:t.utf8Len]),
	}
}

// Restore reconstructs a Terminal from a previously exported State.
func Restore(st State) *Terminal {
	t := New(st.Cols, st.Rows)
	t.ApplyState(st)
	return t
}

// ApplyState replaces the Terminal's grids, cursor, SGR state, and scrollback
// with the values from st.
func (t *Terminal) ApplyState(st State) {
	cols := max(st.Cols, 1)
	rows := max(st.Rows, 1)

	t.mu.Lock()
	defer t.mu.Unlock()

	t.cols = cols
	t.rows = rows
	t.cells = makeBlankGrid(cols, rows)
	if decoded, err := DecodeCells(st.CellsB64, nil); err == nil && len(decoded) > 0 {
		copy(t.cells, decoded)
	}
	t.altCells = makeBlankGrid(cols, rows)
	if decoded, err := DecodeCells(st.AltCellsB64, nil); err == nil && len(decoded) > 0 {
		copy(t.altCells, decoded)
	}
	t.inAlt = st.InAlt
	t.state = parseState(st.Parse)
	t.csiBuf = append(t.csiBuf[:0], st.CSI...)
	t.oscBuf = append(t.oscBuf[:0], st.OSC...)
	t.oscOverflow = st.OSCOverflow
	t.utf8Len = copy(t.utf8Buf[:], st.UTF8)
	t.curX = clamp(st.CurX, 0, cols-1)
	t.curY = clamp(st.CurY, 0, rows-1)
	t.savedX = clamp(st.SavedX, 0, cols-1)
	t.savedY = clamp(st.SavedY, 0, rows-1)

	top := clamp(st.ScrollTop, 0, rows-1)
	bot := clamp(st.ScrollBot, 0, rows-1)
	if bot <= top {
		top, bot = 0, rows-1
	}
	t.scrollTop = top
	t.scrollBot = bot
	t.fg = st.FG
	t.bg = st.BG
	t.attrs = st.Attrs
	t.cursorVisible = st.CursorVisible
	t.wrapPending = st.WrapPending
	t.title = st.Title
	t.syncMode = false
	t.syncCells = nil
	t.keys.clear()
	if st.Keyboard != nil {
		t.keys = newKeyboard(*st.Keyboard)
	}

	sbStart := 0
	if len(st.ScrollbackB64) > 0 {
		limit := len(st.ScrollbackB64)
		if t.maxScroll > 0 && limit > t.maxScroll {
			sbStart = limit - t.maxScroll
		}
		t.scrollback = make([][]Cell, 0, limit-sbStart)
		for _, enc := range st.ScrollbackB64[sbStart:] {
			row := makeBlankGrid(cols, 1)
			if decoded, err := DecodeCells(enc, nil); err == nil && len(decoded) > 0 {
				copy(row, decoded)
			}
			t.scrollback = append(t.scrollback, row)
		}
	}
	t.link = t.links.Restore(
		st.Hyperlinks, len(t.cells), func(i int, id uint32) { t.cells[i].Link = id },
		len(t.altCells), func(i int, id uint32) { t.altCells[i].Link = id },
		sbStart, len(t.scrollback), func(r int) int { return len(t.scrollback[r]) },
		func(r, c int, id uint32) { t.scrollback[r][c].Link = id },
	)

	ep := st.Epoch
	if ep == 0 {
		ep = 1
	}
	t.epoch.Store(ep)
}

func trimTrailingBlankCells(row []Cell) []Cell {
	end := len(row)
	for end > 0 {
		c := row[end-1]
		if (c.Rune == 0 || c.Rune == ' ') && c.FG == ColorDefault && c.BG == ColorDefault && c.Attrs == 0 && c.Width <= 1 && c.Link == 0 {
			end--
			continue
		}
		break
	}
	return row[:end]
}
