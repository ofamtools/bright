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

type shellApproval struct {
	command string
	cwd     string
	risk    string
	reason  string
	timeout string
}

type slashEntry struct {
	cmd  string
	desc string
}

type agentOverlay struct {
	mode       int // 0=backdrop, 1=approval gate, 2=slash palette
	queue      []shellApproval
	choice     int // 0=allow once, 1=allow session, 2=deny
	cached     []string
	log        []string
	slashBuf   *textedit.Buffer
	slashSel   int
	slashItems []slashEntry
}

func newAgentOverlay() proto.Component {
	return &agentOverlay{
		mode: 1,
		queue: []shellApproval{
			{
				command: "git checkout -b fix/pane-scroll && go test -race ./internal/mux/...",
				cwd:     "~/proj/bright",
				risk:    "writes branch",
				reason:  "Verify resize fix on isolated branch before review",
				timeout: "60s",
			},
			{
				command: "gh pr checks 418 --watch",
				cwd:     "~/proj/bright",
				risk:    "network",
				reason:  "Watch CI checks on PR #418",
				timeout: "120s",
			},
			{
				command: "rm -rf /tmp/bright-trace-old && go vet ./...",
				cwd:     "~/proj/bright",
				risk:    "destructive",
				reason:  "Clear stale trace files and run static vet",
				timeout: "30s",
			},
		},
		slashBuf: textedit.New(""),
		slashItems: []slashEntry{
			{cmd: "/model anthropic/claude-opus-4.7", desc: "Switch to Claude Opus 4.7"},
			{cmd: "/model google/gemini-4-neon", desc: "Switch to Gemini 4 Neon"},
			{cmd: "/model openai/gpt-5.4-codex", desc: "Switch to GPT-5.4 Codex"},
			{cmd: "/compact", desc: "Summarize older turns to free context"},
			{cmd: "/session", desc: "Inspect JSONL path, tokens, and spend"},
			{cmd: "/export", desc: "Save current transcript as Markdown"},
			{cmd: "/new", desc: "Start a fresh JSONL session"},
		},
		log: []string{
			"pane p-14 paused awaiting shell tool approval",
		},
	}
}

func (o *agentOverlay) Title() string { return "Shell Approval & Slash Palette" }
func (o *agentOverlay) Blurb() string {
	return "Chained shell-tool confirmation gate with session caching plus a filterable /command picker."
}
func (o *agentOverlay) Kind() proto.Kind { return proto.KindOverlay }

func (o *agentOverlay) Hints() []proto.Hint {
	switch o.mode {
	case 1:
		return []proto.Hint{
			{Key: "left/right", Label: "choice"},
			{Key: "y/a/n", Label: "once/session/deny"},
			{Key: "enter", Label: "confirm"},
			{Key: "/", Label: "slash picker"},
			{Key: "esc", Label: "dismiss"},
		}
	case 2:
		return []proto.Hint{
			{Key: "type", Label: "filter"},
			{Key: "up/down", Label: "pick"},
			{Key: "enter", Label: "run"},
			{Key: "esc", Label: "close"},
		}
	default:
		return []proto.Hint{
			{Key: "o", Label: "open approval"},
			{Key: "/", Label: "slash picker"},
			{Key: "r", Label: "reset queue"},
		}
	}
}

func (o *agentOverlay) filteredSlash() []slashEntry {
	q := strings.ToLower(strings.TrimSpace(o.slashBuf.String()))
	var out []slashEntry
	for _, it := range o.slashItems {
		if q == "" || strings.Contains(strings.ToLower(it.cmd+" "+it.desc), q) {
			out = append(out, it)
		}
	}
	return out
}

