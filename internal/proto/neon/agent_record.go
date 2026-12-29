package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type traceToolStep struct {
	callID   string
	name     string
	args     string
	output   []string
	hint     string
	dur      string
	approved bool
	expanded bool
	ok       bool
}

type agentRecord struct {
	turnID      string
	taskTitle   string
	model       string
	tokensIn    int
	tokensOut   int
	cost        string
	displayMode int // 0=grouped, 1=emoji, 2=minimal, 3=hidden
	rawJSONL    bool
	sel         int
	scroll      int
	steps       []traceToolStep
}

func newAgentRecord() proto.Component {
	return &agentRecord{
		turnID:      "turn-042",
		taskTitle:   "T-204 Fix terminal resize deadlock in pane mux",
		model:       "anthropic/claude-opus-4.7",
		tokensIn:    14200,
		tokensOut:   3800,
		cost:        "$0.18",
		displayMode: 0,
		steps: []traceToolStep{
			{
				callID: "call_01",
				name:   "file_read",
				args:   "path=internal/mux/resize.go offset=1 limit=60",
				output: []string{
					"41: func (m *Multiplexer) Resize(id string, w, h int) {",
					"42:     m.mu.Lock() // held while acquiring session lock",
					"43:     defer m.mu.Unlock()",
					"44:     s.Resize(w, h)",
				},
				hint:     "Showing lines 1-60 of 184. Use offset=61 to continue.",
				dur:      "0.1s",
				expanded: true,
				ok:       true,
			},
			{
				callID: "call_02",
				name:   "grep",
				args:   "pattern=Snapshot\\( path=internal/mux",
				output: []string{
					"internal/mux/mux.go:118: snap := s.Snapshot()",
					"internal/mux/mux.go:204: return m.sessions[id].Snapshot()",
				},
				dur: "0.2s",
				ok:  true,
			},
			{
				callID: "call_03",
				name:   "file_edit",
				args:   "path=internal/mux/resize.go",
				output: []string{
					"- m.mu.Lock(); defer m.mu.Unlock(); s.Resize(w, h)",
					"+ s := m.lookup(id); if s != nil { s.Resize(w, h) }",
				},
				dur: "0.2s",
				ok:  true,
			},
			{
				callID:   "call_04",
				name:     "shell",
				args:     "command=\"go test -race ./internal/mux/...\"",
				output:   []string{"ok  bright/internal/mux  1.42s"},
				dur:      "1.4s",
				approved: true,
				ok:       true,
			},
		},
	}
}

func (r *agentRecord) Title() string { return "Tool Execution Trace" }
func (r *agentRecord) Blurb() string {
	return "Inspect one agent turn across all four tool display modes or raw JSONL events."
}
func (r *agentRecord) Kind() proto.Kind { return proto.KindRecord }

func (r *agentRecord) Hints() []proto.Hint {
	view := "formatted"
	if r.rawJSONL {
		view = "jsonl"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "step"},
		{Key: "enter/space", Label: "expand"},
		{Key: "m", Label: "mode:" + agentToolStyleName(r.displayMode)},
		{Key: "r", Label: "view:" + view},
		{Key: "e", Label: "expand all"},
	}
}

func (r *agentRecord) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if r.rawJSONL {
			r.rawJSONL = false
			return true
		}
		return false
	case "j", "down":
		if r.rawJSONL {
			r.scroll++
		} else if r.sel < len(r.steps)-1 {
			r.sel++
		}
		return true
	case "k", "up":
		if r.rawJSONL {
			if r.scroll > 0 {
				r.scroll--
			}
		} else if r.sel > 0 {
			r.sel--
		}
		return true
	case "enter", "space":
		if !r.rawJSONL && r.sel >= 0 && r.sel < len(r.steps) {
			r.steps[r.sel].expanded = !r.steps[r.sel].expanded
		}
		return true
	case "m":
		r.displayMode = (r.displayMode + 1) % 4
		return true
	case "r":
		r.rawJSONL = !r.rawJSONL
		r.scroll = 0
		return true
	case "e":
		allOpen := true
		for _, st := range r.steps {
			if !st.expanded {
				allOpen = false
				break
			}
		}
		for i := range r.steps {
			r.steps[i].expanded = !allOpen
		}
		return true
	}
	return false
}

func (r *agentRecord) Tick(time.Time) bool { return false }

