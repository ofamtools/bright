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

type hyperForm struct {
	sel         int
	editing     bool
	paneBuf     *textedit.Buffer
	taskBuf     *textedit.Buffer
	retriesBuf  *textedit.Buffer
	timeoutBuf  *textedit.Buffer
	priority    int // 0=P0, 1=P1, 2=P2
	notifyDone  bool
	inFlightOp  string
	inFlightCnt int
	opSeq       int
	lastResult  string
	durableErrs []string
	lastTick    time.Time
}

const hyperFormFields = 6

func newHyperForm() proto.Component {
	return &hyperForm{
		paneBuf:    textedit.New("p-14"),
		taskBuf:    textedit.New("T-204"),
		retriesBuf: textedit.New("3"),
		timeoutBuf: textedit.New("120"),
		priority:   0,
		notifyDone: true,
		opSeq:      1,
	}
}

func (f *hyperForm) Title() string { return "Split Editor & In-Flight Dispatch" }
func (f *hyperForm) Blurb() string {
	return "Structured dispatch editor with live spec preview and pending-operation duplicate-write guard."
}
func (f *hyperForm) Kind() proto.Kind { return proto.KindForm }

func (f *hyperForm) Hints() []proto.Hint {
	if f.editing {
		return []proto.Hint{
			{Key: "type", Label: "edit"},
			{Key: "enter/esc", Label: "finish field"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "field"},
		{Key: "enter", Label: "edit/toggle"},
		{Key: "ctrl+s", Label: "dispatch op"},
		{Key: "ctrl+r", Label: "clear errors"},
	}
}

func (f *hyperForm) activeBuf() *textedit.Buffer {
	switch f.sel {
	case 0:
		return f.paneBuf
	case 1:
		return f.taskBuf
	case 2:
		return f.retriesBuf
	case 3:
		return f.timeoutBuf
	default:
		return nil
	}
}

func (f *hyperForm) validate() string {
	if strings.TrimSpace(f.paneBuf.String()) == "" {
		return "target pane is required"
	}
	if strings.TrimSpace(f.taskBuf.String()) == "" {
		return "task ref is required"
	}
	r, err := strconv.Atoi(strings.TrimSpace(f.retriesBuf.String()))
	if err != nil || r < 0 || r > 10 {
		return "max retries must be 0..10"
	}
	t, err := strconv.Atoi(strings.TrimSpace(f.timeoutBuf.String()))
	if err != nil || t < 5 || t > 600 {
		return "timeout must be 5..600s"
	}
	return ""
}

func (f *hyperForm) Handle(k keymap.Key) bool {
	if f.editing {
		switch k.Name {
		case "esc", "enter":
			f.editing = false
			return true
		case "tab":
			f.editing = false
			f.sel = (f.sel + 1) % hyperFormFields
			return true
		default:
			if buf := f.activeBuf(); buf != nil && buf.HandleReadline(k) {
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if f.inFlightOp != "" {
			f.lastResult = "Cancelled waiting on " + f.inFlightOp + " (reconcile remote state)"
			f.inFlightOp = ""
			return true
		}
		if f.lastResult != "" {
			f.lastResult = ""
			return true
		}
		return false
	case "j", "down", "tab":
		f.sel = (f.sel + 1) % hyperFormFields
		return true
	case "k", "up", "backtab":
		f.sel = (f.sel + hyperFormFields - 1) % hyperFormFields
		return true
	case "left", "h":
		if f.sel == 4 {
			f.priority = (f.priority + 2) % 3
			return true
		}
		if f.sel == 5 {
			f.notifyDone = !f.notifyDone
			return true
		}
	case "right", "l":
		if f.sel == 4 {
			f.priority = (f.priority + 1) % 3
			return true
		}
		if f.sel == 5 {
			f.notifyDone = !f.notifyDone
			return true
		}
	case "enter", "space":
		if f.activeBuf() != nil {
			f.editing = true
			return true
		}
		if f.sel == 4 {
			f.priority = (f.priority + 1) % 3
			return true
		}
		if f.sel == 5 {
			f.notifyDone = !f.notifyDone
			return true
		}
	case "ctrl+s":
		if f.inFlightOp != "" {
			f.lastResult = "! Blocked duplicate write while " + f.inFlightOp + " is in flight"
			return true
		}
		if msg := f.validate(); msg != "" {
			f.durableErrs = append(f.durableErrs, fmt.Sprintf("op-%03d rejected: %s", f.opSeq, msg))
			f.lastResult = "✗ " + msg
			return true
		}
		f.inFlightOp = fmt.Sprintf("op-%03d", f.opSeq)
		f.opSeq++
		f.inFlightCnt = 6
		f.lastResult = "Dispatching " + f.inFlightOp + "…"
		return true
	case "ctrl+r":
		f.durableErrs = nil
		f.lastResult = ""
		return true
	}
	return false
}

func (f *hyperForm) Tick(now time.Time) bool {
	if f.inFlightOp == "" {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 150*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.inFlightCnt--
	if f.inFlightCnt <= 0 {
		f.lastResult = fmt.Sprintf("✓ Committed %s (%s -> %s)", f.inFlightOp, f.paneBuf.String(), f.taskBuf.String())
		f.inFlightOp = ""
	}
	return true
}

func (f *hyperForm) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Dispatch Form", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	c.trunc(2, 0, c.w()-24, "Dispatch Request Editor", pal.Text, pal.Bg, vt.AttrBold)
	if f.inFlightOp != "" {
		c.rightText(0, 2, "PENDING "+f.inFlightOp, pal.Amber, pal.Bg, vt.AttrBold)
	} else {
		c.rightText(0, 2, "IDLE", pal.Emerald, pal.Bg, 0)
	}
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)

	bodyH := max(2, c.h()-3)
	bodyC := c.sub(0, 2, c.w(), bodyH)
	split := bodyC.w() >= 82
	leftW := bodyC.w()
	if split {
		leftW = bodyC.w() * 54 / 100
		bodyC.vline(leftW, 0, bodyH, '│', pal.Border, pal.Bg)
	}
	f.drawEditor(bodyC.sub(0, 0, leftW, bodyH))
	if split {
		f.drawPreview(bodyC.sub(leftW+1, 0, bodyC.w()-leftW-1, bodyH))
	}

	if f.lastResult != "" {
		col := pal.Emerald
		if strings.HasPrefix(f.lastResult, "✗") {
			col = pal.Rose
		} else if strings.HasPrefix(f.lastResult, "!") || strings.HasPrefix(f.lastResult, "Cancelled") {
			col = pal.Amber
		}
		c.trunc(2, c.h()-2, c.w()-4, f.lastResult, col, pal.Bg, vt.AttrBold)
	}
	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}

func (f *hyperForm) drawEditor(c canvas) {
	pal := c.palette()
	labels := []string{"Target Pane", "Task Ref", "Max Retries", "Timeout (s)", "Priority", "Notify Done"}
	lblW := min(14, max(8, c.w()/3))
	valX := 3 + lblW + 1
	valW := max(6, c.w()-valX-2)

	start, end := scrollWindow(f.sel, hyperFormFields, c.h())
	y := 0
	for i := start; i < end && y < c.h(); i++ {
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
		switch i {
		case 0:
			drawInputField(c, valX, y, valW, f.paneBuf, "p-14", sel && f.editing, bg)
		case 1:
			drawInputField(c, valX, y, valW, f.taskBuf, "T-204", sel && f.editing, bg)
		case 2:
			drawInputField(c, valX, y, valW, f.retriesBuf, "0..10", sel && f.editing, bg)
		case 3:
			drawInputField(c, valX, y, valW, f.timeoutBuf, "5..600", sel && f.editing, bg)
		case 4:
			drawSegmented(c, valX, y, valW, []string{"P0", "P1", "P2"}, f.priority, bg)
		case 5:
			drawToggle(c, valX, y, f.notifyDone, bg)
		}
		y++
	}
}

func (f *hyperForm) drawPreview(c canvas) {
	pal := c.palette()
	c.trunc(1, 0, c.w()-2, "LIVE SPEC & VALIDATION", pal.TextDim, pal.Bg, vt.AttrBold)
	prios := []string{"P0", "P1", "P2"}
	lines := []string{
		"pane:     " + f.paneBuf.String(),
		"task:     " + f.taskBuf.String(),
		"retries:  " + f.retriesBuf.String(),
		"timeout:  " + f.timeoutBuf.String() + "s",
		"priority: " + prios[f.priority],
		fmt.Sprintf("notify:   %v", f.notifyDone),
	}
	y := 2
	for _, l := range lines {
		if y >= c.h() {
			break
		}
		c.trunc(1, y, c.w()-2, l, pal.Cyan, pal.Bg, 0)
		y++
	}
	y++
	if y < c.h() {
		if errMsg := f.validate(); errMsg != "" {
			c.trunc(1, y, c.w()-2, "✗ Invalid: "+errMsg, pal.Rose, pal.Bg, vt.AttrBold)
		} else {
			c.trunc(1, y, c.w()-2, "✓ Ready for idempotent dispatch", pal.Emerald, pal.Bg, 0)
		}
		y += 2
	}
	if len(f.durableErrs) > 0 && y < c.h() {
		c.trunc(1, y, c.w()-2, "DURABLE ERROR LOG", pal.Rose, pal.Bg, vt.AttrBold)
		y++
		for i := max(0, len(f.durableErrs)-3); i < len(f.durableErrs) && y < c.h(); i++ {
			c.trunc(1, y, c.w()-2, f.durableErrs[i], pal.TextDim, pal.Bg, 0)
			y++
		}
	}
}