func (o *agentOverlay) Handle(k keymap.Key) bool {
	if o.mode == 2 {
		switch k.Name {
		case "esc":
			o.mode = 0
			o.slashBuf.Clear()
			o.slashSel = 0
			return true
		case "up", "ctrl+p":
			if o.slashSel > 0 {
				o.slashSel--
			}
			return true
		case "down", "ctrl+n":
			items := o.filteredSlash()
			if o.slashSel < len(items)-1 {
				o.slashSel++
			}
			return true
		case "enter":
			items := o.filteredSlash()
			if o.slashSel >= 0 && o.slashSel < len(items) {
				o.log = append(o.log, "ran "+items[o.slashSel].cmd)
			}
			o.mode = 0
			o.slashBuf.Clear()
			o.slashSel = 0
			return true
		default:
			if o.slashBuf.HandleReadline(k) {
				o.slashSel = 0
				return true
			}
			return false
		}
	}

	if o.mode == 1 {
		switch k.Name {
		case "esc":
			o.mode = 0
			return true
		case "left", "h":
			o.choice = (o.choice + 2) % 3
			return true
		case "right", "l", "tab":
			o.choice = (o.choice + 1) % 3
			return true
		case "y":
			o.decide(0)
			return true
		case "a":
			o.decide(1)
			return true
		case "n":
			o.decide(2)
			return true
		case "enter":
			o.decide(o.choice)
			return true
		case "/":
			o.mode = 2
			o.slashBuf.Clear()
			o.slashSel = 0
			return true
		}
		return false
	}

	// Backdrop mode
	switch k.Name {
	case "esc":
		return false
	case "o", "enter":
		if len(o.queue) == 0 {
			o.refillQueue()
		}
		o.mode = 1
		return true
	case "/":
		o.mode = 2
		o.slashBuf.Clear()
		o.slashSel = 0
		return true
	case "r":
		o.refillQueue()
		o.mode = 1
		return true
	}
	return false
}

func (o *agentOverlay) decide(action int) {
	if len(o.queue) == 0 {
		o.mode = 0
		return
	}
	cur := o.queue[0]
	o.queue = o.queue[1:]
	switch action {
	case 0:
		o.log = append(o.log, "✓ allowed once: "+truncStr(cur.command, 48))
	case 1:
		prefix := strings.Fields(cur.command)[0]
		o.cached = append(o.cached, prefix)
		o.log = append(o.log, "✓ allowed for session ("+prefix+"*): "+truncStr(cur.command, 36))
	default:
		o.log = append(o.log, "✗ denied: "+truncStr(cur.command, 48))
	}
	o.choice = 0
	if len(o.queue) == 0 {
		o.mode = 0
	}
}

func (o *agentOverlay) refillQueue() {
	fresh := newAgentOverlay().(*agentOverlay)
	o.queue = fresh.queue
	o.choice = 0
}

func (o *agentOverlay) Tick(time.Time) bool { return false }

func (o *agentOverlay) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 12 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Approval", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Backdrop: underlying agent session transcript
	dimAttr := vt.AttrDim
	fg := pal.TextDim
	if o.mode == 0 {
		dimAttr = 0
		fg = pal.Text
	}
	c.trunc(2, 0, c.w()-4, "Agent Session · fix-pane-resize-race.jsonl", fg, pal.Bg, vt.AttrBold|dimAttr)
	if o.mode == 0 && live {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)

	y := 2
	if len(o.cached) > 0 && y < c.h()-2 {
		c.trunc(2, y, c.w()-4, "Session-approved prefixes: "+strings.Join(o.cached, ", "), pal.Cyan, pal.Bg, dimAttr)
		y++
	}
	pendingMsg := fmt.Sprintf("Pending shell approvals: %d  (press o to review, / for slash picker)", len(o.queue))
	if y < c.h()-2 {
		c.trunc(2, y, c.w()-4, pendingMsg, pal.Amber, pal.Bg, dimAttr)
		y += 2
	}
	for i := max(0, len(o.log)-(c.h()-y-2)); i < len(o.log) && y < c.h()-1; i++ {
		line := o.log[i]
		col := pal.TextDim
		if strings.HasPrefix(line, "✓") {
			col = pal.Emerald
		} else if strings.HasPrefix(line, "✗") {
			col = pal.Rose
		}
		c.trunc(2, y, c.w()-4, line, col, pal.Bg, dimAttr)
		y++
	}

	if o.mode == 1 && len(o.queue) > 0 {
		o.drawApprovalModal(c)
	} else if o.mode == 2 {
		o.drawSlashModal(c)
	}

	c.drawHintRow(c.h()-1, o.Hints(), pal.Surface)
}

