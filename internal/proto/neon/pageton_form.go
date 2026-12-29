package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type pagetonForm struct {
	sel        int // 0=name, 1=category dropdown, 2=priority radios, 3=tags, 4=notify checkbox
	editing    bool
	dropOpen   bool
	dropSel    int
	nameBuf    *textedit.Buffer
	tagsBuf    *textedit.Buffer
	categories []string
	catIdx     int
	prioIdx    int // 0=Low, 1=Medium, 2=High, 3=Critical
	notify     bool
	nameErr    string
	saving     bool
	saveTicks  int
	toast      string
	lastTick   time.Time
}

const pagetonFormFields = 5

func newPagetonForm() proto.Component {
	return &pagetonForm{
		nameBuf:    textedit.New("terminal-bidi-spec"),
		tagsBuf:    textedit.New("unicode, layout, bright"),
		categories: []string{"Document", "Question", "Pipeline", "Task"},
		catIdx:     0,
		prioIdx:    1,
		notify:     true,
	}
}

func (f *pagetonForm) Title() string { return "Boxed Record Form" }
func (f *pagetonForm) Blurb() string {
	return "Labels above boxed inputs with inline dropdown (▾), horizontal radios, checkbox, and saving state."
}
func (f *pagetonForm) Kind() proto.Kind { return proto.KindForm }

func (f *pagetonForm) Hints() []proto.Hint {
	if f.dropOpen {
		return []proto.Hint{
			{Key: "j/k", Label: "option"},
			{Key: "enter", Label: "choose"},
			{Key: "esc", Label: "close"},
		}
	}
	if f.editing {
		return []proto.Hint{
			{Key: "type", Label: "edit"},
			{Key: "enter/esc", Label: "done"},
		}
	}
	return []proto.Hint{
		{Key: "tab/j/k", Label: "field"},
		{Key: "enter/space", Label: "edit/toggle"},
		{Key: "ctrl+s", Label: "save"},
		{Key: "ctrl+r", Label: "clear name"},
	}
}

