package neon

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type gfargoForm struct {
	sel        int
	editing    bool
	dirty      bool
	confirmDis bool
	nameBuf    *textedit.Buffer
	cronBuf    *textedit.Buffer
	branchBuf  *textedit.Buffer
	limitBuf   *textedit.Buffer
	onFailure  int // 0=retry, 1=halt, 2=notify
	dryRun     bool
	errors     [6]string
	submitted  bool
	statusMsg  string
}

const gfFormFields = 6

func newGfargoForm() proto.Component {
	f := &gfargoForm{}
	f.loadDefaults()
	return f
}

func (f *gfargoForm) loadDefaults() {
	f.nameBuf = textedit.New("nightly-archtest")
	f.cronBuf = textedit.New("0 3 * * *")
	f.branchBuf = textedit.New("main")
	f.limitBuf = textedit.New("4")
	f.onFailure = 0
	f.dryRun = false
	f.errors = [6]string{}
	f.dirty = false
	f.editing = false
	f.confirmDis = false
	f.submitted = false
	f.statusMsg = ""
}

func (f *gfargoForm) Title() string { return "Blur-Validated Schedule Form" }
func (f *gfargoForm) Blurb() string {
	return "Padded form that validates on blur/submit (never mid-keystroke) with explicit required labels."
}
func (f *gfargoForm) Kind() proto.Kind { return proto.KindForm }

