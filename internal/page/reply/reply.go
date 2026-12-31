// Package reply is the text box that slides out below a thread. It is not a page: the shell
// shows it as the page.Inset of the page that lists the thread. The time is always an argument, so nothing here needs a clock.
package reply

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

const (
	slideTime   = 130 * time.Millisecond
	typingPause = 500 * time.Millisecond
	minText     = 3
	maxText     = 10
	frame       = 4 // two borders, the header and the hint
	minHeight   = 3 // one line of text between borders
)

// Target is the thread that gets the reply. Place is where it was opened, and Host the
// record whose list it is in there, if any.
type Target struct {
	Thread, Host domain.Ref
	Place        string
}

// Box is closed, or open below one thread. While it closes it is still open, but no
// longer editing.
type Box struct {
	target         Target
	drafts         map[domain.Ref]string
	text           *textedit.Buffer
	open, editing  bool
	slides         bool
	shown          float64 // how much of the box is out, from 0 to 1
	moved          time.Time
	stray          time.Time // the last key after a Drop that was still meant for the box
	wrapW          int
	visualLinesOff bool
}

func New() *Box { return &Box{drafts: map[domain.Ref]string{}, text: textedit.New("")} }

// Open starts a reply, with the thread's draft if there is one. Without slides, the box
// opens and closes at once.
func (b *Box) Open(t Target, now time.Time, slides bool) {
	if b.editing {
		b.keep()
	}
	if !b.open || b.target != t {
		b.shown = 0
	}
	b.target, b.slides, b.moved = t, slides, now
	b.open, b.editing = true, true
	b.text = textedit.New(b.drafts[t.Thread])
	b.syncWrap()
	if !slides {
		b.shown = 1
	}
}

// Close slides the box back in and keeps its text as the thread's draft.
func (b *Box) Close(now time.Time) {
	b.keep()
	b.editing, b.moved = false, now
	if !b.slides {
		b.open = false
	}
}

// Drop closes the box at once, for a thread that went away.
func (b *Box) Drop(now time.Time) {
	if b.editing {
		b.stray = now
	}
	b.slides = false
	b.Close(now)
}

// Stray is true for a key typed after a Drop took the box away, until a pause in the
// typing. Such a key is text, not a command.
func (b *Box) Stray(now time.Time) bool {
	if b.editing || now.Sub(b.stray) >= typingPause {
		return false
	}
	b.stray = now
	return true
}

func (b *Box) keep() {
	if !b.editing {
		return
	}
	if text := b.text.String(); strings.TrimSpace(text) != "" {
		b.drafts[b.target.Thread] = text
	} else {
		delete(b.drafts, b.target.Thread)
	}
}

// Tick moves the slide on. It is false when nothing moved.
func (b *Box) Tick(now time.Time) bool {
	goal := 0.0
	if b.editing {
		goal = 1
	}
	if !b.open || b.shown == goal {
		return false
	}
	step := float64(now.Sub(b.moved)) / float64(slideTime)
	b.moved = now
	if b.editing {
		b.shown = min(1, b.shown+step)
	} else {
		b.shown = max(0, b.shown-step)
		b.open = b.shown > 0
	}
	return true
}

// Target is false when no box is open.
func (b *Box) Target() (Target, bool) { return b.target, b.open }

// Retarget moves an open (typically closing) box to a replacement record ref, such as the
// newly submitted turn on a pane card.
func (b *Box) Retarget(thread domain.Ref) {
	if !b.open || thread.IsZero() {
		return
	}
	b.target.Thread = thread
}

// Under is true while the box is open below this thread.
func (b *Box) Under(thread domain.Ref) bool { return b.open && b.target.Thread == thread }

// Editing is true while the box takes the typed text.
func (b *Box) Editing() bool { return b.editing }

// Clear forgets the text, and the draft that a box closed before it was sent has kept.
func (b *Box) Clear() {
	b.text.Clear()
	delete(b.drafts, b.target.Thread)
}

