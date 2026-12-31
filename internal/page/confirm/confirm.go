// Package confirm is the confirmation dialog for destructive actions, with Cancel focused
// by default so an accidental Enter stays safe.
package confirm

import (
	"time"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	oconfirm "ofam.dev/o-tui/confirm"
)

// Options configures a new confirmation Dialog.
type Options = oconfirm.Options

// Accepted is the Result emitted when the user confirms the destructive action.
type Accepted = oconfirm.Accepted

// Cancelled is the Result emitted when the user cancels the confirmation dialog.
type Cancelled = oconfirm.Cancelled

// Dialog holds the private state of an open confirmation dialog.
type Dialog struct {
	core *oconfirm.Dialog
}

// New creates a confirmation Dialog with Cancel selected by default unless
// DefaultConfirm is set on a non-destructive confirmation.
func New(o Options) *Dialog {
	return &Dialog{core: oconfirm.New(o)}
}

// Spec describes a confirmation dialog for the dialog stack.
func Spec(o Options) page.Spec {
	defs := oconfirm.DefaultKeys()
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		keys[i] = page.Key{Name: k.Key, Mode: k.Mode, Intent: page.Command{Name: k.Command}}
	}
	return page.Spec{
		New:  func() page.Page { return New(o) },
		Keys: keys,
	}
}

func (d *Dialog) Pressed(key string, now time.Time) { d.core.Pressed(key, now) }
func (d *Dialog) Shown(now time.Time)               { d.core.Shown(now) }
func (d *Dialog) Placed() bool                      { return d.core.Placed() }
func (d *Dialog) Accent(pal render.Palette) vt.Color {
	return d.core.Accent(pal)
}
func (d *Dialog) Choice() int       { return d.core.Choice() }
func (d *Dialog) SetChoice(idx int) { d.core.SetChoice(idx) }
func (d *Dialog) Toggle()           { d.core.Toggle() }
func (d *Dialog) Confirming() bool  { return d.core.Confirming() }
func (d *Dialog) Height(w int) int  { return d.core.Height(w) }

// Facts has the text under the cursor when it is long: then every motion scrolls it, and tab, h
// and l go between the buttons. A short one has the buttons there.
func (d *Dialog) Facts(_ page.Snapshot) page.Facts {
	c := d.core.Cursor()
	return page.Facts{
		Cursor: page.Cursor{At: c.At, Size: c.Size, RowHeight: c.RowHeight, Chrome: c.Chrome},
	}
}

func (d *Dialog) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		d.core.Place(in.W, in.H)
	case page.Select:
		d.core.Select(in.Index)
	case page.Click:
		d.core.Click(in.Kind, in.Index)
	case page.Column:
		d.core.StepChoice(in.Step)
	case page.Command:
		switch ev := d.core.Command(in.Name).(type) {
		case oconfirm.Accepted:
			return []page.Effect{page.Close{}, page.Result{Value: Accepted{}}}
		case oconfirm.Cancelled:
			return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
		case oconfirm.Status:
			return []page.Effect{page.Status{Text: ev.Text}}
		}
	}
	return nil
}

func (d *Dialog) Draw(c page.Canvas, _ page.Snapshot) {
	if c.Screen == nil {
		return
	}
	d.core.Draw(c.Screen.Core(), c.Area, c.Palette)
}
