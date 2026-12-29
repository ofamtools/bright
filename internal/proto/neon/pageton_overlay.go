package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type pagetonFeat struct {
	name    string
	checked bool
}

type pagetonOverlay struct {
	mode     int // 0=backdrop, 1=delete confirm, 2=unsaved changes, 3=multi-select features
	choice   int // 0=Cancel/Continue (safe), 1=Delete/Discard
	featSel  int
	features []pagetonFeat
	result   string
}

func newPagetonOverlay() proto.Component {
	return &pagetonOverlay{
		mode:   1,
		choice: 0,
		features: []pagetonFeat{
			{name: "Display-width CJK alignment", checked: true},
			{name: "NO_COLOR & TERM=dumb fallback", checked: true},
			{name: "Bracketed paste safety", checked: true},
			{name: "Reduced-motion mode", checked: false},
			{name: "Mouse wheel augmentation", checked: false},
		},
		result: "Active document: terminal-bidi-spec.md",
	}
}

func (o *pagetonOverlay) Title() string { return "Confirm, Unsaved & Checklist Modals" }
func (o *pagetonOverlay) Blurb() string {
	return "Generously padded centered dialogs with safe-default button focus and [x]/[ ] feature checklist."
}
func (o *pagetonOverlay) Kind() proto.Kind { return proto.KindOverlay }

func (o *pagetonOverlay) Hints() []proto.Hint {
	switch o.mode {
	case 1:
		return []proto.Hint{
			{Key: "tab/left/right", Label: "button"},
			{Key: "enter", Label: "confirm"},
			{Key: "u", Label: "unsaved dialog"},
			{Key: "s", Label: "checklist"},
			{Key: "esc", Label: "cancel"},
		}
	case 2:
		return []proto.Hint{
			{Key: "d", Label: "discard"},
			{Key: "c/esc", Label: "continue editing"},
		}
	case 3:
		return []proto.Hint{
			{Key: "j/k", Label: "move"},
			{Key: "space", Label: "toggle [x]"},
			{Key: "enter/esc", Label: "done"},
		}
	default:
		return []proto.Hint{
			{Key: "d", Label: "delete modal"},
			{Key: "u", Label: "unsaved modal"},
			{Key: "s", Label: "checklist modal"},
		}
	}
}

func (o *pagetonOverlay) Handle(k keymap.Key) bool {
	switch o.mode {
	case 1:
		switch k.Name {
		case "esc":
			o.result = "Cancelled deletion of terminal-bidi-spec.md"
			o.mode = 0
			return true
		case "tab", "backtab", "left", "right", "h", "l":
			o.choice = 1 - o.choice
			return true
		case "enter":
			if o.choice == 0 {
				o.result = "Kept terminal-bidi-spec.md intact"
			} else {
				o.result = "✗ Deleted terminal-bidi-spec.md"
			}
			o.choice = 0
			o.mode = 0
			return true
		case "u":
			o.mode = 2
			return true
		case "s":
			o.mode = 3
			return true
		}
		return false
	case 2:
		switch k.Name {
		case "esc", "c", "enter":
			o.result = "Returned to editor with unsaved changes intact"
			o.mode = 0
			return true
		case "d":
			o.result = "Discarded unsaved edits"
			o.mode = 0
			return true
		}
		return false
	case 3:
		switch k.Name {
		case "esc", "enter":
			n := 0
			for _, f := range o.features {
				if f.checked {
					n++
				}
			}
			o.result = fmt.Sprintf("✓ Enabled %d of %d terminal features", n, len(o.features))
			o.mode = 0
			return true
		case "j", "down":
			if o.featSel < len(o.features)-1 {
				o.featSel++
			}
			return true
		case "k", "up":
			if o.featSel > 0 {
				o.featSel--
			}
			return true
		case "space":
			o.features[o.featSel].checked = !o.features[o.featSel].checked
			return true
		}
		return false
	default:
		switch k.Name {
		case "esc":
			return false
		case "d", "enter":
			o.mode = 1
			o.choice = 0
			return true
		case "u":
			o.mode = 2
			return true
		case "s":
			o.mode = 3
			return true
		}
		return false
	}
}

func (o *pagetonOverlay) Tick(time.Time) bool { return false }

func (o *pagetonOverlay) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Modal", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	dim := vt.AttrDim
	if o.mode == 0 {
		dim = 0
		if live {
			c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
	}
	c.trunc(2, 0, c.w()-4, "Documents  ·  Editorial Workspace", pal.Text, pal.Bg, vt.AttrBold|dim)
	c.hline(2, 1, max(1, c.w()-4), '─', pal.Border, pal.Bg)
	c.trunc(2, 3, c.w()-4, o.result, pal.TextDim, pal.Bg, dim)

	switch o.mode {
	case 1:
		o.drawDeleteModal(c)
	case 2:
		o.drawUnsavedModal(c)
	case 3:
		o.drawChecklistModal(c)
	}
	c.drawHintRow(c.h()-1, o.Hints(), pal.Surface)
}

func (o *pagetonOverlay) drawDeleteModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 52)
	mh := min(c.h()-3, 9)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), c.focusBorder(), pal.Surface, true)
	m.trunc(3, 1, m.w()-6, "Delete Document", pal.Text, pal.Surface, vt.AttrBold)
	if m.h() >= 8 {
		m.trunc(3, 3, m.w()-6, `Are you sure you want to delete`, pal.TextDim, pal.Surface, 0)
		m.trunc(3, 4, m.w()-6, `"terminal-bidi-spec.md"? Cannot undo.`, pal.Text, pal.Surface, 0)
	}
	by := m.h() - 2
	bx := max(3, (m.w()-24)/2)
	if o.choice == 0 {
		bx = m.badge(bx, by, 12, "Cancel", pal.Text, m.focusBG(), true) + 2
		m.badge(bx, by, 12, "Delete", pal.Rose, pal.Bg, false)
	} else {
		bx = m.badge(bx, by, 12, "Cancel", pal.TextDim, pal.Bg, false) + 2
		m.badge(bx, by, 12, "Delete", pal.Rose, m.focusBG(), true)
	}
}

func (o *pagetonOverlay) drawUnsavedModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 48)
	mh := min(c.h()-3, 8)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), pal.Amber, pal.Surface, true)
	m.trunc(3, 1, m.w()-6, "Unsaved Changes", pal.Amber, pal.Surface, vt.AttrBold)
	m.trunc(3, 3, m.w()-6, "You have unsaved edits in this form.", pal.Text, pal.Surface, 0)
	m.trunc(3, m.h()-2, m.w()-6, "[d] Discard   [c] Continue editing", pal.TextDim, pal.Surface, vt.AttrBold)
}

func (o *pagetonOverlay) drawChecklistModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 52)
	mh := min(c.h()-3, 10)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), c.focusBorder(), pal.Surface, true)
	m.trunc(3, 1, m.w()-6, "Select Features", pal.Text, pal.Surface, vt.AttrBold)
	for i, ft := range o.features {
		if 3+i >= m.h()-1 {
			break
		}
		sel := i == o.featSel
		bg := pal.Surface
		if sel {
			bg = m.focusBG()
		}
		m.fillRect(2, 3+i, m.w()-4, 1, ' ', pal.Text, bg, 0)
		box := "[ ] "
		bCol := pal.Muted
		if ft.checked {
			box = "[x] "
			bCol = pal.Emerald
		}
		m.text(3, 3+i, 4, box, bCol, bg, vt.AttrBold)
		m.trunc(7, 3+i, m.w()-9, ft.name, pal.Text, bg, 0)
	}
}
