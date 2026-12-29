package opus

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// line is one row of a transcript. A band row sits on the input background.
type line struct {
	spans  []span
	indent int
	band   bool
}

func (l line) draw(c canvas, y int, p render.Palette) {
	if l.band {
		c.wash(0, y, c.w(), 1, p.SurfaceHi)
	}
	c.spans(l.indent, y, c.w()-l.indent, l.spans...)
}

type callState int

const (
	callRunning callState = iota
	callDone
	callFailed
	callDeclined
)

// call is one tool call: what ran, on what, and what came back.
type call struct {
	tool   string
	arg    string
	result string
	output []string
	ms     int
	state  callState
}

// The four ways to show tool calls, from everything to nothing.
var toolDisplays = []string{"grouped", "emoji", "minimal", "hidden"}

var toolLabels = map[string]string{
	"read": "Read", "edit": "Edit", "write": "Write", "grep": "Search", "glob": "Find", "shell": "Run", "web": "Web", "agent": "Spawn",
}

func toolColor(tool string, p render.Palette) vt.Color {
	switch tool {
	case "read", "glob":
		return p.Cyan
	case "grep", "web":
		return p.Blue
	case "edit", "write":
		return p.Violet
	case "shell":
		return p.Amber
	}
	return p.Emerald
}

func callMark(c call, frame int, p render.Palette) span {
	switch c.state {
	case callRunning:
		return tx(spinner(frame), p.Amber)
	case callFailed:
		return bo("✗", p.Rose)
	case callDeclined:
		return tx("⊘", p.Muted)
	}
	return tx("✓", p.Emerald)
}