func (o *agentOverlay) drawApprovalModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 72)
	mh := min(c.h()-3, 9)
	if mw < 18 || mh < 5 {
		return
	}
	mx := (c.w() - mw) / 2
	my := max(1, (c.h()-1-mh)/2)

	modal := c.sub(mx, my, mw, mh)
	modal.box(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)

	cur := o.queue[0]
	modal.text(2, 1, modal.w()-4, "Run shell command?", pal.Amber, pal.Surface, vt.AttrBold)
	modal.rightText(1, 2, fmt.Sprintf("1 of %d · %s", len(o.queue), cur.risk), pal.Rose, pal.Surface, 0)

	y := 3
	if modal.h() < 8 {
		y = 2
	}
	modal.fillRect(2, y, modal.w()-4, 1, ' ', pal.Text, pal.Bg, 0)
	modal.trunc(3, y, modal.w()-6, "$ "+cur.command, pal.Text, pal.Bg, vt.AttrBold)
	y++

	if y < modal.h()-2 {
		modal.trunc(2, y, modal.w()-4, cur.reason, pal.TextDim, pal.Surface, 0)
		y++
	}
	if y < modal.h()-2 {
		modal.trunc(2, y, modal.w()-4, fmt.Sprintf("cwd %s  ·  timeout %s", cur.cwd, cur.timeout), pal.Muted, pal.Surface, 0)
	}

	by := modal.h() - 2
	opts := []string{"Allow once (y)", "Session cache (a)", "Deny (n)"}
	bx := 2
	for i, label := range opts {
		if bx >= modal.w()-2 {
			break
		}
		if i == o.choice {
			bx = modal.badge(bx, by, modal.w()-bx-2, label, pal.Text, modal.focusBG(), true)
		} else {
			bx = modal.badge(bx, by, modal.w()-bx-2, label, pal.TextDim, pal.Bg, false)
		}
		bx++
	}
}

func (o *agentOverlay) drawSlashModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 66)
	mh := min(c.h()-3, 13)
	if mw < 18 || mh < 5 {
		return
	}
	mx := (c.w() - mw) / 2
	my := max(1, (c.h()-1-mh)/2)

	modal := c.sub(mx, my, mw, mh)
	modal.box(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)
	modal.text(2, 1, 2, "/", c.focusFG(), pal.Surface, vt.AttrBold)
	drawInputField(modal, 4, 1, max(1, modal.w()-6), o.slashBuf, "type a slash command or model…", true, pal.Surface)
	modal.hline(1, 2, modal.w()-2, '─', pal.Border, pal.Surface)

	items := o.filteredSlash()
	avail := max(1, modal.h()-4)
	if len(items) == 0 {
		modal.trunc(2, 3, modal.w()-4, "No commands match "+o.slashBuf.String(), pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	start, end := scrollWindow(o.slashSel, len(items), avail)
	y := 3
	for i := start; i < end; i++ {
		it := items[i]
		sel := i == o.slashSel
		bg := pal.Surface
		if sel {
			bg = modal.focusBG()
		}
		modal.fillRect(1, y, modal.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			modal.cell(1, y, '›', modal.focusFG(), bg, vt.AttrBold)
		}
		cmdW := min(32, modal.w()/2)
		modal.trunc(3, y, cmdW, it.cmd, pal.Cyan, bg, vt.AttrBold)
		if modal.w() > cmdW+8 {
			modal.trunc(4+cmdW, y, modal.w()-cmdW-6, it.desc, pal.TextDim, bg, 0)
		}
		y++
	}
}
