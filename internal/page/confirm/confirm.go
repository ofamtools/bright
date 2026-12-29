// Package confirm is the confirmation dialog for destructive actions, with Cancel focused
// by default so an accidental Enter stays safe.
package confirm

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Options configures a new confirmation Dialog.
type Options struct {
	Title          string
	Badge          string
	TargetLabel    string
	TargetMeta     string
	TargetIcon     string
	TargetColor    string
	Body           string
	ConfirmLabel   string
	CancelLabel    string
	HardDanger     bool
	DefaultConfirm bool // focus Confirm initially for non-destructive confirmations
	// Settle is how long a yes is ignored after the dialog was first drawn and after each key,
	// so that a key meant for something else, or a held one, never says yes. 0 takes it at once.
	Settle time.Duration
	// ByChoice has no key for yes: the button has to be chosen first.
	ByChoice bool
}

// Accepted is the Result emitted when the user confirms the destructive action.
type Accepted struct{}

// Cancelled is the Result emitted when the user cancels the confirmation dialog.
type Cancelled struct{}

// Dialog holds the private state of an open confirmation dialog.
type Dialog struct {
	title        string
	badge        string
	targetLabel  string
	targetMeta   string
	targetIcon   string
	targetColor  string
	body         string
	confirmLabel string
	cancelLabel  string
	hardDanger   bool
	selected     int // 0 = Cancel (safe default), 1 = Confirm
	settle       time.Duration
	byChoice     bool
	quietSince   time.Time // the first drawing or the last key
	lastKey      string
	early        bool // the key at hand came too soon to be a yes

	w, h  int
	lines []string // the text, wrapped for w
	top   int      // the first line that shows
	seen  int      // the lines from the start that were on the screen
	drawn bool
}

// New creates a confirmation Dialog with Cancel selected by default unless
// DefaultConfirm is set on a non-destructive confirmation.
func New(o Options) *Dialog {
	sel := 0
	if o.DefaultConfirm && !o.HardDanger {
		sel = 1
	}
	return &Dialog{
		title:        o.Title,
		badge:        o.Badge,
		targetLabel:  o.TargetLabel,
		targetMeta:   o.TargetMeta,
		targetIcon:   o.TargetIcon,
		targetColor:  o.TargetColor,
		body:         o.Body,
		confirmLabel: o.ConfirmLabel,
		cancelLabel:  o.CancelLabel,
		hardDanger:   o.HardDanger,
		selected:     sel,
		settle:       o.Settle,
		byChoice:     o.ByChoice,
	}
}

// Spec describes a confirmation dialog for the dialog stack.
func Spec(o Options) page.Spec {
	return page.Spec{
		New: func() page.Page { return New(o) },
		Keys: []page.Key{
			{Name: "y", Mode: "normal", Intent: page.Command{Name: "confirm"}},
			{Name: "Y", Mode: "normal", Intent: page.Command{Name: "confirm"}},
			{Name: "n", Mode: "normal", Intent: page.Command{Name: "cancel"}},
			{Name: "N", Mode: "normal", Intent: page.Command{Name: "cancel"}},
			{Name: "esc", Mode: "normal", Intent: page.Command{Name: "cancel"}},
			{Name: "q", Mode: "normal", Intent: page.Command{Name: "cancel"}},
			{Name: "enter", Mode: "normal", Intent: page.Command{Name: "submit"}},
			{Name: "space", Mode: "normal", Intent: page.Command{Name: "submit"}},
			{Name: "tab", Mode: "normal", Intent: page.Command{Name: "toggle"}},
			{Name: "backtab", Mode: "normal", Intent: page.Command{Name: "toggle"}},
		},
	}
}

// Pressed is told about every key before the dialog gets it. The same key again needs twice the
// time: with a slow keyboard setting, a held key repeats only after more than a second.
func (d *Dialog) Pressed(key string, now time.Time) {
	wait := d.settle
	if key == d.lastKey {
		wait *= 2
	}
	d.early = d.settle > 0 && (d.quietSince.IsZero() || now.Sub(d.quietSince) < wait)
	d.quietSince, d.lastKey = now, key
}

// Shown is told when the dialog is on the screen. Only the first time counts.
func (d *Dialog) Shown(now time.Time) {
	if d.quietSince.IsZero() {
		d.quietSince = now
	}
}

func (d *Dialog) accept() []page.Effect {
	if d.unread() {
		if d.room() < 1 {
			return []page.Effect{page.Status{Text: "Make the window larger first: this question does not fit in it"}}
		}
		where := "j scrolls to the end, then answer"
		if d.top > d.seen { // the end shows, but not what comes before it
			where = "k goes back to what you did not see"
		}
		return []page.Effect{page.Status{Text: "You did not see all of it yet. " + where}}
	}
	if d.early {
		return []page.Effect{page.Status{Text: "Too soon to count: read it, wait a moment, answer again"}}
	}
	return []page.Effect{page.Close{}, page.Result{Value: Accepted{}}}
}

