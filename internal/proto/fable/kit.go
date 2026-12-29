package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	plain     = vt.Attr(0)
	bold      = vt.AttrBold
	italic    = vt.AttrItalic
	underline = vt.AttrUnderline
)

// body is what a template implements; comp adapts it to proto.Component.
type body interface {
	hints() []proto.Hint
	handle(k keymap.Key) bool
	tick(now time.Time) bool
	draw(p pen)
}

type comp struct {
	kind  proto.Kind
	title string
	blurb string
	b     body
}

func mk(kind proto.Kind, title, blurb string, b body) proto.Component {
	return &comp{kind: kind, title: title, blurb: blurb, b: b}
}

func (c *comp) Title() string            { return c.title }
func (c *comp) Blurb() string            { return c.blurb }
func (c *comp) Kind() proto.Kind         { return c.kind }
func (c *comp) Hints() []proto.Hint      { return c.b.hints() }
func (c *comp) Handle(k keymap.Key) bool { return c.b.handle(k) }
func (c *comp) Tick(now time.Time) bool  { return c.b.tick(now) }

func (c *comp) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	c.b.draw(newPen(s, r, pal, live))
}

func hints(kv ...string) []proto.Hint {
	out := make([]proto.Hint, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, proto.Hint{Key: kv[i], Label: kv[i+1]})
	}
	return out
}

// pen draws in coordinates relative to its rect and never outside it.
type pen struct {
	s    *render.Screen
	r    render.Rect
	pal  render.Palette
	live bool
	bg   vt.Color
}

func newPen(s *render.Screen, r render.Rect, pal render.Palette, live bool) pen {
	p := pen{s: s, r: r, pal: pal, live: live, bg: pal.Bg}
	p.fill()
	return p
}

func (p pen) w() int            { return p.r.W }
func (p pen) h() int            { return p.r.H }
func (p pen) c() render.Palette { return p.pal }
func (p pen) isLive() bool      { return p.live }

// focus is the keyboard-focus colour, or a quiet stand-in when not live.
func (p pen) focus() vt.Color {
	if p.live {
		return p.pal.Focus
	}
	return p.pal.TextDim
}

func (p pen) focusBg() vt.Color {
	if p.live {
		return p.pal.FocusBg
	}
	return p.pal.SurfaceHi
}

func (p pen) sub(x, y, w, h int) pen {
	x, y = clamp(x, 0, p.r.W), clamp(y, 0, p.r.H)
	w, h = clamp(w, 0, p.r.W-x), clamp(h, 0, p.r.H-y)
	p.r = render.Rect{X: p.r.X + x, Y: p.r.Y + y, W: w, H: h}
	return p
}

func (p pen) inset(dx, dy int) pen {
	return p.sub(dx, dy, p.r.W-2*dx, p.r.H-2*dy)
}

func (p pen) on(bg vt.Color) pen {
	p.bg = bg
	return p
}

func (p pen) fill() {
	p.s.FillRect(p.r, ' ', p.pal.Text, p.bg, 0)
}

// band returns row y as a pen filled with bg.
func (p pen) band(y int, bg vt.Color) pen {
	b := p.sub(0, y, p.r.W, 1).on(bg)
	if y >= 0 && y < p.r.H {
		b.fill()
	}
	return b
}

// panel returns a filled block.
func (p pen) panel(x, y, w, h int, bg vt.Color) pen {
	b := p.sub(x, y, w, h).on(bg)
	b.fill()
	return b
}

func (p pen) put(x, y int, s string, fg vt.Color) int { return p.putA(x, y, s, fg, 0) }

// putA draws s, ending in an ellipsis if it hits the right edge, and returns the next x.
func (p pen) putA(x, y int, s string, fg vt.Color, a vt.Attr) int {
	if y < 0 || y >= p.r.H || x < 0 || x >= p.r.W {
		return x + sw(s)
	}
	return p.s.DrawTruncated(p.r.X+x, p.r.Y+y, p.r.W-x, s, fg, p.bg, a) - p.r.X
}

func (p pen) cell(x, y, w int, s string, fg vt.Color) int { return p.cellA(x, y, w, s, fg, 0) }

// cellA draws s in a fixed-width column and returns the column's end.
func (p pen) cellA(x, y, w int, s string, fg vt.Color, a vt.Attr) int {
	if w > 0 && y >= 0 && y < p.r.H && x >= 0 && x < p.r.W {
		p.s.DrawTruncated(p.r.X+x, p.r.Y+y, min(w, p.r.W-x), s, fg, p.bg, a)
	}
	return x + w
}

// right draws s flush right in [x, x+w).
func (p pen) right(x, y, w int, s string, fg vt.Color) int {
	if n := sw(s); n < w {
		p.cell(x+w-n, y, n, s, fg)
	} else {
		p.cell(x, y, w, s, fg)
	}
	return x + w
}

func (p pen) center(y int, s string, fg vt.Color, a vt.Attr) {
	p.putA(max((p.r.W-sw(s))/2, 0), y, s, fg, a)
}

func (p pen) glyphs(x, y, w int, r rune, fg vt.Color) int {
	if w > 0 {
		p.cell(x, y, w, strings.Repeat(string(r), w), fg)
	}
	return x + max(w, 0)
}

func (p pen) rule(x, y, w int, fg vt.Color) int { return p.glyphs(x, y, w, '─', fg) }

func (p pen) vrule(x, y, h int, fg vt.Color) {
	for i := range max(h, 0) {
		p.put(x, y+i, "│", fg)
	}
}

func (p pen) cursor(x, y int) {
	if p.live && x >= 0 && y >= 0 && x < p.r.W && y < p.r.H {
		p.s.SetCursor(p.r.X+x, p.r.Y+y, true)
	}
}

