package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type durableErr struct {
	id   string
	ts   string
	op   string
	msg  string
	done bool
}

type hyperOverlay struct {
	mode      int // 0=backdrop, 1=destructive confirm, 2=durable error drawer
	choice    int // 0=Cancel (safe default), 1=Terminate
	errSel    int
	errors    []durableErr
	statusMsg string
}

func newHyperOverlay() proto.Component {
	return &hyperOverlay{
		mode:   1,
		choice: 0,
		errors: []durableErr{
			{id: "err-12", ts: "04:08:09", op: "pane.snapshot", msg: "Timeout reading PTY p-19 after 2000ms (retriable)"},
			{id: "err-11", ts: "04:07:42", op: "pipeline.push", msg: "Rejected duplicate write op-003 while op-002 in flight"},
			{id: "err-10", ts: "04:06:18", op: "doc.sync", msg: "Escaped OSC title sequence stripped from untrusted log"},
		},
		statusMsg: "Focus returns to pane p-14 when modal closes.",
	}
}

func (o *hyperOverlay) Title() string { return "Destructive Gate & Error Drawer" }
func (o *hyperOverlay) Blurb() string {
	return "Target-and-consequence confirmation modal plus retrievable durable error drawer (no vanishing toasts)."
}
func (o *hyperOverlay) Kind() proto.Kind { return proto.KindOverlay }

func (o *hyperOverlay) Hints() []proto.Hint {
	switch o.mode {
	case 1:
		return []proto.Hint{
			{Key: "left/right", Label: "choice"},
			{Key: "enter", Label: "confirm"},
			{Key: "e", Label: "error drawer"},
			{Key: "esc", Label: "cancel"},
		}
	case 2:
		return []proto.Hint{
			{Key: "j/k", Label: "select error"},
			{Key: "r", Label: "retry"},
			{Key: "c", Label: "resolve"},
			{Key: "esc", Label: "close"},
		}
	default:
		return []proto.Hint{
			{Key: "d", Label: "terminate gate"},
			{Key: "e", Label: "error drawer"},
		}
	}
}

func (o *hyperOverlay) Handle(k keymap.Key) bool {
	if o.mode == 1 {
		switch k.Name {
		case "esc":
			o.statusMsg = "Cancelled termination; focus restored to p-14."
			o.mode = 0
			return true
		case "left", "h", "right", "l", "tab":
			o.choice = 1 - o.choice
			return true
		case "enter":
			if o.choice == 0 {
				o.statusMsg = "Kept pane p-14 running; focus restored."
			} else {
				o.statusMsg = "✗ Terminated p-14 (2 checkpoints dropped); logged to audit."
			}
			o.choice = 0
			o.mode = 0
			return true
		case "e":
			o.mode = 2
			return true
		}
		return false
	}

	if o.mode == 2 {
		switch k.Name {
		case "esc":
			o.mode = 0
			return true
		case "j", "down":
			if o.errSel < len(o.errors)-1 {
				o.errSel++
			}
			return true
		case "k", "up":
			if o.errSel > 0 {
				o.errSel--
			}
			return true
		case "r", "enter":
			if o.errSel >= 0 && o.errSel < len(o.errors) {
				o.errors[o.errSel].done = true
				o.statusMsg = "✓ Retried and resolved " + o.errors[o.errSel].id
			}
			return true
		case "c":
			if o.errSel >= 0 && o.errSel < len(o.errors) {
				o.errors[o.errSel].done = true
			}
			return true
		}
		return false
	}

	switch k.Name {
	case "esc":
		return false
	case "d", "enter":
		o.mode = 1
		o.choice = 0
		return true
	case "e":
		o.mode = 2
		return true
	}
	return false
}

func (o *hyperOverlay) Tick(time.Time) bool { return false }

func (o *hyperOverlay) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Overlay", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	dim := vt.AttrDim
	if o.mode == 0 {
		dim = 0
		if live {
			c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
	}
	openErrs := 0
	for _, e := range o.errors {
		if !e.done {
			openErrs++
		}
	}
	c.trunc(2, 0, c.w()-22, "Active Pane · p-14 mux-resize-fix", pal.Text, pal.Bg, vt.AttrBold|dim)
	c.rightText(0, 2, fmt.Sprintf("errors: %d", openErrs), pal.Rose, pal.Bg, vt.AttrBold|dim)
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)
	c.trunc(2, 3, c.w()-4, o.statusMsg, pal.Cyan, pal.Bg, dim)

	if o.mode == 1 {
		o.drawDestructiveModal(c)
	} else if o.mode == 2 {
		o.drawErrorDrawer(c)
	}
	c.drawHintRow(c.h()-1, o.Hints(), pal.Surface)
}

func (o *hyperOverlay) drawDestructiveModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 68)
	mh := min(c.h()-3, 9)
	if mw < 18 || mh < 6 {
		return
	}
	modal := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	modal.mixedHeaderBox(0, 0, modal.w(), modal.h(), "IRREVERSIBLE · Terminate Pane", pal.Rose, c.focusBorder(), pal.Surface)

	y := 3
	if modal.h() < 8 {
		y = 1
	}
	if y < modal.h()-2 {
		modal.trunc(2, y, modal.w()-4, "Target:      pane p-14 (mux-resize-fix · claude-opus-4.7)", pal.Text, pal.Surface, vt.AttrBold)
		y++
	}
	if y < modal.h()-2 {
		modal.trunc(2, y, modal.w()-4, "Consequence: Kills PTY & drops 2 uncommitted tool checkpoints", pal.Amber, pal.Surface, 0)
		y++
	}
	if y < modal.h()-2 {
		modal.trunc(2, y, modal.w()-4, "Recovery:    Cannot undo; branch commits stay intact.", pal.TextDim, pal.Surface, 0)
	}

	by := modal.h() - 2
	bx := 2
	opts := []string{"Cancel (safe)", "Terminate p-14"}
	for i, lbl := range opts {
		if i == o.choice {
			col := pal.Text
			if i == 1 {
				col = pal.Rose
			}
			bx = modal.badge(bx, by, modal.w()-bx-2, lbl, col, modal.focusBG(), true)
		} else {
			bx = modal.badge(bx, by, modal.w()-bx-2, lbl, pal.TextDim, pal.Bg, false)
		}
		bx++
	}
}

func (o *hyperOverlay) drawErrorDrawer(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 74)
	mh := min(c.h()-3, 11)
	if mw < 18 || mh < 6 {
		return
	}
	modal := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	modal.mixedHeaderBox(0, 0, modal.w(), modal.h(), "Durable Error Drawer (retrievable)", pal.Amber, c.focusBorder(), pal.Surface)

	y := 3
	if modal.h() < 8 {
		y = 1
	}
	for i, e := range o.errors {
		if y >= modal.h()-1 {
			break
		}
		sel := i == o.errSel
		bg := pal.Surface
		if sel {
			bg = modal.focusBG()
		}
		modal.fillRect(1, y, modal.w()-2, 1, ' ', pal.Text, bg, 0)
		mark, mCol := "✗", pal.Rose
		if e.done {
			mark, mCol = "✓", pal.Emerald
		}
		modal.text(2, y, 2, mark, mCol, bg, vt.AttrBold)
		modal.trunc(4, y, 8, e.id, pal.Cyan, bg, vt.AttrBold)
		modal.trunc(13, y, 13, e.op, pal.Amber, bg, 0)
		modal.trunc(27, y, max(1, modal.w()-29), e.msg, pal.Text, bg, 0)
		y++
	}
}