// Placed reports whether the dialog knows how much room it has.
func (d *Dialog) Placed() bool { return d.w > 0 }

// place wraps the text again for another width. Lines that were seen are other ones then.
func (d *Dialog) place(w, h int) {
	if w != d.w {
		read := d.drawn && d.seen >= len(d.lines)
		d.lines, d.seen = d.text(w), 0
		if read {
			d.seen = len(d.lines)
		}
	}
	d.w, d.h = w, h
	d.scroll(d.top)
}

// text is all that the dialog has to say. What the lines above it have to cut is in it too.
func (d *Dialog) text(w int) []string {
	iw := w - 4
	var cut []string
	for _, line := range []struct {
		text string
		room int
	}{{d.title, iw - render.StringWidth(d.badge) - 6}, {d.targetLabel, iw - 4}, {d.targetMeta, iw - 4}} {
		if render.StringWidth(line.text) > max(line.room, 8) {
			cut = append(cut, line.text)
		}
	}
	body := strings.Join(append(cut, d.body), "\n")
	if body == "" {
		return nil
	}
	var out []string
	for para := range strings.SplitSeq(body, "\n") {
		lines, _, _ := render.WrapCells(para, 0, iw)
		for i := range lines[1:] { // the space between two words does not start a line
			lines[i+1] = strings.TrimPrefix(lines[i+1], " ")
		}
		out = append(out, lines...)
	}
	return out
}

func (d *Dialog) room() int {
	if !d.low() {
		return d.h - frameLines
	}
	if d.targetMeta == "" {
		return d.h - lowFrameLines
	}
	return d.h - lowFrameLines - 1
}

// low reports whether the window is so low that the empty lines have to make room for the text.
func (d *Dialog) low() bool { return d.h-frameLines < min(4, len(d.lines)) }

// long reports whether the text needs scrolling.
func (d *Dialog) long() bool { return d.Placed() && len(d.lines) > max(0, d.room()) }

// rows is how many lines of the text show. A long one leaves a line to say so.
func (d *Dialog) rows() int {
	if d.long() {
		return max(1, d.room()-1)
	}
	return len(d.lines)
}

func (d *Dialog) scroll(top int) { d.top = max(0, min(top, len(d.lines)-d.rows())) }

// unread reports whether a part of the text was never on the screen.
func (d *Dialog) unread() bool {
	if !d.drawn {
		return d.long()
	}
	return d.seen < len(d.lines)
}

// Accent is the colour of the dialog's border, badge and focused confirm button.
func (d *Dialog) Accent(pal render.Palette) vt.Color {
	if d.hardDanger {
		return pal.Rose
	}
	return pal.Amber
}

func (d *Dialog) Choice() int       { return d.selected }
func (d *Dialog) SetChoice(idx int) { d.selected = max(0, min(idx, 1)) }
func (d *Dialog) Toggle()           { d.selected = (d.selected + 1) % 2 }
func (d *Dialog) Confirming() bool  { return d.selected == 1 }

// Facts has the text under the cursor when it is long: then every motion scrolls it, and tab, h
// and l go between the buttons. A short one has the buttons there.
func (d *Dialog) Facts(_ page.Snapshot) page.Facts {
	if d.long() {
		return page.Facts{Cursor: page.Cursor{At: d.top, Size: len(d.lines) - d.rows() + 1, RowHeight: 1, Chrome: d.h - d.rows()}}
	}
	return page.Facts{
		Cursor: page.Cursor{At: d.selected, Size: 2, RowHeight: 1},
	}
}

func (d *Dialog) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		d.place(in.W, in.H)
	case page.Select:
		if d.long() {
			d.scroll(in.Index)
			return nil
		}
		d.SetChoice(in.Index)
	case page.Click:
		if in.Kind == "choice" {
			d.SetChoice(in.Index)
		}
	case page.Column:
		d.SetChoice(d.selected + in.Step)
	case page.Command:
		switch in.Name {
		case "confirm":
			if d.byChoice {
				return []page.Effect{page.Status{Text: "This needs more than y: tab chooses " + d.confirmLabel + ", enter does it"}}
			}
			return d.accept()
		case "cancel":
			return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
		case "submit":
			if d.Confirming() {
				return d.accept()
			}
			return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
		case "toggle":
			d.Toggle()
		}
	}
	return nil
}

// frameLines is what the dialog needs around its text.
const frameLines = 12