func (b *Box) Text() string                          { return b.text.String() }
func (b *Box) Type(r rune)                           { b.text.TypeRune(r) }
func (b *Box) Insert(s string)                       { b.text.InsertText(s) }
func (b *Box) ReplaceBeforeCaret(back int, s string) { b.text.ReplaceBeforeCaret(back, s) }
func (b *Box) Edit(op string)                        { b.text.ApplyReadline(op) }
func (b *Box) Caret() (at, textLen int)              { return b.text.Cursor(), b.text.Len() }

// SetVisualLines enables or disables visual-line scoping for Readline line operations.
func (b *Box) SetVisualLines(enabled bool) {
	b.visualLinesOff = !enabled
	b.syncWrap()
}

func (b *Box) syncWrap() {
	b.text.SetWrapWidth(b.wrapW)
	b.text.SetWrapMode(textedit.WrapCells)
	b.text.SetVisualLines(!b.visualLinesOff)
}

func (b *Box) wrap(w int) ([]string, int, int) {
	b.wrapW = textWidth(w)
	b.syncWrap()
	return render.WrapCells(b.text.String(), b.text.Cursor(), b.wrapW)
}

func textWidth(w int) int { return max(4, w-4) }

// FullHeight is the height once the box is out, and 0 when it is closed. The box grows with
// its text, but stays within room.
func (b *Box) FullHeight(w, room int) int {
	if !b.open {
		return 0
	}
	lines, _, _ := b.wrap(w)
	return max(minHeight, min(room, frame+max(minText, min(maxText, len(lines)))))
}

// Height is the height now, during the slide.
func (b *Box) Height(w, room int) int {
	full := b.FullHeight(w, room)
	if full == 0 {
		return 0
	}
	return max(1, int(float64(full)*b.shown+0.5))
}

// Draw fills c.Area, however low it is. to names who gets the reply; fresh marks a pane
// that does not exist yet.
func (b *Box) Draw(c page.Canvas, to string, fresh bool) {
	r, pal, s := c.Area, c.Palette, c.Screen
	border, badge := pal.Border, pal.Muted
	if b.editing && c.Live {
		border, badge = pal.Focus, pal.Focus
	}
	if r.H < 2 {
		s.DrawHLine(r.X, r.Y, r.W, border, pal.Surface)
		return
	}
	s.DrawBox(r, border, pal.Surface, true)
	x, w, y := r.X+2, textWidth(r.W), r.Y+1
	right := x + w
	lines, row, col := b.wrap(r.W)

	rows := r.H - 2
	if rows >= 2 {
		rows--
		hx := s.DrawBadge(x, y, right, "REPLY", pal.Bg, badge, true) + 1
		toFG := pal.Cyan
		if fresh {
			toFG = pal.Amber
		}
		hx = s.DrawText(hx, y, max(0, right-hx), "to ", pal.Muted, pal.Surface, 0)
		s.DrawTruncated(hx, y, max(0, right-hx-14), "▸ "+to, toFG, pal.Surface, vt.AttrBold)
		y++
	}
	if rows >= 2 {
		rows--
		hint := page.JoinHints(
			page.Hint("send", "enter"),
			page.Hint("newline", "alt+enter"),
			page.Hint("close", "esc"),
		)
		s.DrawTruncated(x, r.Y+r.H-2, w, hint, pal.Muted, pal.Surface, 0)
	}
	if rows < 1 {
		return
	}
	top := max(0, row-rows+1)
	if b.text.Len() == 0 {
		s.DrawTruncated(x, y, w, "Write a reply…", pal.Muted, pal.Surface, vt.AttrItalic)
	}
	for i := 0; i < rows && top+i < len(lines); i++ {
		s.DrawText(x, y+i, w, lines[top+i], pal.Text, pal.Surface, 0)
	}
	if b.shown == 1 {
		s.DrawScrollBadge(right-1, r.Y+1, top, min(rows, len(lines)-top), len(lines), pal, pal.Surface)
	}
	if b.editing && c.Live {
		s.SetCursor(x+min(col, w-1), y+row-top, true)
	}
}
