// Package confirm is the confirmation dialog for destructive actions, with Cancel focused
// by default so an accidental Enter stays safe.
package confirm

import (
	"fmt"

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
	OnConfirm    func()
}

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
	onConfirm    func()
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
		onConfirm:    o.OnConfirm,
	}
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

func (d *Dialog) Accept() {
	if d.onConfirm != nil {
		d.onConfirm()
	}
}

func (d *Dialog) Draw(screen *render.Screen, box render.Rect, pal render.Palette) {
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
	for i := 0; i < len(bodyLines) && i < maxBodyH; i++ {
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
	confirmLabel := fmt.Sprintf("  %s (y)  ", d.confirmLabel)
	bx := x
	if d.selected == 0 {
		bx = screen.DrawBadge(bx, btnY, x+iw, "▸"+cancelLabel, pal.Bg, pal.Focus, true) + 3
		screen.DrawBadge(bx, btnY, x+iw, confirmLabel, pal.TextDim, pal.SurfaceHi, false)
	} else {
		bx = screen.DrawBadge(bx, btnY, x+iw, cancelLabel, pal.TextDim, pal.SurfaceHi, false) + 3
		screen.DrawBadge(bx, btnY, x+iw, "▸"+confirmLabel, pal.Bg, d.Accent(pal), true)
	}

	screen.DrawTruncated(x, footerY, iw, "y confirm · n/esc cancel · h/l, j/k or tab switch · enter select", pal.Muted, pal.Surface, 0)
}
