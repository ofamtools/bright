package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

type slashCommand struct{ name, desc string }

var slashCommands = []slashCommand{
	{"/model", "switch model"},
	{"/new", "start a fresh conversation"},
	{"/help", "list available commands"},
	{"/compact", "summarise older messages"},
	{"/session", "show session metadata and token usage"},
	{"/export", "save the conversation as Markdown"},
}

// agentOverlay is a prompt whose menus open inline above it: the slash command
// list, the model picker, and the shell approval question.
type agentOverlay struct {
	in      *line
	sel     sel
	model   string
	picking bool
	asking  string
	notes   []row
	cleared bool
}

func newAgentOverlay() *agentOverlay {
	return &agentOverlay{in: newLine("/", 80), model: agentModels[0]}
}

func (a *agentOverlay) menu() []slashCommand {
	q := a.in.text()
	if a.picking || !strings.HasPrefix(q, "/") || strings.Contains(q, " ") {
		return nil
	}
	var out []slashCommand
	for _, c := range slashCommands {
		if strings.HasPrefix(c.name, q) {
			out = append(out, c)
		}
	}
	return out
}

func (a *agentOverlay) models() []string {
	var out []string
	for _, m := range agentModels {
		if matches(a.in.text(), m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *agentOverlay) menuOpen() bool {
	return !a.picking && strings.HasPrefix(a.in.text(), "/") && !strings.Contains(a.in.text(), " ")
}

func (a *agentOverlay) hints() []proto.Hint {
	switch {
	case a.asking != "":
		return hints("y", "run it", "n/esc", "decline")
	case a.picking:
		return hints("up/down", "move", "type", "filter models", "enter", "use model", "esc", "cancel")
	case a.menuOpen():
		return hints("up/down", "move", "type", "narrow", "enter", "run command", "esc", "close")
	case a.in.empty():
		return hints("/", "commands", "!", "shell command", "type", "message")
	}
	return hints("type", "message", "enter", "send", "esc", "clear")
}

func (a *agentOverlay) note(parts ...string) {
	r := row{{"  ", 0, 0}}
	for _, s := range parts {
		r = append(r, seg{s: s})
	}
	a.notes = append(a.notes, r)
}

func (a *agentOverlay) run(cmd string) {
	a.in.clear()
	switch cmd {
	case "/model":
		a.picking = true
		a.sel.set(0, 1)
		return
	case "/new":
		a.notes, a.cleared = nil, true
		a.note("✓", " new session")
	case "/help":
		for _, c := range slashCommands {
			a.note(fit(c.name, 10), c.desc)
		}
	case "/compact":
		a.note("✓", " compacted 18.4k tokens to 3.1k")
	case "/session":
		a.note("session", " 2026-12-21T09-14.jsonl · 18 messages · 41.2k tokens · $0.31")
	case "/export":
		a.note("✓", " saved bright-session.md")
	}
}

func (a *agentOverlay) handle(k keymap.Key) bool {
	if a.asking != "" {
		if k.Name == "y" {
			a.note("$ "+a.asking, "")
			a.note("", "exit 0 · 1.2s")
		} else {
			a.note("declined", " "+a.asking)
		}
		a.asking = ""
		return true
	}
	n := len(a.menu())
	if a.picking {
		n = len(a.models())
	}
	switch k.Name {
	case "up", "down":
		a.sel.move(step(k, false), n)
	case "esc":
		switch {
		case a.picking:
			a.picking = false
			a.in.clear()
		case !a.in.empty():
			a.in.clear()
		default:
			return false
		}
	case "enter", "tab":
		text := strings.TrimSpace(a.in.text())
		switch {
		case a.picking:
			if n > 0 {
				a.model = a.models()[a.sel.at()]
				a.picking = false
				a.in.clear()
				a.note("✓", " model set to "+a.model)
			}
		case a.menuOpen():
			if n > 0 {
				a.run(a.menu()[a.sel.at()].name)
			}
		case k.Name == "tab" || text == "":
		case strings.HasPrefix(text, "!") && len(text) > 1:
			a.asking = strings.TrimSpace(text[1:])
			a.in.clear()
		default:
			a.note("›", " "+text)
			a.note("", "This demo answers /commands and !shell only.")
			a.in.clear()
		}
	default:
		if !a.in.handle(k) {
			return false
		}
		a.sel.set(0, 1)
	}
	return true
}

func (a *agentOverlay) tick(time.Time) bool { return false }

func (a *agentOverlay) draw(p pen) {
	c := p.c()
	rows := agentBanner(c, a.model, false, p.w())
	if !a.cleared {
		b := playback{t: agentTurns()[0], calls: 4, chars: 1000, state: playDone}
		rows = append(rows, b.rows(c, p.w(), 2, 0, 0)...)
	}
	for _, n := range a.notes {
		r := row{n[0]}
		for i, s := range n[1:] {
			fg := c.TextDim
			if i == 0 {
				fg = c.Emerald
				if s.s != "✓" {
					fg = c.Cyan
				}
				if s.s == "declined" {
					fg = c.Amber
				}
			}
			r = append(r, seg{s.s, fg, 0})
		}
		rows = append(rows, r)
	}
	rows = append(rows, row{})

	var menu []row
	switch {
	case a.asking != "":
		menu = []row{
			{{"  Run shell command?", c.Amber, bold}},
			{{"  $ ", c.Muted, 0}, {a.asking, c.Text, bold}},
			{{"  [y/N] ", c.TextDim, 0}, {"y runs it, anything else declines", c.Muted, 0}},
		}
	case a.picking:
		menu = append(menu, row{{"  Switch model", c.Text, bold}, {"  current: " + a.model, c.Muted, 0}})
		for i, m := range a.models() {
			r := row{{"    ", c.Muted, 0}, {fit(m, 14), c.Text, 0}}
			if i == a.sel.at() {
				r[0], r[1].a = seg{"  › ", p.focus(), bold}, bold
			}
			if m == a.model {
				r = append(r, seg{"● in use", c.Emerald, 0})
			}
			menu = append(menu, r)
		}
		if len(a.models()) == 0 {
			menu = append(menu, row{{"    no model matches \"" + a.in.text() + "\"", c.TextDim, 0}})
		}
	case a.menuOpen():
		for i, cmd := range a.menu() {
			r := row{{"    ", c.Muted, 0}, {fit(cmd.name, 11), c.Cyan, 0}, {cmd.desc, c.TextDim, 0}}
			if i == a.sel.at() {
				r[0], r[1].a, r[2].fg = seg{"  › ", p.focus(), bold}, bold, c.Text
			}
			menu = append(menu, r)
		}
		if len(a.menu()) == 0 {
			menu = append(menu, row{{"    no command matches " + a.in.text(), c.TextDim, 0}})
		}
	}

	inputY := max(p.h()-4, 0)
	menuH := min(len(menu), inputY)
	if menuH > 0 {
		menuH = min(menuH+2, inputY)
	}
	p.sub(0, 0, p.w(), inputY-menuH).tail(rows, 0)
	if menuH > 0 {
		m := p.panel(0, inputY-menuH, p.w(), menuH, c.Surface)
		for i, r := range menu {
			m.segs(0, i+1, r)
		}
	}
	placeholder := "Type / for commands, ! for shell"
	if a.picking {
		placeholder = "filter models"
	}
	agentInput(p, inputY, 0, a.in, a.asking == "", placeholder)
	p.put(2, inputY+3, "~/proj/bright  "+a.model, c.Muted)
}
