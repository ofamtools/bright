package opus

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// setupRow is one question: a section title, a checkbox, a choice or a text.
type setupRow struct {
	section string
	name    string
	about   string
	on      bool
	preset  bool // the default for a checkbox
	options []string
	pick    int
	text    *input
}

type agentSetup struct {
	rows    []setupRow
	at      cursor
	tried   bool
	created bool
}

const setupSubmit = "Create agent"

func newAgentSetup() proto.Component {
	name, wait := newInput("pr-shepherd"), newInput("Working")
	check := func(name, about string, on bool) setupRow {
		return setupRow{name: name, about: about, on: on, preset: on}
	}
	s := &agentSetup{rows: []setupRow{
		{name: "Name", about: "words-with-dashes", text: &name},
		{section: "Tools"},
		check("Read files", "with an offset and a limit", true),
		check("Edit files", "search and replace, checked first", true),
		check("Search code", "by pattern, over the whole project", true),
		check("Run commands", "asks you before each one", true),
		check("Browse the web", "search results and page text", false),
		check("Spawn agents", "hand a task to another pane", false),
		{section: "Session"},
		check("Keep the log", "append-only, so a session can resume", true),
		check("Approve writes", "ask before a file changes, too", false),
		check("Compact", "summarise when the context fills", false),
		{section: "Look"},
		{name: "Tool calls", options: toolDisplays},
		{name: "Prompt", options: inputStyles},
		{name: "Loader", options: loaderStyles},
		{name: "Loader text", text: &wait},
		{name: setupSubmit},
	}}
	return newComponent(proto.KindForm, "Agent setup",
		"The checklist that comes before a new agent: sensible defaults are already on. Change the look and watch the preview.", s)
}

func (s *agentSetup) row() *setupRow { return &s.rows[s.at.at()] }

func (s *agentSetup) step(by int) {
	i := s.at.at()
	for {
		i += by
		if i < 0 || i >= len(s.rows) {
			return
		}
		if s.rows[i].section == "" {
			s.at.set(i)
			return
		}
	}
}

func (s *agentSetup) hints() []proto.Hint {
	if s.created {
		return keys("enter", "set up another", "esc", "back to the form")
	}
	move := keys("up/down", "move")
	switch r := s.row(); {
	case r.text != nil:
		return append(move, keys("type", "edit", "ctrl+s", "create")...)
	case r.options != nil:
		return append(move, keys("left/right", "change", "ctrl+s", "create")...)
	case r.name == setupSubmit:
		return append(move, keys("enter", "create")...)
	}
	return append(move, keys("space", "turn on or off", "d", "defaults", "ctrl+s", "create")...)
}

func (s *agentSetup) problem() string {
	name := s.rows[0].text.value()
	switch {
	case name == "":
		return "Give the agent a name."
	case strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") != "":
		return "Use a-z, 0-9 and dashes."
	}
	return ""
}

func (s *agentSetup) tools() int {
	n := 0
	section := ""
	for _, r := range s.rows {
		if r.section != "" {
			section = r.section
		}
		if section == "Tools" && r.on {
			n++
		}
	}
	return n
}

func (s *agentSetup) submit() {
	s.tried = true
	if s.problem() != "" {
		s.at.set(0)
		return
	}
	s.created = true
}

func (s *agentSetup) handle(k keymap.Key) bool {
	if s.created {
		if k.Name == "enter" {
			s.rows[0].text.set("")
			s.at.set(0)
			s.tried = false
		}
		s.created = k.Name != "enter" && k.Name != "esc"
		return true
	}
	r := s.row()
	switch k.Name {
	case "up", "backtab":
		s.step(-1)
		return true
	case "down", "tab":
		s.step(1)
		return true
	case "ctrl+s":
		s.submit()
		return true
	case "esc":
		return false
	}
	if r.text != nil {
		if k.Name == "enter" {
			s.step(1)
			return true
		}
		return r.text.handle(k)
	}
	switch k.Name {
	case "j":
		s.step(1)
	case "k":
		s.step(-1)
	case "d":
		for i := range s.rows {
			s.rows[i].on = s.rows[i].preset
		}
	case "left", "h":
		if r.options != nil {
			r.pick = (r.pick + len(r.options) - 1) % len(r.options)
		}
	case "right", "l", "space", "enter":
		switch {
		case r.options != nil:
			r.pick = (r.pick + 1) % len(r.options)
		case r.name == setupSubmit:
			if k.Name == "enter" || k.Name == "space" {
				s.submit()
			}
		case k.Name == "space" || k.Name == "enter":
			r.on = !r.on
		}
	default:
		return false
	}
	return true
}

func (s *agentSetup) choice(name string) string {
	for _, r := range s.rows {
		if r.name == name {
			return r.options[r.pick]
		}
	}
	return ""
}

func (s *agentSetup) draw(c canvas, p render.Palette) {
	c = c.inset(min(2, c.w()/12), 0)
	if s.created {
		s.drawCreated(c, p)
		return
	}
	left := c
	if c.w() >= 100 {
		left = c.sub(0, 0, 62, c.h())
		s.drawPreview(c.sub(66, 3, c.w()-66, c.h()-3), p)
	}
	left.spans(0, 1, left.w(), bo("New agent", p.Text), tx("   defaults are already on", p.Muted))
	s.drawRows(left.sub(0, 3, left.w(), left.h()-3), p)
}

