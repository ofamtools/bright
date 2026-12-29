package pullreq

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// line is one line of a hunk. word is the part that changed inside it.
type line struct {
	kind       byte
	text, word string
}

type hunk struct {
	old, new int
	where    string
	lines    []line
}

var hunks = []hunk{
	{38, 38, "func (c *Client) dial()", []line{
		{' ', "  conn, err := net.Dial(\"unix\", c.path)", ""},
		{' ', "  if err != nil {", ""},
		{'-', "    return nil, err", ""},
		{'+', "    if !stale(err) {", ""},
		{'+', "      return nil, err", ""},
		{'+', "    }", ""},
		{'+', "    return c.retry()", ""},
		{' ', "  }", ""},
		{' ', "  return conn, nil", ""},
	}},
	{61, 65, "func stale(err error) bool", []line{
		{' ', "func stale(err error) bool {", ""},
		{'-', "  return errors.Is(err, syscall.ECONNREFUSED)", ""},
		{'+', "  return errors.Is(err, syscall.ECONNREFUSED) ||", "||"},
		{'+', "    errors.Is(err, syscall.ENOENT)", ""},
		{' ', "}", ""},
		{'+', "", ""},
		{'+', "// retry unlinks a stale socket and dials once more.", ""},
		{'+', "func (c *Client) retry() (net.Conn, error) {", ""},
		{'+', "  _ = os.Remove(c.path)", ""},
		{'+', "  return net.Dial(\"unix\", c.path)", ""},
		{'+', "}", ""},
	}},
	{90, 102, "const (", []line{
		{' ', "const (", ""},
		{'-', "  dialTimeout = 2 * time.Second", "2 * time.Second"},
		{'+', "  dialTimeout = 500 * time.Millisecond", "500 * time.Millisecond"},
		{' ', "  maxFrame    = 1 << 20", ""},
		{' ', ")", ""},
	}},
}

// half is one side of a diff row: a line number and a line. no 0 means empty.
type half struct {
	no int
	l  line
}

// row is one screen row: the old side and the new side. A unified row has
// only one of them, or both for a line that did not change.
type row struct {
	head     string
	old, new half
}

// rows lays a hunk out, unified or side by side.
func rows(h hunk, split bool) []row {
	out := []row{{head: "@@ handshake.go:" + strconv.Itoa(h.new) + "  " + h.where}}
	o, n := h.old, h.new
	// open counts the removed lines at the end of out that have no partner yet.
	open := 0
	for _, l := range h.lines {
		switch l.kind {
		case '-':
			out = append(out, row{old: half{o, l}})
			open++
			o++
		case '+':
			if split && open > 0 {
				// Side by side, a removed line and its replacement share a row.
				out[len(out)-open].new = half{n, l}
				open--
			} else {
				out = append(out, row{new: half{n, l}})
				open = 0
			}
			n++
		default:
			out = append(out, row{old: half{o, l}, new: half{n, l}})
			open = 0
			o++
			n++
		}
	}
	return out
}

func hunkRows(i int, split bool) int { return len(rows(hunks[i], split)) }

// top is the first diff row on the screen, and the last one it can be: a hunk
// near the end cannot reach the top edge.
func (v *view) top() (at, last int) {
	total := 0
	for i := range hunks {
		n := hunkRows(i, v.split)
		if i == v.hunk {
			at = total + min(v.off, n-1)
		}
		total += n
	}
	last = max(total-v.page, 0)
	return min(at, last), last
}

func (v *view) drawDiff(p kit.Pen) {
	c := p.Pal()
	// Side by side needs 55 columns for each side; below that the diff is unified.
	v.split = p.W() >= 114
	v.page = p.H()
	var all []row
	for _, h := range hunks {
		all = append(all, rows(h, v.split)...)
	}
	top, _ := v.top()
	for y := 0; y < p.H() && top+y < len(all); y++ {
		r := all[top+y]
		switch {
		case r.head != "":
			p.Put(1, y, r.head, c.Cyan)
		case v.split:
			w := (p.W() - 4) / 2
			side(p.Sub(1, y, w, 1), r.old)
			side(p.Sub(w+3, y, w, 1), r.new)
		case r.old.no > 0 && r.new.no > 0:
			p.Right(1, y, 3, strconv.Itoa(r.old.no), c.Muted)
			side(p.Sub(5, y, p.W()-6, 1), r.new)
		case r.old.no > 0:
			p.Right(1, y, 3, strconv.Itoa(r.old.no), c.Muted)
			side(p.Sub(5, y, p.W()-6, 1), half{l: r.old.l})
		default:
			side(p.Sub(5, y, p.W()-6, 1), r.new)
		}
	}
}

// side draws "no sign text". The sign in the first column carries the
// meaning; the colour only repeats it.
func side(p kit.Pen, h half) {
	c := p.Pal()
	if h.no > 0 {
		p.Right(0, 0, 3, strconv.Itoa(h.no), c.Muted)
	}
	if h.l.kind == 0 {
		return
	}
	fg := c.TextDim
	switch h.l.kind {
	case '+':
		fg = c.Emerald
	case '-':
		fg = c.Rose
	}
	if h.l.kind != ' ' {
		p.Bold(4, 0, string(h.l.kind), fg)
	}
	at := -1
	if h.l.word != "" {
		at = strings.Index(h.l.text, h.l.word)
	}
	if at < 0 {
		p.Put(6, 0, h.l.text, fg)
		return
	}
	x := p.Put(6, 0, h.l.text[:at], fg)
	x = p.Attr(x, 0, h.l.word, fg, vt.AttrBold|vt.AttrUnderline)
	p.Put(x, 0, h.l.text[at+len(h.l.word):], fg)
}