// mark draws s in a column and re-colours the part matching query.
func (p pen) mark(x, y, w int, s, query string, fg, hi vt.Color) int {
	p.cell(x, y, w, s, fg)
	if query == "" {
		return x + w
	}
	i := strings.Index(strings.ToLower(s), strings.ToLower(query))
	if i < 0 || i > len(s) || i+len(query) > len(s) {
		return x + w
	}
	pre, hit := sw(s[:i]), s[i:i+len(query)]
	if pre+sw(hit) < min(w, sw(s)+1) && (sw(s) <= w || pre+sw(hit) < w-1) {
		p.cellA(x+pre, y, sw(hit), hit, hi, bold|underline)
	}
	return x + w
}

// bar draws a w-wide meter filled to frac.
func (p pen) bar(x, y, w int, frac float64, fg, track vt.Color) int {
	n := clamp(int(frac*float64(w)+0.5), 0, w)
	p.glyphs(x, y, n, '━', fg)
	p.glyphs(x+n, y, w-n, '─', track)
	return x + w
}

func (p pen) state(name string) vt.Color {
	switch name {
	case "idle", "draft", "closed", "skipped", "off":
		return p.pal.Muted
	case "merged":
		return p.pal.Violet
	case "waiting", "needs_input":
		return p.pal.Amber
	case "working", "running":
		return p.pal.Cyan
	}
	return p.pal.SemanticColor(name)
}

func stateGlyph(name string) string {
	switch name {
	case "working", "running":
		return "●"
	case "needs_input", "waiting", "review":
		return "◆"
	case "blocked", "failed", "failing":
		return "✖"
	case "done", "passed", "passing", "merged", "approved", "answered":
		return "✔"
	case "queued", "open":
		return "◌"
	}
	return "○"
}

func mix(a, b vt.Color, t float64) vt.Color {
	ar, ag, ab := a.Components()
	br, bg, bb := b.Components()
	f := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return vt.RGB(f(ar, br), f(ag, bg), f(ab, bb))
}

func sw(s string) int { return runewidth.StringWidth(s) }

func clamp(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	return min(max(v, lo), hi)
}

func pad(s string, w int) string {
	if n := sw(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// fit truncates or pads s to exactly w cells.
func fit(s string, w int) string {
	if w < 1 {
		return ""
	}
	if sw(s) > w {
		s = runewidth.Truncate(s, w, "…")
	}
	return pad(s, w)
}

func fitR(s string, w int) string {
	if n := sw(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return fit(s, w)
}

// wrap breaks s into lines at most w cells wide, on spaces where it can.
func wrap(s string, w int) []string {
	if w < 1 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for sw(word) > w {
				if line != "" {
					out, line = append(out, line), ""
				}
				cut := runewidth.Truncate(word, w, "")
				if cut == "" {
					return out
				}
				out, word = append(out, cut), word[len(cut):]
			}
			switch {
			case line == "":
				line = word
			case sw(line)+1+sw(word) <= w:
				line += " " + word
			default:
				out, line = append(out, line), word
			}
		}
		out = append(out, line)
	}
	return out
}

func matches(query string, fields ...string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// step maps up/down (and j/k when vim is set) to -1/+1.
func step(k keymap.Key, vim bool) int {
	switch {
	case k.Name == "up", vim && k.Name == "k":
		return -1
	case k.Name == "down", vim && k.Name == "j":
		return 1
	}
	return 0
}

func isKey(k keymap.Key, names ...string) bool {
	for _, n := range names {
		if k.Name == n {
			return true
		}
	}
	return false
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + one + "s"
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func ago(mins int) string {
	switch {
	case mins < 1:
		return "now"
	case mins < 60:
		return itoa(mins) + "m"
	case mins < 60*24:
		return itoa(mins/60) + "h"
	}
	return itoa(mins/(60*24)) + "d"
}

func clock(secs int) string {
	two := func(n int) string {
		if n < 10 {
			return "0" + itoa(n)
		}
		return itoa(n)
	}
	if secs >= 3600 {
		return itoa(secs/3600) + ":" + two(secs/60%60) + ":" + two(secs%60)
	}
	return itoa(secs/60) + ":" + two(secs%60)
}

func tokens(n int) string {
	if n >= 1000 {
		return itoa(n/1000) + "." + itoa(n%1000/100) + "k"
	}
	return itoa(n)
}

// sel is a list cursor with a scroll offset.
type sel struct {
	i   int
	top int
}

func (s *sel) at() int { return s.i }

func (s *sel) move(d, n int) bool {
	old := s.i
	s.i = clamp(s.i+d, 0, n-1)
	return s.i != old
}

func (s *sel) set(i, n int) { s.i = clamp(i, 0, n-1) }

// window keeps the cursor visible in h rows and returns the visible range.
func (s *sel) window(n, h int) (int, int) {
	s.i = clamp(s.i, 0, n-1)
	if h < 1 {
		return 0, 0
	}
	if s.i < s.top {
		s.top = s.i
	}
	if s.i >= s.top+h {
		s.top = s.i - h + 1
	}
	s.top = clamp(s.top, 0, max(n-h, 0))
	return s.top, min(s.top+h, n)
}

// beat turns wall-clock ticks into animation frames.
type beat struct {
	last time.Time
	on   bool
	n    int
}

func (b *beat) step(now time.Time, every time.Duration) bool {
	if !b.on {
		b.on, b.last = true, now
		return false
	}
	if now.Sub(b.last) < every {
		return false
	}
	b.last = now
	b.n++
	return true
}

func (b *beat) frame() int { return b.n }

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinner(frame int) string { return spinFrames[((frame%10)+10)%10] }
