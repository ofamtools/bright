package opus

import (
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// cursor is a selected row plus the scroll offset that keeps it visible.
type cursor struct {
	sel int
	top int
}

func (u *cursor) at() int     { return u.sel }
func (u *cursor) set(i int)   { u.sel = max(i, 0) }
func (u *cursor) clamp(n int) { u.sel = min(max(u.sel, 0), max(n-1, 0)) }

// arrows moves with non-printing keys only, so it is safe beside a text input.
func (u *cursor) arrows(k keymap.Key, n int) bool {
	switch k.Name {
	case "up", "ctrl+p":
		u.sel--
	case "down", "ctrl+n":
		u.sel++
	case "pgup":
		u.sel -= 10
	case "pgdn":
		u.sel += 10
	default:
		return false
	}
	u.clamp(n)
	return true
}

func (u *cursor) move(k keymap.Key, n int) bool {
	switch k.Name {
	case "k":
		u.sel--
	case "j":
		u.sel++
	case "g", "home":
		u.sel = 0
	case "G", "end":
		u.sel = n - 1
	case "ctrl+u":
		u.sel -= 8
	case "ctrl+d":
		u.sel += 8
	default:
		return u.arrows(k, n)
	}
	u.clamp(n)
	return true
}

// window returns the visible range of n rows in h lines.
func (u *cursor) window(n, h int) (from, to int) {
	u.clamp(n)
	return u.windowAt(u.sel, n, h)
}

// windowAt keeps line on screen, for lists whose rows are not one line each.
func (u *cursor) windowAt(line, n, h int) (from, to int) {
	if h <= 0 {
		return 0, 0
	}
	u.top = min(u.top, line)
	u.top = max(u.top, line-h+1)
	u.top = max(min(u.top, n-h), 0)
	return u.top, min(u.top+h, n)
}

// scroll is an offset into content that has no selection.
type scroll struct {
	off int
	end int
}

func (s *scroll) move(k keymap.Key) bool {
	switch k.Name {
	case "k", "up":
		s.off--
	case "j", "down":
		s.off++
	case "pgup", "ctrl+u":
		s.off -= 8
	case "pgdn", "ctrl+d":
		s.off += 8
	case "g", "home":
		s.off = 0
	case "G", "end":
		s.off = s.end
	default:
		return false
	}
	s.off = min(max(s.off, 0), s.end)
	return true
}

func (s *scroll) reset() { s.off = 0 }

func (s *scroll) window(n, h int) (from, to int) {
	s.end = max(n-h, 0)
	s.off = min(max(s.off, 0), s.end)
	return s.off, min(s.off+max(h, 0), n)
}

// input is a text field over the shared readline buffer.
type input struct {
	buf *textedit.Buffer
}

func newInput(s string) input { return input{buf: textedit.New(s)} }

func (in input) value() string { return in.buf.String() }
func (in input) empty() bool   { return strings.TrimSpace(in.buf.String()) == "" }
func (in input) set(s string)  { in.buf.Set(s) }
func (in input) newline()      { in.buf.InsertText("\n") }

func (in input) handle(k keymap.Key) bool {
	switch k.Name {
	case "enter", "esc", "tab", "backtab", "up", "down":
		return false
	}
	return in.buf.HandleReadline(k)
}

// draw shows one line of the field, scrolled so that the caret is visible.
func (in input) draw(c canvas, x, y, w int, placeholder string, p render.Palette) {
	w = min(w, c.w()-x)
	if w <= 0 {
		return
	}
	if in.value() == "" {
		c.put(x, y, w, placeholder, p.Muted, 0)
		c.caret(x, y)
		return
	}
	runes, at := []rune(in.value()), in.buf.Cursor()
	from := 0
	for from < at && width(string(runes[from:at])) >= w {
		from++
	}
	c.caret(x+width(string(runes[from:at])), y)
	end := from
	for end < len(runes) && width(string(runes[from:end+1])) <= w {
		end++
	}
	c.put(x, y, w, string(runes[from:end]), p.Text, 0)
}

// drawArea shows the field wrapped over several lines and returns the lines used.
func (in input) drawArea(c canvas, placeholder string, p render.Palette) int {
	if in.value() == "" {
		c.put(0, 0, c.w(), placeholder, p.Muted, 0)
		c.caret(0, 0)
		return 1
	}
	lines, cx, cy := layout([]rune(in.value()), in.buf.Cursor(), c.w())
	from := max(cy-c.h()+1, 0)
	for y := from; y < min(len(lines), from+c.h()); y++ {
		c.put(0, y-from, c.w(), lines[y], p.Text, 0)
	}
	c.caret(cx, cy-from)
	return len(lines)
}

func (in input) lines(w int) int {
	lines, _, _ := layout([]rune(in.value()), 0, w)
	return len(lines)
}

// layout hard-wraps runes at w cells and locates the caret.
func layout(runes []rune, at, w int) (lines []string, cx, cy int) {
	var line strings.Builder
	x := 0
	flush := func() {
		lines = append(lines, line.String())
		line.Reset()
		x = 0
	}
	for i, r := range runes {
		rw := width(string(r))
		if r != '\n' && x+rw >= max(w, 3) {
			flush()
		}
		if i == at {
			cx, cy = x, len(lines)
		}
		if r == '\n' {
			flush()
			continue
		}
		line.WriteRune(r)
		x += rw
	}
	if at >= len(runes) {
		cx, cy = x, len(lines)
	}
	flush()
	return lines, cx, cy
}

// clock turns wall time into whole animation steps.
type clock struct {
	last time.Time
}

func (c *clock) steps(now time.Time, period time.Duration) int {
	if c.last.IsZero() || now.Before(c.last) {
		c.last = now
		return 0
	}
	n := int(now.Sub(c.last) / period)
	c.last = c.last.Add(time.Duration(n) * period)
	return min(n, 10)
}

// toast is a short confirmation that fades after some clock steps.
type toast struct {
	msg  string
	left int
}

func (t *toast) show(msg string, steps int) { t.msg, t.left = msg, steps }
func (t *toast) text() string {
	if t.left <= 0 {
		return ""
	}
	return t.msg
}

// step ages the toast and reports whether it was showing.
func (t *toast) step(n int) bool {
	was := t.left > 0
	t.left = max(t.left-n, 0)
	return was
}

func spinner(frame int) string { return string([]rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[frame%10]) }

// wrap breaks prose at spaces.
func wrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for para := range strings.SplitSeq(s, "\n") {
		line := ""
		for word := range strings.FieldsSeq(para) {
			switch {
			case line == "":
				line = word
			case width(line)+1+width(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}

// fuzzy reports whether the letters of query occur in order in s, where, and how tightly.
func fuzzy(query, s string) (hits []int, score int, ok bool) {
	q := []rune(strings.ToLower(strings.Join(strings.Fields(query), "")))
	if len(q) == 0 {
		return nil, 0, true
	}
	runes := []rune(strings.ToLower(s))
	if at := strings.Index(string(runes), string(q)); at >= 0 {
		first := len([]rune(string(runes)[:at]))
		for i := range q {
			hits = append(hits, first+i)
		}
		return hits, 100 - min(first, 50), true
	}
	for i, r := range runes {
		if len(hits) < len(q) && r == q[len(hits)] {
			if i == 0 || !unicode.IsLetter(runes[i-1]) {
				score += 3
			}
			hits = append(hits, i)
		}
	}
	return hits, score, len(hits) == len(q)
}

// marked splits s into spans with the hit positions emphasised.
func marked(s string, hits []int, fg, hi vt.Color) []span {
	var out []span
	n := 0
	for i, r := range []rune(s) {
		hit := n < len(hits) && hits[n] == i
		sp := tx(string(r), fg)
		if hit {
			sp = span{text: string(r), fg: hi, attr: bold}
			n++
		}
		if len(out) > 0 && out[len(out)-1].attr == sp.attr {
			out[len(out)-1].text += sp.text
			continue
		}
		out = append(out, sp)
	}
	return out
}

func contains(query string, fields ...string) bool {
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), strings.ToLower(strings.TrimSpace(query)))
}