func seconds(ms int) string {
	switch {
	case ms == 0:
		return "–"
	case ms < 100:
		return "<0.1s"
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// column is the readable measure this set prints in, at the left of the screen.
func column(c canvas) canvas {
	margin := min(2, c.w()/12)
	return c.sub(margin, 0, min(c.w()-2*margin, 104), c.h())
}

func tokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

// callLines shows a run of consecutive calls in one of the tool displays.
func callLines(calls []call, display string, frame int, p render.Palette) []line {
	var out []line
	switch display {
	case "hidden":
	case "minimal":
		out = append(out, line{indent: 2, spans: callSummary(calls, frame, p)})
	case "emoji":
		for _, c := range calls {
			head := []span{tx("⚡ ", p.Amber), tx(c.tool+" ", p.TextDim), tx(c.arg, p.Muted)}
			if c.state != callRunning {
				head = []span{callMark(c, frame, p), tx("  "+c.tool+" ", p.TextDim), tx(c.arg, p.Muted), tx(" ("+seconds(c.ms)+")", p.Muted)}
			}
			out = append(out, line{indent: 2, spans: head})
		}
	default:
		for i, c := range calls {
			if i == 0 || calls[i-1].tool != c.tool {
				out = append(out, line{indent: 2, spans: []span{bo("● ", toolColor(c.tool, p)), bo(toolLabels[c.tool], p.Text)}})
			}
			branch := "├ "
			if i == len(calls)-1 || calls[i+1].tool != c.tool {
				branch = "└ "
			}
			row := []span{tx(branch, p.Muted), tx(c.arg, p.TextDim)}
			switch c.state {
			case callRunning:
				row = append(row, tx("  "+spinner(frame), p.Amber))
			case callFailed:
				row = append(row, tx("  "+c.result, p.Rose))
			default:
				row = append(row, tx("  "+c.result, p.Muted))
			}
			out = append(out, line{indent: 4, spans: row})
		}
	}
	return out
}

// callSummary aggregates calls into one sentence: "Read 3, searched 1 · 1.2s".
func callSummary(calls []call, frame int, p render.Palette) []span {
	verbs := map[string]string{"read": "read", "edit": "edited", "write": "wrote", "grep": "searched", "glob": "found", "shell": "ran", "web": "browsed", "agent": "spawned"}
	var order []string
	count := map[string]int{}
	ms, failed, running := 0, 0, false
	for _, c := range calls {
		if count[c.tool]++; count[c.tool] == 1 {
			order = append(order, c.tool)
		}
		ms += c.ms
		if c.state == callFailed {
			failed++
		}
		running = running || c.state == callRunning
	}
	mark := tx("✓ ", p.Emerald)
	if running {
		mark = tx(spinner(frame)+" ", p.Amber)
	} else if failed > 0 {
		mark = tx("✗ ", p.Rose)
	}
	out := []span{mark}
	for i, tool := range order {
		if i > 0 {
			out = append(out, tx(" · ", p.Muted))
		}
		out = append(out, tx(verbs[tool]+" ", p.TextDim), tx(fmt.Sprint(count[tool]), toolColor(tool, p)))
	}
	if failed > 0 {
		out = append(out, tx(fmt.Sprintf(" · %d failed", failed), p.Rose))
	}
	return append(out, tx("  "+seconds(ms), p.Muted))
}

// prose styles `code` inside one already wrapped line.
func prose(s string, p render.Palette) []span {
	var out []span
	for i, part := range strings.Split(s, "`") {
		if part == "" {
			continue
		}
		if i%2 == 1 {
			out = append(out, tx(part, p.Cyan))
		} else {
			out = append(out, tx(part, p.Text))
		}
	}
	return out
}

// proseLines wraps agent text and marks its first line.
func proseLines(s string, w int, p render.Palette) []line {
	var out []line
	for _, l := range wrap(s, w-4) {
		out = append(out, line{indent: 2, spans: prose(l, p)})
	}
	return out
}

func userLines(s string, w int, p render.Palette) []line {
	var out []line
	for i, l := range wrap(s, w-6) {
		mark := tx("  ", p.Muted)
		if i == 0 {
			mark = bo("› ", p.Emerald)
		}
		out = append(out, line{indent: 2, band: true, spans: []span{mark, tx(l, p.Text)}})
	}
	return out
}

var inputStyles = []string{"block", "bordered", "plain"}

// promptHeight is the number of rows drawPrompt needs for a style.
func promptHeight(style string) int {
	if style == "plain" {
		return 1
	}
	return 3
}

// drawPrompt shows the input line in one of the three input styles.
func drawPrompt(c canvas, style string, in input, placeholder string, p render.Palette) {
	y := 0
	mark := bo("›", p.Focus)
	switch style {
	case "block":
		c.fill(p.SurfaceHi)
		y = 1
	case "bordered":
		c.hline(0, 0, c.w(), '─', p.Border)
		c.hline(0, 2, c.w(), '─', p.Border)
		y = 1
	default:
		mark = bo(">", p.Focus)
	}
	if !c.isOn() {
		mark.fg = p.TextDim
	}
	if c.h() < 3 {
		y = 0
	}
	c.spans(2, y, 2, mark)
	in.draw(c, 4, y, c.w()-6, placeholder, p)
}

var loaderStyles = []string{"spinner", "gradient", "minimal"}

// loader animates text while the model is silent.
func loader(style, text string, frame int, p render.Palette) []span {
	switch style {
	case "gradient":
		var out []span
		runes := []rune(text)
		at := frame % (len(runes) + 8)
		for i, r := range runes {
			d := max(at-i, i-at)
			out = append(out, tx(string(r), mix(p.Accent, p.Muted, min(d*25, 100))))
		}
		return out
	case "minimal":
		return []span{tx(text, p.TextDim), tx(strings.Repeat("·", frame/4%4), p.TextDim)}
	}
	return []span{tx(spinner(frame)+" ", p.Accent), tx(text, p.TextDim)}
}

func bannerLines(model string, p render.Palette) []line {
	return []line{
		{indent: 2, spans: []span{bo("█▄▄ █▀█ █ █▀▀ █ █ ▀█▀", p.Accent)}},
		{indent: 2, spans: []span{bo("█▄█ █▀▄ █ █▄█ █▀█  █ ", mix(p.Accent, p.Bg, 35))}},
		{},
		{indent: 2, spans: []span{tx("model  ", p.Muted), tx(model, p.Cyan), tx("   /model to change", p.Muted)}},
		{indent: 2, spans: []span{tx("where  ", p.Muted), tx("~/proj/bright", p.TextDim), tx("   on ", p.Muted), tx("feat/worktree-cleanup", p.TextDim)}},
	}
}

func next(options []string, current string) string {
	for i, o := range options {
		if o == current {
			return options[(i+1)%len(options)]
		}
	}
	return options[0]
}