func (f *gfargoForm) Hints() []proto.Hint {
	if f.confirmDis {
		return []proto.Hint{
			{Key: "y", Label: "discard"},
			{Key: "n/esc", Label: "keep editing"},
		}
	}
	if f.editing {
		return []proto.Hint{
			{Key: "type", Label: "edit"},
			{Key: "enter/tab", Label: "blur & validate"},
			{Key: "esc", Label: "done"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "field"},
		{Key: "enter", Label: "edit/toggle"},
		{Key: "ctrl+s", Label: "apply"},
		{Key: "ctrl+r", Label: "discard"},
	}
}

func (f *gfargoForm) activeBuf() *textedit.Buffer {
	switch f.sel {
	case 0:
		return f.nameBuf
	case 1:
		return f.cronBuf
	case 2:
		return f.branchBuf
	case 3:
		return f.limitBuf
	default:
		return nil
	}
}

func (f *gfargoForm) validateField(idx int) bool {
	switch idx {
	case 0:
		v := strings.TrimSpace(f.nameBuf.String())
		if v == "" {
			f.errors[0] = "Pipeline name is required"
			return false
		}
		if strings.ContainsAny(v, " \t") {
			f.errors[0] = "Use hyphens instead of spaces"
			return false
		}
		f.errors[0] = ""
	case 1:
		parts := strings.Fields(f.cronBuf.String())
		if len(parts) != 5 {
			f.errors[1] = "Cron needs 5 fields (min hr dom mon dow)"
			return false
		}
		f.errors[1] = ""
	case 3:
		n, err := strconv.Atoi(strings.TrimSpace(f.limitBuf.String()))
		if err != nil || n < 1 || n > 16 {
			f.errors[3] = "Concurrency must be 1..16"
			return false
		}
		f.errors[3] = ""
	default:
		f.errors[idx] = ""
	}
	return true
}

func (f *gfargoForm) validateAll() bool {
	ok := true
	for i := range gfFormFields {
		if !f.validateField(i) {
			ok = false
		}
	}
	return ok
}

func (f *gfargoForm) Handle(k keymap.Key) bool {
	if f.confirmDis {
		switch k.Name {
		case "y", "Y":
			f.loadDefaults()
			f.statusMsg = "Discarded unsaved edits"
			return true
		case "n", "N", "esc":
			f.confirmDis = false
			return true
		}
		return false
	}

	if f.editing {
		switch k.Name {
		case "esc":
			f.editing = false
			f.validateField(f.sel)
			return true
		case "enter", "tab":
			f.editing = false
			f.validateField(f.sel)
			if k.Name == "tab" {
				f.sel = (f.sel + 1) % gfFormFields
			}
			return true
		default:
			if buf := f.activeBuf(); buf != nil && buf.HandleReadline(k) {
				f.dirty = true
				f.statusMsg = ""
				// Revalidate live ONLY if this field already showed an error (gfargo rule!)
				if f.errors[f.sel] != "" {
					f.validateField(f.sel)
				}
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if f.dirty {
			f.loadDefaults()
			f.statusMsg = "Reverted unsaved edits"
			return true
		}
		if f.statusMsg != "" {
			f.statusMsg = ""
			return true
		}
		return false
	case "j", "down", "tab":
		f.validateField(f.sel)
		f.sel = (f.sel + 1) % gfFormFields
		return true
	case "k", "up", "backtab":
		f.validateField(f.sel)
		f.sel = (f.sel + gfFormFields - 1) % gfFormFields
		return true
	case "left", "h":
		f.stepOption(-1)
		return true
	case "right", "l":
		f.stepOption(1)
		return true
	case "enter", "space":
		if f.activeBuf() != nil {
			f.editing = true
			return true
		}
		f.stepOption(1)
		return true
	case "ctrl+s":
		f.submitted = true
		if f.validateAll() {
			f.dirty = false
			f.statusMsg = fmt.Sprintf("✓ Saved schedule %s (%s)", f.nameBuf.String(), f.cronBuf.String())
		} else {
			f.statusMsg = "✗ Fix highlighted fields before applying"
		}
		return true
	case "ctrl+r":
		if f.dirty {
			f.confirmDis = true
		} else {
			f.loadDefaults()
		}
		return true
	}
	return false
}

func (f *gfargoForm) stepOption(delta int) {
	if f.sel == 4 {
		f.onFailure = (f.onFailure + delta + 3) % 3
		f.dirty = true
		f.statusMsg = ""
	} else if f.sel == 5 {
		f.dryRun = !f.dryRun
		f.dirty = true
		f.statusMsg = ""
	}
}

func (f *gfargoForm) Tick(time.Time) bool { return false }

func (f *gfargoForm) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Schedule Form", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Padded header with explicit dirty indicator
	c.trunc(2, 0, c.w()-18, "Schedule Pipeline", pal.Text, pal.Bg, vt.AttrBold)
	if f.dirty {
		c.rightText(0, 2, "● modified", pal.Amber, pal.Bg, vt.AttrBold)
	} else {
		c.rightText(0, 2, "clean", pal.Muted, pal.Bg, 0)
	}
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)

	labels := []string{
		"Pipeline Name (required)",
		"Cron Schedule (required)",
		"Target Branch",
		"Concurrency Limit (1-16)",
		"On Failure Policy",
		"Dry Run Mode",
	}

	// Padded layout: 3 rows per field when tall enough (label / input / error or blank)
	padded := c.h() >= 22
	y := 2
	footH := 1
	if f.statusMsg != "" || f.confirmDis {
		footH = 2
	}
	maxY := c.h() - footH

	if !padded {
		// Compact single-line-per-field layout for shorter screens
		avail := max(1, maxY-y)
		start, end := scrollWindow(f.sel, gfFormFields, avail)
		lblW := min(24, max(10, c.w()/3))
		valX := 3 + lblW + 1
		valW := max(6, c.w()-valX-2)
		for i := start; i < end && y < maxY; i++ {
			sel := i == f.sel
			bg := pal.Bg
			if sel {
				bg = c.focusBG()
			}
			c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
			if sel {
				c.cell(1, y, '▸', c.focusFG(), bg, vt.AttrBold)
			}
			c.trunc(3, y, lblW, labels[i], pal.TextDim, bg, 0)
			f.drawFieldValue(c, i, valX, y, valW, sel, bg)
			y++
		}
	} else {
		fieldW := min(c.w()-6, 62)
		for i := range gfFormFields {
			if y+1 >= maxY {
				break
			}
			sel := i == f.sel
			lblCol := pal.TextDim
			lblAttr := vt.Attr(0)
			if sel {
				lblCol = pal.Text
				lblAttr = vt.AttrBold
			}
			if sel {
				c.cell(1, y, '▸', c.focusFG(), pal.Bg, vt.AttrBold)
			}
			c.trunc(3, y, fieldW, labels[i], lblCol, pal.Bg, lblAttr)
			y++

			bg := pal.Surface
			if sel {
				bg = c.focusBG()
			}
			f.drawFieldValue(c, i, 3, y, fieldW, sel, bg)
			y++

			if f.errors[i] != "" && y < maxY {
				c.trunc(3, y, fieldW, "✗ "+f.errors[i], pal.Rose, pal.Bg, vt.AttrBold)
			}
			y++
		}
	}

	if f.confirmDis {
		c.fillRect(1, c.h()-2, c.w()-2, 1, ' ', pal.Amber, pal.SurfaceHi, 0)
		c.trunc(2, c.h()-2, c.w()-4, "Discard unsaved changes? [y/N]", pal.Amber, pal.SurfaceHi, vt.AttrBold)
	} else if f.statusMsg != "" {
		col := pal.Emerald
		if strings.HasPrefix(f.statusMsg, "✗") {
			col = pal.Rose
		}
		c.trunc(2, c.h()-2, c.w()-4, f.statusMsg, col, pal.Bg, vt.AttrBold)
	}

	drawGfargoFooter(c, c.h()-1, f.Hints(), false)
}

func (f *gfargoForm) drawFieldValue(c canvas, i, x, y, w int, sel bool, bg vt.Color) {
	pal := c.palette()
	switch i {
	case 0:
		drawInputField(c, x, y, w, f.nameBuf, "e.g. nightly-archtest", sel && f.editing, bg)
	case 1:
		drawInputField(c, x, y, w, f.cronBuf, "0 3 * * *", sel && f.editing, bg)
	case 2:
		drawInputField(c, x, y, w, f.branchBuf, "main", sel && f.editing, bg)
	case 3:
		drawInputField(c, x, y, w, f.limitBuf, "1..16", sel && f.editing, bg)
	case 4:
		c.fillRect(x, y, w, 1, ' ', pal.Text, bg, 0)
		drawSegmented(c, x, y, w, []string{"retry", "halt", "notify"}, f.onFailure, bg)
	case 5:
		c.fillRect(x, y, w, 1, ' ', pal.Text, bg, 0)
		drawToggle(c, x, y, f.dryRun, bg)
	}
}