func (r *agentRecord) Draw(s *render.Screen, rect render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, rect, pal, live)
	c.fill(pal.Bg)
	if c.w() < 12 || c.h() < 5 {
		c.trunc(0, 0, c.w(), r.turnID, pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Header summary
	x := c.badge(1, 0, 12, r.turnID, pal.Cyan, pal.SurfaceHi, true)
	modeTag := "mode:" + agentToolStyleName(r.displayMode)
	titleMax := max(8, c.w()-x-len(modeTag)-4)
	c.trunc(x+1, 0, titleMax, r.taskTitle, pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, modeTag, pal.Amber, pal.Bg, vt.AttrBold)

	y := 1
	if c.h() >= 8 {
		meta := fmt.Sprintf("%s · %s in / %s out · %s · 4 tool calls",
			r.model, fmtTokens(r.tokensIn), fmtTokens(r.tokensOut), r.cost)
		c.trunc(2, y, c.w()-4, meta, pal.TextDim, pal.Bg, 0)
		y++
		c.hline(1, y, c.w()-2, '─', pal.Border, pal.Bg)
		y++
	}

	bodyC := c.sub(0, y, c.w(), max(1, c.h()-y-1))
	if r.rawJSONL {
		r.drawJSONL(bodyC)
	} else {
		r.drawSteps(bodyC)
	}
	c.drawHintRow(c.h()-1, r.Hints(), pal.Surface)
}

func (r *agentRecord) drawJSONL(c canvas) {
	pal := c.palette()
	var lines []string
	for _, st := range r.steps {
		lines = append(lines,
			fmt.Sprintf(`{"type":"function_call","id":%q,"name":%q,"args":%q}`, st.callID, st.name, st.args),
			fmt.Sprintf(`{"type":"function_call_output","id":%q,"dur":%q,"lines":%d}`, st.callID, st.dur, len(st.output)),
		)
	}
	maxS := max(0, len(lines)-c.h())
	if r.scroll > maxS {
		r.scroll = maxS
	}
	for y := 0; y < c.h() && r.scroll+y < len(lines); y++ {
		bg := pal.Bg
		if y == 0 {
			c.cell(1, y, '▎', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, c.w()-4, lines[r.scroll+y], pal.Cyan, bg, 0)
	}
}

func (r *agentRecord) drawSteps(c canvas) {
	pal := c.palette()
	if r.displayMode == 3 {
		c.trunc(2, 1, c.w()-4, "Tool display is set to hidden. Assistant prose only:", pal.Muted, pal.Bg, vt.AttrItalic)
		c.trunc(2, 3, c.w()-4, "Removed mutex hold around session Resize; race detector passed in 1.42s.", pal.Text, pal.Bg, 0)
		if c.isLive() {
			c.cell(0, 1, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
		return
	}
	if r.displayMode == 2 {
		names := make([]string, 0, len(r.steps))
		for _, st := range r.steps {
			names = append(names, st.name)
		}
		bg := c.focusBG()
		c.fillRect(1, 1, c.w()-2, 1, ' ', pal.Text, bg, 0)
		c.cell(1, 1, '›', c.focusFG(), bg, vt.AttrBold)
		c.trunc(3, 1, c.w()-5, fmt.Sprintf("minimal summary: %d calls (%s) · total 1.9s", len(r.steps), strings.Join(names, " · ")), pal.Text, bg, vt.AttrBold)
		c.trunc(3, 3, c.w()-5, "Press m to switch back to grouped or emoji tool display.", pal.TextDim, pal.Bg, 0)
		return
	}

	y := 0
	for i, st := range r.steps {
		if y >= c.h() {
			break
		}
		sel := i == r.sel
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '›', c.focusFG(), bg, vt.AttrBold)
		}
		caret := "▸"
		if st.expanded {
			caret = "▾"
		}
		prefix := caret + " "
		prefCol := pal.TextDim
		if r.displayMode == 1 {
			prefix = "✓ "
			prefCol = pal.Emerald
		} else if i == len(r.steps)-1 {
			prefix = "└ " + caret + " "
			prefCol = pal.Emerald
		} else {
			prefix = "├ " + caret + " "
			prefCol = pal.Emerald
		}
		x := c.text(3, y, c.w()-4, prefix, prefCol, bg, vt.AttrBold)
		x = c.text(x, y, c.w()-x, st.name, pal.Amber, bg, vt.AttrBold)
		if st.approved && c.w() >= 55 {
			x = c.text(x, y, c.w()-x, " [approved]", pal.Cyan, bg, 0)
		}
		x = c.text(x, y, c.w()-x, "  ", pal.Muted, bg, 0)
		c.trunc(x, y, max(1, c.w()-x-8), st.args, pal.TextDim, bg, 0)
		c.rightText(y, 2, st.dur, pal.Muted, bg, 0)
		y++

		if st.expanded {
			for _, line := range st.output {
				if y >= c.h() {
					break
				}
				col := pal.Text
				if strings.HasPrefix(line, "+") {
					col = pal.Emerald
				} else if strings.HasPrefix(line, "-") {
					col = pal.Rose
				}
				c.text(5, y, 2, "│ ", pal.Border, pal.Bg, 0)
				c.trunc(7, y, c.w()-9, line, col, pal.Bg, 0)
				y++
			}
			if st.hint != "" && y < c.h() {
				c.text(5, y, 2, "╰ ", pal.Border, pal.Bg, 0)
				c.trunc(7, y, c.w()-9, st.hint, pal.Muted, pal.Bg, vt.AttrItalic)
				y++
			}
		}
	}
}
