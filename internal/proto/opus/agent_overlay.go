package opus

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

type approval struct {
	command string
	reason  string
	effect  string
	danger  bool
	rule    string
}

// approvals asks about one shell command at a time over the running conversation.
type approvals struct {
	queue   []approval
	log     []call
	at      cursor
	mode    string // "", edit or refuse
	field   input
	hidden  bool
	problem string
}

func newApprovals() proto.Component {
	a := &approvals{field: newInput("")}
	a.reset()
	return newComponent(proto.KindOverlay, "Command approval",
		"The shell tool stops and asks. Answer three queued commands: run, always allow, edit first, or refuse with a reason.", a)
}

func (a *approvals) reset() {
	a.queue = []approval{
		{"go test ./internal/signals/... -count=1", "Check that a waiting question survives the end of a turn.", "reads files · uses the build cache", false, "go test"},
		{"git push -u origin fix/needs-input", "The tests pass, so the branch can go up for review.", "sends 2 commits to github.com", false, "git push"},
		{"git worktree remove --force .worktrees/pr-214", "The pull request merged and the folder is no longer needed.", "deletes 2 files that were never committed", true, "git worktree remove"},
	}
	a.log = nil
	a.hidden = false
	a.at.set(0)
}

func (a *approvals) asking() bool { return len(a.queue) > 0 && !a.hidden }

func (a *approvals) hints() []proto.Hint {
	switch {
	case len(a.queue) == 0:
		return keys("r", "ask again")
	case a.hidden:
		return keys("enter", "answer", "r", "start over")
	case a.mode == "edit":
		return keys("type", "change the command", "enter", "run it", "esc", "back")
	case a.mode == "refuse":
		return keys("type", "a reason", "enter", "send", "esc", "back")
	}
	return keys("j/k", "choose", "enter", "confirm", "1/2/3/4", "pick directly", "esc", "decide later")
}

func (a *approvals) handle(k keymap.Key) bool {
	if a.mode != "" {
		return a.typing(k)
	}
	if !a.asking() {
		switch {
		case k.Name == "enter" && a.hidden:
			a.hidden = false
		case k.Name == "r":
			a.reset()
		default:
			return false
		}
		return true
	}
	if a.at.move(k, 4) {
		return true
	}
	switch k.Name {
	case "1", "2", "3", "4":
		a.choose(int(k.Rune - '1'))
	case "enter", "space":
		a.choose(a.at.at())
	case "esc":
		a.hidden = true
	default:
		return false
	}
	return true
}

func (a *approvals) typing(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		a.mode, a.problem = "", ""
	case "enter":
		if a.mode == "edit" && a.field.empty() {
			a.problem = "The command is empty."
			return true
		}
		if a.mode == "edit" {
			a.settle(a.field.value(), "ran as edited", callDone)
		} else {
			reason := strings.TrimSpace(a.field.value())
			if reason == "" {
				reason = "no reason given"
			}
			a.settle(a.queue[0].command, "refused: "+reason, callDeclined)
		}
	default:
		a.problem = ""
		return a.field.handle(k)
	}
	return true
}

func (a *approvals) choose(i int) {
	q := a.queue[0]
	switch i {
	case 0:
		a.settle(q.command, "ran", callDone)
	case 1:
		a.settle(q.command, "ran · `"+q.rule+"` is now always allowed", callDone)
	case 2:
		a.mode = "edit"
		a.field.set(q.command)
	case 3:
		a.mode = "refuse"
		a.field.set("")
	}
}

func (a *approvals) settle(command, result string, state callState) {
	a.log = append(a.log, call{tool: "shell", arg: command, result: result, state: state})
	a.queue = a.queue[1:]
	a.mode, a.problem = "", ""
	a.at.set(0)
}

func (a *approvals) draw(c canvas, p render.Palette) {
	lines := []line{{}}
	lines = append(lines, userLines("stop losing needs_input, then clean up", c.w(), p)...)
	lines = append(lines, line{})
	lines = append(lines, proseLines("The later `agent.done` event overwrites the state. I'll make a waiting question win, test it, push it, and remove the merged worktree.", min(c.w(), 92), p)...)
	lines = append(lines, line{})
	for i, l := range a.log {
		mark := callMark(l, 0, p)
		lines = append(lines, line{indent: 2, spans: []span{mark, tx(" Run  ", p.Amber), tx(l.arg, p.TextDim)}})
		lines = append(lines, line{indent: 4, spans: append([]span{tx("└ ", p.Border)}, prose(l.result, render.Palette{Text: p.Muted, Cyan: p.Cyan})...)})
		if i == len(a.log)-1 {
			lines = append(lines, line{})
		}
	}
	switch {
	case len(a.queue) == 0:
		lines = append(lines, proseLines("All three commands are answered. The branch is ready for review.", c.w(), p)...)
	case a.hidden:
		lines = append(lines, line{indent: 2, spans: []span{bo("● ", p.Amber), tx(fmt.Sprintf("%d waiting for you", len(a.queue)), p.Text), tx("  ·  ", p.Border), tx("press enter to answer", p.Muted)}})
	}
	for y, l := range lines {
		l.draw(c, y, p)
	}
	if !a.asking() {
		return
	}
	c.dim(p.Bg, 45)
	h := min(13, c.h())
	a.drawPanel(c.sub(0, c.h()-h, c.w(), h), p)
}

func (a *approvals) drawPanel(c canvas, p render.Palette) {
	q := a.queue[0]
	tint := p.Amber
	if q.danger {
		tint = p.Rose
	}
	c.fill(p.Surface)
	c.hline(0, 0, c.w(), '▔', tint)
	x := 3
	c.bold(x, 1, "Run this command?", tint)
	if n := len(a.queue); n > 1 {
		c.right(c.w()-3, 1, tx(fmt.Sprintf("%d more after this", n-1), p.Muted))
	}
	if a.mode == "edit" {
		c.wash(x-1, 3, c.w()-4, 1, p.SurfaceHi)
		c.text(x, 3, "$", p.Focus)
		a.field.draw(c, x+2, 3, c.w()-8, "", p)
	} else {
		c.spans(x, 3, c.w()-6, tx("$ ", p.Muted), bo(q.command, p.Text))
	}
	c.put(x+2, 4, c.w()-8, q.reason, p.TextDim, 0)
	c.spans(x+2, 5, c.w()-8, tx(q.effect, tint))
	switch a.mode {
	case "edit":
		note := "Enter runs your version. The agent sees what you changed."
		if a.problem != "" {
			c.text(x+2, 8, a.problem, p.Rose)
			return
		}
		c.text(x+2, 8, note, p.Muted)
		return
	case "refuse":
		c.text(x+2, 7, "Why not? The agent reads this and tries something else.", p.Muted)
		c.wash(x-1, 9, c.w()-4, 1, p.SurfaceHi)
		c.text(x, 9, "›", p.Focus)
		a.field.draw(c, x+2, 9, c.w()-8, "keep pr-214, I need those files", p)
		return
	}
	for i, o := range []string{"Run it once", "Always run  " + q.rule + "  in this project", "Edit it first", "No, and say why"} {
		y := 7 + i
		fg := p.TextDim
		if i == a.at.at() {
			c.wash(x-1, y, min(c.w()-4, 58), 1, p.FocusBg)
			c.cell(x-1, y, '▌', p.Focus, 0)
			fg = p.Text
		}
		c.text(x, y, fmt.Sprint(i+1), p.Muted)
		c.put(x+2, y, c.w()-8, o, fg, 0)
	}
}
