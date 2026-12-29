package kit

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// Cursor is a list position with a scroll offset.
type Cursor struct{ at, top int }

// At returns the position in a list of n rows, clamped to it.
func (c *Cursor) At(n int) int {
	c.at = Clamp(c.at, 0, n-1)
	return c.at
}

func (c *Cursor) Set(i int) { c.at = max(i, 0) }

// Key moves on the usual motions and reports whether k was one.
func (c *Cursor) Key(k keymap.Key, n int) bool {
	switch k.Name {
	case "up", "k":
		c.at--
	case "down", "j":
		c.at++
	case "pgup":
		c.at -= 8
	case "pgdn":
		c.at += 8
	case "home", "g":
		c.at = 0
	case "end", "G":
		c.at = n - 1
	default:
		return false
	}
	c.At(n)
	return true
}

// Window returns the visible range of n rows in h lines, keeping the cursor a
// few rows from the edges (1 in short views, 3 from 12 lines on).
func (c *Cursor) Window(n, h int) (int, int) {
	c.At(n)
	if h < 1 {
		return 0, 0
	}
	margin := 1
	if h >= 12 {
		margin = 3
	}
	margin = min(margin, (h-1)/2)
	c.top = min(c.top, c.at-margin)
	c.top = max(c.top, c.at-h+margin+1)
	c.top = Clamp(c.top, 0, n-h)
	return c.top, min(c.top+h, n)
}

// Input is a one-line text field with readline editing.
type Input struct{ buf *textedit.Buffer }

func NewInput(s string) Input { return Input{textedit.New(s)} }

func (in Input) Text() string    { return in.buf.String() }
func (in Input) Set(s string)    { in.buf.Set(s) }
func (in Input) Clear()          { in.buf.Clear() }
func (in Input) Empty() bool     { return in.buf.Len() == 0 }
func (in Input) full(n int) bool { return in.buf.Len() >= n }

// Key edits the field and reports whether k was an editing key.
func (in Input) Key(k keymap.Key) bool {
	if k.Rune != 0 && in.full(48) {
		return true
	}
	return in.buf.HandleReadline(k)
}

// Draw shows the end of the text that fits, with the cursor when active.
func (in Input) Draw(p Pen, x, y, w int, active bool, placeholder string) {
	runes := []rune(in.buf.String())
	if len(runes) == 0 {
		p.Cell(x, y, w, placeholder, p.Pal().Muted)
		if active {
			p.Cursor(x, y)
		}
		return
	}
	cur := min(in.buf.Cursor(), len(runes))
	from := 0
	for Width(string(runes[from:cur])) >= w && from < cur {
		from++
	}
	p.Cell(x, y, w, string(runes[from:]), p.Pal().Text)
	if active {
		p.Cursor(x+Width(string(runes[from:cur])), y)
	}
}

// Beat turns wall-clock ticks into steps.
type Beat struct{ last time.Time }

// Step reports whether every has passed since the last step.
func (b *Beat) Step(now time.Time, every time.Duration) bool {
	if b.last.IsZero() {
		b.last = now
		return false
	}
	if now.Sub(b.last) < every {
		return false
	}
	b.last = now
	return true
}

var spinFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// Spinner is frame n of the braille spinner.
func Spinner(n int) string { return string(spinFrames[n%len(spinFrames)]) }

const (
	toastNone = iota
	toastOK
	toastWarn
	toastFail
)

// Toast is the status-line message: successes fade, failures stay until dismissed.
type Toast struct {
	kind, ttl int
	text      string
	beat      Beat
}

func (t *Toast) OK(s string)   { t.kind, t.text, t.ttl = toastOK, s, 40 }
func (t *Toast) Warn(s string) { t.kind, t.text, t.ttl = toastWarn, s, 40 }
func (t *Toast) Fail(s string) { t.kind, t.text, t.ttl = toastFail, s, 0 }
func (t *Toast) Clear()        { t.kind = toastNone }
func (t *Toast) Shown() bool   { return t.kind != toastNone }

// Tick fades a passing message and reports whether it went away.
func (t *Toast) Tick(now time.Time) bool {
	if t.kind == toastNone || t.kind == toastFail || !t.beat.Step(now, 100*time.Millisecond) {
		return false
	}
	if t.ttl--; t.ttl > 0 {
		return false
	}
	t.kind = toastNone
	return true
}

// Draw leads the message with a symbol, so its kind survives without colour.
func (t *Toast) Draw(p Pen, x, y, w int) {
	switch t.kind {
	case toastOK:
		p.Cell(x, y, w, "✓ "+t.text, p.Pal().Emerald)
	case toastWarn:
		p.Cell(x, y, w, "! "+t.text, p.Pal().Amber)
	case toastFail:
		p.Cell(x, y, w, "✗ "+t.text, p.Pal().Rose)
	}
}

// Word is a status as the skill wants it: a word, coloured only when it needs
// the reader. What is fine stays quiet.
func Word(p Pen, state string) (string, vt.Color) {
	c := p.Pal()
	switch state {
	case "failed":
		return "FAIL", c.Rose
	case "blocked":
		return "BLOCKED", c.Rose
	case "waiting":
		return "WAITING", c.Amber
	case "running", "working":
		return state, c.Cyan
	case "review":
		return state, c.Amber
	}
	return state, c.TextDim
}