func (s *agentSetup) drawRows(c canvas, p render.Palette) {
	// Sections take a blank line and a title; the submit row takes a blank line.
	top := make([]int, len(s.rows))
	n := 0
	for i, r := range s.rows {
		if r.section != "" || r.name == setupSubmit {
			n++
		}
		top[i] = n
		n++
	}
	from, to := s.at.windowAt(top[s.at.at()], n, c.h())
	for i, r := range s.rows {
		y := top[i] - from
		if top[i] < from || top[i] >= to {
			continue
		}
		if r.section != "" {
			c.bold(0, y, r.section, p.Accent)
			continue
		}
		here := i == s.at.at()
		row := c.sub(0, y, c.w(), 1)
		if here {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▌', p.Focus, 0)
		}
		s.drawRow(row, i, here, p)
	}
}

func (s *agentSetup) drawRow(c canvas, i int, here bool, p render.Palette) {
	const valueX = 20
	r := s.rows[i]
	switch {
	case r.name == setupSubmit:
		c.bold(2, 0, "⏎ "+setupSubmit, p.Emerald)
		c.text(valueX, 0, fmt.Sprintf("%d tools", s.tools()), p.Muted)
	case r.text != nil:
		c.text(2, 0, r.name, p.TextDim)
		if !here {
			c = c.quiet()
		}
		r.text.draw(c, valueX, 0, 22, "required", p)
		note, fg := r.about, p.Muted
		if i == 0 && s.problem() != "" && (s.tried || !r.text.empty()) {
			note, fg = s.problem(), p.Rose
		}
		if note != "" && width(r.text.value()) < 14 {
			c.put(valueX+16, 0, c.w()-valueX-16, note, fg, 0)
		}
	case r.options != nil:
		c.text(2, 0, r.name, p.TextDim)
		x := valueX
		for j, o := range r.options {
			fg := p.Muted
			if j == r.pick {
				fg = p.Text
				c.text(x, 0, "●", p.Accent)
			} else {
				c.text(x, 0, "○", p.Muted)
			}
			x = c.put(x+2, 0, 10, o, fg, 0) + 2
		}
	default:
		mark, fg := tx("○", p.Muted), p.Muted
		if r.on {
			mark, fg = tx("●", p.Emerald), p.Text
		}
		c.spans(2, 0, 2, mark)
		c.put(4, 0, valueX-5, r.name, fg, 0)
		c.put(valueX, 0, c.w()-valueX-2, r.about, p.Muted, 0)
		if r.on != r.preset {
			c.text(c.w()-1, 0, "*", p.Amber)
		}
	}
}

// drawPreview prints a few lines of the agent as it would look.
func (s *agentSetup) drawPreview(c canvas, p render.Palette) {
	c.text(0, 0, "Preview", p.Muted)
	box := c.sub(0, 2, c.w(), min(c.h()-3, 20))
	box.fill(mix(p.Surface, p.Bg, 30))
	name := s.rows[0].text.value()
	if name == "" {
		name = "(no name)"
	}
	lines := []line{{}, {indent: 2, spans: []span{bo(name, p.Accent), tx(fmt.Sprintf("  %d tools", s.tools()), p.Muted)}}, {}}
	lines = append(lines, userLines("is #222 ready to merge?", box.w(), p)...)
	lines = append(lines, line{})
	calls := []call{
		{tool: "shell", arg: "gh pr checks 222", result: "3 passed", ms: 900, state: callDone},
		{tool: "read", arg: "signals/extractor.go", result: "302 lines", ms: 200, state: callDone},
	}
	lines = append(lines, callLines(calls, s.choice("Tool calls"), 0, p)...)
	if s.choice("Tool calls") != "hidden" {
		lines = append(lines, line{})
	}
	wait := ""
	for _, r := range s.rows {
		if r.name == "Loader text" {
			wait = r.text.value()
		}
	}
	lines = append(lines, line{indent: 2, spans: loader(s.choice("Loader"), wait, 4, p)}, line{})
	for y, l := range lines {
		l.draw(box, y, p)
	}
	style := s.choice("Prompt")
	drawPrompt(box.sub(0, len(lines), box.w(), promptHeight(style)).quiet(), style, newInput(""), "Reply…", p)
}

func (s *agentSetup) drawCreated(c canvas, p render.Palette) {
	c.spans(0, 1, c.w(), bo("✓ ", p.Emerald), bo(s.rows[0].text.value(), p.Text), tx(" is ready", p.Text))
	y := 3
	for _, r := range s.rows {
		if !r.on || y >= c.h()-3 {
			continue
		}
		branch := "├ "
		c.spans(2, y, c.w()-2, tx(branch, p.Border), tx(r.name, p.TextDim))
		y++
	}
	c.spans(2, y, c.w()-2, tx("└ ", p.Border), tx(strings.Join([]string{s.choice("Tool calls"), s.choice("Prompt"), s.choice("Loader")}, " · "), p.Muted))
	c.spans(0, y+2, c.w(), tx("Start it from any pane with ", p.Muted), tx("bright pane spawn --agent "+s.rows[0].text.value(), p.Cyan))
}
