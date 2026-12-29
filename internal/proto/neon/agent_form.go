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

type agentForm struct {
	sel         int
	editing     bool
	modelBuf    *textedit.Buffer
	loaderBuf   *textedit.Buffer
	maxStepsBuf *textedit.Buffer
	maxCostBuf  *textedit.Buffer
	inputStyle  int // 0=block, 1=bordered, 2=plain
	toolDisplay int // 0=grouped, 1=emoji, 2=minimal, 3=hidden
	loaderStyle int // 0=spinner, 1=gradient, 2=minimal
	showBanner  bool
	reasoning   bool
	slashCmds   bool
	errMsg      string
	savedMsg    string
	tick        int
	lastTick    time.Time
}

const agentFormFields = 10

func newAgentForm() proto.Component {
	f := &agentForm{}
	f.resetDefaults()
	return f
}

func (f *agentForm) resetDefaults() {
	f.modelBuf = textedit.New("anthropic/claude-opus-4.7")
	f.loaderBuf = textedit.New("Working")
	f.maxStepsBuf = textedit.New("20")
	f.maxCostBuf = textedit.New("1.00")
	f.inputStyle = 0
	f.toolDisplay = 0
	f.loaderStyle = 0
	f.showBanner = false
	f.reasoning = true
	f.slashCmds = true
	f.errMsg = ""
	f.savedMsg = ""
	f.editing = false
}

func (f *agentForm) Title() string { return "Agent Harness Config" }
func (f *agentForm) Blurb() string {
	return "Configure agent.config.json display styles, budgets, and toggles with live validation."
}
func (f *agentForm) Kind() proto.Kind { return proto.KindForm }