// lowFrameLines is that without empty lines and without the line below the name.
const lowFrameLines = 6

// Height is how many lines a box of this width needs to show the whole text.
func (d *Dialog) Height(w int) int { return len(d.text(w)) + frameLines }

func (d *Dialog) Draw(c page.Canvas, _ page.Snapshot) {
	screen := c.Screen
	box := c.Area
	pal := c.Palette
	screen.DrawBox(box, d.Accent(pal), pal.Surface, true)

	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2
	d.place(box.W, box.H)
	low, strip := d.low(), 2
	if low && d.targetMeta == "" {
		strip = 1
	}
	space := func() { // an empty line, where there is room for one
		if !low {
			y++
		}
	}

	tx := screen.DrawBadge(x, y, x+iw, d.badge, pal.Bg, d.Accent(pal), true) + 2
	screen.DrawTruncated(tx, y, max(x+iw-tx, 8), d.title, pal.Text, pal.Surface, vt.AttrBold)
	y++
	space()

	// Target record strip
	screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: strip}, ' ', pal.Text, pal.Bg, 0)
	tCol := pal.SemanticColor(d.targetColor)
	screen.DrawText(x+1, y, 2, d.targetIcon, tCol, pal.Bg, vt.AttrBold)
	screen.DrawTruncated(x+3, y, max(iw-4, 8), d.targetLabel, pal.Text, pal.Bg, vt.AttrBold)
	if d.targetMeta != "" {
		screen.DrawTruncated(x+3, y+1, max(iw-4, 8), d.targetMeta, pal.Muted, pal.Bg, 0)
	}
	y += strip
	space()

	d.drawn = true
	if d.room() >= 1 || len(d.lines) == 0 {
		if end := d.top + d.rows(); d.top <= d.seen {
			d.seen = max(d.seen, end)
		}
	}
	for _, line := range d.lines[d.top : d.top+d.rows()] {
		screen.DrawText(x, y, iw, line, pal.TextDim, pal.Surface, 0)
		y++
	}
	if d.long() {
		more := "↑ k scrolls back"
		if left := len(d.lines) - d.top - d.rows(); left > 0 {
			more = fmt.Sprintf("↓ %d more lines · j scrolls", left)
		} else if d.unread() {
			more = "↑ k goes back to what you did not see"
		}
		screen.DrawTruncated(x, y, iw, more, d.Accent(pal), pal.Surface, vt.AttrBold)
		y++
	}
	space()

	// Action buttons (Cancel selected by default; Confirm highlighted unmistakably when focused)
	if y < footerY-1 && !low {
		screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y += 2
	}
	btnY := min(y, footerY-2)
	if low {
		btnY = footerY - 1
	}
	cancelLabel := fmt.Sprintf("  %s (n)  ", d.cancelLabel)
	confirmLabel, help := fmt.Sprintf("  %s (y)  ", d.confirmLabel), "y confirm · n/esc cancel · h/l, j/k or tab switch · enter select"
	if d.byChoice {
		confirmLabel, help = "  "+d.confirmLabel+"  ", "tab chooses, enter does it · n/esc cancel"
	}
	if d.long() {
		help = "j/k scroll · tab choose · n/esc cancel · " + map[bool]string{true: "a yes counts after the end", false: "you saw all of it"}[d.unread()]
	}
	cancelX := x
	var cancelEnd, confirmX, confirmEnd int
	if d.selected == 0 {
		cancelEnd = screen.DrawBadge(cancelX, btnY, x+iw, "▸"+cancelLabel, pal.Bg, pal.Focus, true)
		confirmX = cancelEnd + 3
		confirmEnd = screen.DrawBadge(confirmX, btnY, x+iw, confirmLabel, pal.TextDim, pal.SurfaceHi, false)
	} else {
		cancelEnd = screen.DrawBadge(cancelX, btnY, x+iw, cancelLabel, pal.TextDim, pal.SurfaceHi, false)
		confirmX = cancelEnd + 3
		confirmEnd = screen.DrawBadge(confirmX, btnY, x+iw, "▸"+confirmLabel, pal.Bg, d.Accent(pal), true)
	}
	if cancelEnd > cancelX {
		screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: cancelX, Y: btnY, W: cancelEnd - cancelX, H: 1},
			Scope: "modal",
			Kind:  "choice",
			ID:    "cancel",
			Index: 0,
		})
	}
	if confirmEnd > confirmX {
		screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: confirmX, Y: btnY, W: confirmEnd - confirmX, H: 1},
			Scope: "modal",
			Kind:  "choice",
			ID:    "confirm",
			Index: 1,
		})
	}

	screen.DrawTruncated(x, footerY, iw, help, pal.Muted, pal.Surface, 0)
}
