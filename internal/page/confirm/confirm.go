// Package confirm is the confirmation dialog for destructive actions, with Cancel focused
// by default so an accidental Enter stays safe.
package confirm

import (
	"fmt"
	"time"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// Options configures a new confirmation Dialog.
type Options struct {
	Title        string
	Badge        string
	TargetLabel  string
	TargetMeta   string
	TargetIcon   string
	TargetColor  string
	Body         string
	ConfirmLabel string
	CancelLabel  string
	HardDanger   bool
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
}

// New creates a confirmation Dialog with Cancel selected by default.
func New(o Options) *Dialog {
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
		selected:     0,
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
	if d.early {
		return []page.Effect{page.Status{Text: "Too soon to count: read it, wait a moment, answer again"}}
	}
	return []page.Effect{page.Close{}, page.Result{Value: Accepted{}}}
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

func (d *Dialog) Facts(_ page.Snapshot) page.Facts {
	return page.Facts{
		Cursor: page.Cursor{At: d.selected, Size: 2, RowHeight: 1},
	}
}

func (d *Dialog) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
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

// Height is how many lines a box of this width needs to show the whole text.
func (d *Dialog) Height(w int) int { return len(render.Wrap(d.body, w-4)) + frameLines }

func (d *Dialog) Draw(c page.Canvas, _ page.Snapshot) {
	screen := c.Screen
	box := c.Area
	pal := c.Palette
	screen.DrawBox(box, d.Accent(pal), pal.Surface, true)

	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	tx := screen.DrawBadge(x, y, x+iw, d.badge, pal.Bg, d.Accent(pal), true) + 2
	screen.DrawTruncated(tx, y, max(x+iw-tx, 8), d.title, pal.Text, pal.Surface, vt.AttrBold)
	y += 2

	// Target record strip
	screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 2}, ' ', pal.Text, pal.Bg, 0)
	tCol := pal.SemanticColor(d.targetColor)
	screen.DrawText(x+1, y, 2, d.targetIcon, tCol, pal.Bg, vt.AttrBold)
	screen.DrawTruncated(x+3, y, max(iw-4, 8), d.targetLabel, pal.Text, pal.Bg, vt.AttrBold)
	if d.targetMeta != "" {
		screen.DrawTruncated(x+3, y+1, max(iw-4, 8), d.targetMeta, pal.Muted, pal.Bg, 0)
	}
	y += 3

	// Wrapped explanation
	bodyLines := render.Wrap(d.body, iw)
	maxBodyH := max(1, footerY-y-4)
	if len(bodyLines) > maxBodyH {
		bodyLines = append(bodyLines[:maxBodyH-1:maxBodyH-1], "… there is more: make the window larger to read it")
	}
	for i := range bodyLines {
		screen.DrawText(x, y, iw, bodyLines[i], pal.TextDim, pal.Surface, 0)
		y++
	}
	y++

	// Action buttons (Cancel selected by default; Confirm highlighted unmistakably when focused)
	if y < footerY-1 {
		screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y += 2
	}
	btnY := min(y, footerY-2)
	cancelLabel := fmt.Sprintf("  %s (n)  ", d.cancelLabel)
	confirmLabel, help := fmt.Sprintf("  %s (y)  ", d.confirmLabel), "y confirm · n/esc cancel · h/l, j/k or tab switch · enter select"
	if d.byChoice {
		confirmLabel, help = "  "+d.confirmLabel+"  ", "tab chooses, enter does it · n/esc cancel"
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