func (f *pagetonForm) Handle(k keymap.Key) bool {
	if f.dropOpen {
		switch k.Name {
		case "esc":
			f.dropOpen = false
			return true
		case "j", "down":
			if f.dropSel < len(f.categories)-1 {
				f.dropSel++
			}
			return true
		case "k", "up":
			if f.dropSel > 0 {
				f.dropSel--
			}
			return true
		case "enter", "space":
			f.catIdx = f.dropSel
			f.dropOpen = false
			f.toast = ""
			return true
		}
		return false
	}

	if f.editing {
		switch k.Name {
		case "esc", "enter":
			f.editing = false
			return true
		case "tab":
			f.editing = false
			f.sel = (f.sel + 1) % pagetonFormFields
			return true
		default:
			var buf *textedit.Buffer
			if f.sel == 0 {
				buf = f.nameBuf
			} else if f.sel == 3 {
				buf = f.tagsBuf
			}
			if buf != nil && buf.HandleReadline(k) {
				if f.sel == 0 {
					f.nameErr = ""
				}
				f.toast = ""
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if f.nameErr != "" || f.toast != "" {
			f.nameErr = ""
			f.toast = ""
			return true
		}
		return false
	case "tab", "j", "down":
		f.sel = (f.sel + 1) % pagetonFormFields
		return true
	case "backtab", "k", "up":
		f.sel = (f.sel + pagetonFormFields - 1) % pagetonFormFields
		return true
	case "left", "h":
		if f.sel == 2 {
			f.prioIdx = (f.prioIdx + 3) % 4
			return true
		}
	case "right", "l":
		if f.sel == 2 {
			f.prioIdx = (f.prioIdx + 1) % 4
			return true
		}
	case "enter", "space":
		switch f.sel {
		case 0, 3:
			f.editing = true
		case 1:
			f.dropOpen = true
			f.dropSel = f.catIdx
		case 2:
			f.prioIdx = (f.prioIdx + 1) % 4
		case 4:
			f.notify = !f.notify
		}
		return true
	case "ctrl+s":
		if strings.TrimSpace(f.nameBuf.String()) == "" {
			f.nameErr = "Name is required before saving"
			f.sel = 0
			return true
		}
		f.nameErr = ""
		f.saving = true
		f.saveTicks = 5
		f.toast = "Saving record…"
		return true
	case "ctrl+r":
		f.nameBuf.Clear()
		f.nameErr = "Name is required before saving"
		f.sel = 0
		return true
	}
	return false
}

func (f *pagetonForm) Tick(now time.Time) bool {
	if !f.saving {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 150*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.saveTicks--
	if f.saveTicks <= 0 {
		f.saving = false
		f.toast = fmt.Sprintf("✓ Created %s %q", f.categories[f.catIdx], f.nameBuf.String())
	}
	return true
}

func (f *pagetonForm) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Create Record", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	c.trunc(2, 0, c.w()-20, "Create New Record", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, "* required", pal.Muted, pal.Bg, 0)
	c.hline(2, 1, max(1, c.w()-4), '─', pal.Border, pal.Bg)

	boxed := c.h() >= 23 && c.w() >= 44
	fieldW := min(c.w()-4, 62)

	if !boxed {
		f.drawCompact(c, fieldW)
		c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
		return
	}

	y := 2
	// 0: Name *
	f.drawBoxedText(c, 2, y, fieldW, "Name *", f.nameBuf, "my-record-name", f.sel == 0, f.sel == 0 && f.editing, f.nameErr != "")
	y += 4
	if f.nameErr != "" {
		c.trunc(2, y, fieldW, "✗ "+f.nameErr, pal.Rose, pal.Bg, vt.AttrBold)
		y++
	}

	// 1: Category dropdown
	catBorder := pal.Border
	if f.sel == 1 {
		catBorder = c.focusBorder()
	}
	c.trunc(2, y, fieldW, "Category", pal.Text, pal.Bg, vt.AttrBold)
	c.box(2, y+1, fieldW, 3, catBorder, pal.Bg, true)
	c.trunc(4, y+2, fieldW-4, "▾ "+f.categories[f.catIdx], pal.Text, pal.Bg, 0)
	dropAnchorY := y + 4
	y += 5

	// 2: Priority radios
	prios := []string{"Low", "Medium", "High", "Critical"}
	c.trunc(2, y, fieldW, "Priority", pal.Text, pal.Bg, vt.AttrBold)
	rx := 2
	if f.sel == 2 {
		c.cell(0, y+1, '▸', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	for i, pr := range prios {
		glyph, col, bg := "○ ", pal.Muted, pal.Bg
		if i == f.prioIdx {
			glyph, col = "● ", pal.Cyan
			if f.sel == 2 {
				bg = c.focusBG()
			}
		}
		rx = c.text(rx, y+1, fieldW-(rx-2), glyph+pr+"   ", col, bg, 0)
	}
	y += 3

	// 3: Tags (optional)
	if y+3 < c.h()-2 {
		f.drawBoxedText(c, 2, y, fieldW, "Tags (optional)", f.tagsBuf, "comma-separated", f.sel == 3, f.sel == 3 && f.editing, false)
		y += 4
	}

	// 4: Checkbox
	if y < c.h()-2 {
		boxTxt := "[ ] "
		col := pal.TextDim
		bg := pal.Bg
		if f.notify {
			boxTxt = "[x] "
			col = pal.Emerald
		}
		if f.sel == 4 {
			bg = c.focusBG()
			c.cell(0, y, '▸', c.focusFG(), pal.Bg, vt.AttrBold)
		}
		c.fillRect(2, y, min(fieldW, 34), 1, ' ', col, bg, 0)
		c.text(2, y, 5, boxTxt, col, bg, vt.AttrBold)
		c.trunc(6, y, fieldW-4, "Notify linked agent panes", pal.Text, bg, 0)
		y += 2
	}

	// Bottom-right action buttons + toast
	if c.h() >= 6 {
		actY := c.h() - 2
		if f.toast != "" {
			tCol := pal.Emerald
			if f.saving {
				tCol = pal.Cyan
			}
			c.trunc(2, actY, max(1, c.w()-32), f.toast, tCol, pal.Bg, vt.AttrBold)
		}
		saveLbl := "[Ctrl+S: Save]"
		if f.saving {
			saveLbl = "[Saving…]"
		}
		c.rightText(actY, 2, "[Esc: Cancel]   "+saveLbl, pal.TextDim, pal.Bg, vt.AttrBold)
	}

	// Inline dropdown menu rendered on top when open
	if f.dropOpen && dropAnchorY+len(f.categories)+1 < c.h() {
		dw := min(fieldW, 34)
		dh := len(f.categories) + 2
		dm := c.sub(2, dropAnchorY, dw, dh)
		dm.box(0, 0, dm.w(), dm.h(), c.focusBorder(), pal.Surface, true)
		for i, cat := range f.categories {
			sel := i == f.dropSel
			bg := pal.Surface
			if sel {
				bg = dm.focusBG()
			}
			dm.fillRect(1, 1+i, dm.w()-2, 1, ' ', pal.Text, bg, 0)
			if sel {
				dm.cell(1, 1+i, '▸', dm.focusFG(), bg, vt.AttrBold)
			}
			dm.trunc(3, 1+i, dm.w()-4, cat, pal.Text, bg, 0)
		}
	}

	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}

func (f *pagetonForm) drawBoxedText(c canvas, x, y, w int, label string, buf *textedit.Buffer, ph string, focused, editing, hasErr bool) {
	pal := c.palette()
	c.trunc(x, y, w, label, pal.Text, pal.Bg, vt.AttrBold)
	border := pal.Border
	if hasErr {
		border = pal.Rose
	} else if focused {
		border = c.focusBorder()
	}
	bg := pal.Bg
	if editing {
		bg = pal.Surface
	}
	c.box(x, y+1, w, 3, border, bg, true)
	drawInputField(c, x+2, y+2, max(1, w-4), buf, ph, editing, bg)
}

func (f *pagetonForm) drawCompact(c canvas, w int) {
	pal := c.palette()
	prios := []string{"Low", "Medium", "High", "Critical"}
	rows := []struct {
		lbl string
		val string
	}{
		{"Name *", f.nameBuf.String()},
		{"Category", "▾ " + f.categories[f.catIdx]},
		{"Priority", "● " + prios[f.prioIdx]},
		{"Tags", f.tagsBuf.String()},
		{"Notify", fmt.Sprintf("%v", f.notify)},
	}
	start, end := scrollWindow(f.sel, len(rows), max(1, c.h()-3))
	y := 2
	for i := start; i < end && y < c.h()-1; i++ {
		sel := i == f.sel
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, 10, rows[i].lbl, pal.TextDim, bg, 0)
		if i == 0 {
			drawInputField(c, 14, y, max(4, c.w()-16), f.nameBuf, "required", sel && f.editing, bg)
		} else if i == 3 {
			drawInputField(c, 14, y, max(4, c.w()-16), f.tagsBuf, "tags", sel && f.editing, bg)
		} else {
			c.trunc(14, y, max(4, c.w()-16), rows[i].val, pal.Text, bg, 0)
		}
		y++
	}
	_ = w
}