func (f *agentForm) Hints() []proto.Hint {
	if f.editing {
		return []proto.Hint{
			{Key: "type", Label: "edit value"},
			{Key: "enter", Label: "confirm"},
			{Key: "esc", Label: "done"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "field"},
		{Key: "enter/left/right", Label: "edit/cycle"},
		{Key: "ctrl+s", Label: "validate & save"},
		{Key: "ctrl+r", Label: "defaults"},
	}
}

func (f *agentForm) activeBuf() *textedit.Buffer {
	switch f.sel {
	case 0:
		return f.modelBuf
	case 4:
		return f.loaderBuf
	case 5:
		return f.maxStepsBuf
	case 6:
		return f.maxCostBuf
	default:
		return nil
	}
}

func (f *agentForm) Handle(k keymap.Key) bool {
	if f.editing {
		switch k.Name {
		case "esc", "enter":
			f.editing = false
			f.validate()
			return true
		case "tab":
			f.editing = false
			f.sel = (f.sel + 1) % agentFormFields
			return true
		default:
			if buf := f.activeBuf(); buf != nil && buf.HandleReadline(k) {
				f.savedMsg = ""
				f.validate()
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if f.errMsg != "" || f.savedMsg != "" {
			f.errMsg = ""
			f.savedMsg = ""
			return true
		}
		return false
	case "j", "down", "tab":
		f.sel = (f.sel + 1) % agentFormFields
		return true
	case "k", "up", "backtab":
		f.sel = (f.sel + agentFormFields - 1) % agentFormFields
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
		if f.validate() {
			f.savedMsg = fmt.Sprintf("Saved agent.config.json (model=%s, steps=%s, cost=$%s)",
				truncStr(f.modelBuf.String(), 22), f.maxStepsBuf.String(), f.maxCostBuf.String())
		}
		return true
	case "ctrl+r":
		f.resetDefaults()
		f.savedMsg = "Reset to create-agent-tui defaults"
		return true
	}
	return false
}

func (f *agentForm) stepOption(delta int) {
	f.savedMsg = ""
	switch f.sel {
	case 1:
		f.inputStyle = (f.inputStyle + delta + 3) % 3
	case 2:
		f.toolDisplay = (f.toolDisplay + delta + 4) % 4
	case 3:
		f.loaderStyle = (f.loaderStyle + delta + 3) % 3
	case 7:
		f.showBanner = !f.showBanner
	case 8:
		f.reasoning = !f.reasoning
	case 9:
		f.slashCmds = !f.slashCmds
	}
}

func (f *agentForm) validate() bool {
	if strings.TrimSpace(f.modelBuf.String()) == "" {
		f.errMsg = "model must not be empty"
		return false
	}
	steps, err := strconv.Atoi(strings.TrimSpace(f.maxStepsBuf.String()))
	if err != nil || steps < 1 || steps > 100 {
		f.errMsg = "maxSteps must be an integer between 1 and 100"
		return false
	}
	cost, err := strconv.ParseFloat(strings.TrimSpace(f.maxCostBuf.String()), 64)
	if err != nil || cost <= 0 || cost > 50 {
		f.errMsg = "maxCost must be a positive USD value up to 50.00"
		return false
	}
	f.errMsg = ""
	return true
}

func (f *agentForm) Tick(now time.Time) bool {
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 160*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.tick++
	return true
}

func (f *agentForm) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 12 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Agent Config", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	c.trunc(2, 0, c.w()-4, "agent.config.json", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, "~/.config/bright-agent/", pal.Muted, pal.Bg, 0)
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)

	previewH := 0
	if c.h() >= 18 {
		previewH = 4
	}
	statusH := 1
	if f.errMsg != "" || f.savedMsg != "" {
		statusH = 2
	}
	listH := max(1, c.h()-2-previewH-statusH)
	start, end := scrollWindow(f.sel, agentFormFields, listH)

	labelW := min(16, max(10, c.w()/4))
	valX := 3 + labelW + 1
	valW := max(8, c.w()-valX-2)

	labels := []string{
		"model", "inputStyle", "toolDisplay", "loaderStyle", "loaderText",
		"maxSteps", "maxCost ($)", "showBanner", "reasoning", "slashCommands",
	}

	y := 2
	for i := start; i < end; i++ {
		sel := i == f.sel
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '›', c.focusFG(), bg, vt.AttrBold)
		}
		lblCol := pal.TextDim
		if sel {
			lblCol = pal.Text
		}
		c.trunc(3, y, labelW, labels[i], lblCol, bg, 0)

		switch i {
		case 0:
			drawInputField(c, valX, y, valW, f.modelBuf, "provider/model", sel && f.editing, bg)
		case 1:
			drawSegmented(c, valX, y, valW, []string{"block", "bordered", "plain"}, f.inputStyle, bg)
		case 2:
			drawSegmented(c, valX, y, valW, []string{"grouped", "emoji", "minimal", "hidden"}, f.toolDisplay, bg)
		case 3:
			drawSegmented(c, valX, y, valW, []string{"spinner", "gradient", "minimal"}, f.loaderStyle, bg)
		case 4:
			drawInputField(c, valX, y, valW, f.loaderBuf, "Working", sel && f.editing, bg)
		case 5:
			drawInputField(c, valX, y, valW, f.maxStepsBuf, "20", sel && f.editing, bg)
		case 6:
			drawInputField(c, valX, y, valW, f.maxCostBuf, "1.00", sel && f.editing, bg)
		case 7:
			drawToggle(c, valX, y, f.showBanner, bg)
		case 8:
			drawToggle(c, valX, y, f.reasoning, bg)
		case 9:
			drawToggle(c, valX, y, f.slashCmds, bg)
		}
		y++
	}

	if previewH > 0 {
		py := c.h() - statusH - previewH
		c.hline(1, py, c.w()-2, '─', pal.Border, pal.Bg)
		c.trunc(2, py+1, c.w()-4, "LIVE PREVIEW", pal.Muted, pal.Bg, vt.AttrBold)
		txt := strings.TrimSpace(f.loaderBuf.String())
		if txt == "" {
			txt = "Working"
		}
		drawAgentLoader(c, 2, py+2, c.w()-4, f.loaderStyle, f.tick, txt+" ("+agentToolStyleName(f.toolDisplay)+" tools)", pal.Bg)
		switch f.inputStyle {
		case 0:
			c.fillRect(2, py+3, c.w()-4, 1, ' ', pal.Text, pal.Surface, 0)
			c.trunc(3, py+3, c.w()-6, "› block prompt band", pal.Cyan, pal.Surface, 0)
		case 1:
			c.trunc(2, py+3, c.w()-4, "─── › bordered prompt ───", pal.TextDim, pal.Bg, 0)
		default:
			c.trunc(2, py+3, c.w()-4, "> plain readline prompt", pal.Emerald, pal.Bg, 0)
		}
	}

	if f.errMsg != "" {
		c.trunc(2, c.h()-2, c.w()-4, "✗ "+f.errMsg, pal.Rose, pal.Bg, vt.AttrBold)
	} else if f.savedMsg != "" {
		c.trunc(2, c.h()-2, c.w()-4, "✓ "+f.savedMsg, pal.Emerald, pal.Bg, vt.AttrBold)
	}
	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}

func drawSegmented(c canvas, x, y, maxW int, opts []string, active int, bg vt.Color) {
	pal := c.palette()
	cx := x
	for i, opt := range opts {
		if cx >= x+maxW {
			break
		}
		if i > 0 {
			cx = c.text(cx, y, x+maxW-cx, "  ", pal.Muted, bg, 0)
		}
		if i == active {
			cx = c.text(cx, y, x+maxW-cx, opt, pal.Cyan, pal.SurfaceHi, vt.AttrBold)
		} else {
			cx = c.text(cx, y, x+maxW-cx, opt, pal.Muted, bg, 0)
		}
	}
}

func drawToggle(c canvas, x, y int, on bool, bg vt.Color) {
	pal := c.palette()
	if on {
		c.text(x, y, 4, "● ON", pal.Emerald, bg, vt.AttrBold)
	} else {
		c.text(x, y, 5, "○ OFF", pal.Muted, bg, 0)
	}
}
