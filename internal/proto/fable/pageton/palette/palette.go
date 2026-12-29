// Package palette is the overlay of the Pageton set: a command palette over a
// pipeline table, a confirm whose safe button is the default, and the keys
// overlay. One overlay is open at a time, and it owns the keyboard.
package palette

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// command is one row of the palette. why is empty when it can run on the
// selected pipeline, and says what is in the way otherwise.
type command struct {
	name, short, key, why string
}

type view struct {
	pipes   []sample.Pipeline
	cur     kit.Cursor
	open    bool // the palette
	input   kit.Input
	pick    kit.Cursor
	confirm bool
	yes     bool // the button that has the focus in the confirm
	beat    kit.Beat
	spin    int
	toast   kit.Toast
	help    ui.Help
}

// New returns the overlay component. It starts with the palette open.
func New() proto.Component {
	v := &view{pipes: sample.Pipelines(), input: kit.NewInput("")}
	v.show()
	return kit.New(proto.KindOverlay, "Command palette", "ctrl+p lists what the selected pipeline can do, and why not; cancelling a run asks first, and keeping it is the default.", 44, 14, v)
}

func (v *view) pipe() *sample.Pipeline { return &v.pipes[v.cur.At(len(v.pipes))] }

// current is the stage a pipeline stands at, and its position.
func current(p sample.Pipeline) (sample.Stage, int) {
	for i, s := range p.Stages {
		if s.State != "done" {
			return s, i
		}
	}
	return p.Stages[len(p.Stages)-1], len(p.Stages) - 1
}

func (v *view) commands() []command {
	state := v.pipe().State
	no := func(ok bool, why string) string {
		if ok {
			return ""
		}
		return why
	}
	return []command{
		{"Retry the failed stage", "retry", "r", no(state == "failed", "nothing failed")},
		{"Run now", "run now", "n", no(state != "running", "already running")},
		{"Skip the current stage", "skip stage", "s", no(state == "running", "not running")},
		{"Cancel the run…", "cancel run", "x", no(state == "running", "not running")},
		{"Copy the name", "copy name", "c", ""},
		{"Show all keys", "keys", "?", ""},
	}
}

func (v *view) matches() []command {
	want := strings.ToLower(strings.TrimSpace(v.input.Text()))
	var out []command
	for _, c := range v.commands() {
		if strings.Contains(strings.ToLower(c.name), want) {
			out = append(out, c)
		}
	}
	return out
}

func (v *view) Hints() []proto.Hint {
	switch {
	case v.help.Open():
		return v.help.Hints()
	case v.confirm:
		return kit.Hints("tab", "other button", "enter", "press it", "y", "cancel the run", "n/esc", "keep it")
	case v.open:
		return kit.Hints("type", "filter", "up/down", "choose", "enter", "run", "esc", "close")
	}
	hs := kit.Hints("ctrl+p", "commands", "j/k", "pipeline")
	for _, c := range v.commands()[:4] {
		if c.why == "" {
			hs = append(hs, proto.Hint{Key: c.key, Label: c.short})
		}
	}
	return append(hs, kit.Hints("?", "keys")...)
}

func (v *view) keys() []ui.Group {
	return []ui.Group{
		{Name: "Pipelines", Keys: kit.Hints("j/k  up/down", "move", "ctrl+p  :", "open the command palette",
			"r", "retry the failed stage", "n", "run now", "s", "skip the current stage",
			"x", "cancel the run, after a confirm", "c", "copy the name")},
		{Name: "Everywhere", Keys: kit.Hints("?", "this list", "esc", "close the overlay, then go back")},
	}
}

func (v *view) Handle(k keymap.Key) bool {
	switch {
	case v.help.Open():
		return v.help.Key(k)
	case v.confirm:
		v.confirmKey(k)
		return true
	case v.open:
		v.paletteKey(k)
		return true
	}
	v.toast.Clear()
	switch k.Name {
	case "ctrl+p", ":":
		v.show()
	case "esc":
		return false
	default:
		if v.run(k.Name) {
			return true
		}
		return v.cur.Key(k, len(v.pipes))
	}
	return true
}

// show opens the palette with the cursor on the first command that can run.
func (v *view) show() {
	v.open = true
	v.input.Clear()
	v.pick.Set(slices.IndexFunc(v.commands(), func(c command) bool { return c.why == "" }))
}

func (v *view) paletteKey(k keymap.Key) {
	rows := v.matches()
	switch k.Name {
	case "esc":
		v.open = false
	case "enter":
		if len(rows) == 0 {
			return
		}
		v.open = false
		v.toast.Clear()
		v.run(rows[v.pick.At(len(rows))].key)
	case "up", "ctrl+p":
		v.pick.Set(v.pick.At(len(rows)) - 1)
	case "down", "ctrl+n":
		v.pick.Set(v.pick.At(len(rows)) + 1)
	case "tab", "backtab", "pgup", "pgdn":
	default:
		if v.input.Key(k) {
			v.pick.Set(0)
		}
	}
}

func (v *view) confirmKey(k keymap.Key) {
	switch k.Name {
	case "tab", "backtab", "left", "right", "h", "l":
		v.yes = !v.yes
		return
	case "enter":
		if !v.yes {
			break
		}
		fallthrough
	case "y":
		p := v.pipe()
		if p.State != "running" {
			// It went on while the question was open, and ended by itself.
			v.toast.Warn("Nothing to cancel: " + p.Name + " is " + p.State)
			break
		}
		_, at := current(*p)
		p.State, p.Stages[at].State = "cancelled", "cancelled"
		v.toast.Warn("Cancelled " + p.Name + " at " + p.Stages[at].Name)
	}
	v.confirm = false
}

// run does the command with this key on the selected pipeline. A command that
// cannot run says why and changes nothing.
func (v *view) run(key string) bool {
	at := slices.IndexFunc(v.commands(), func(c command) bool { return c.key == key })
	if at < 0 {
		return false
	}
	c := v.commands()[at]
	if c.why != "" {
		v.toast.Warn("Cannot " + c.short + ": " + c.why)
		return true
	}
	p := v.pipe()
	stage, i := current(*p)
	switch key {
	case "r":
		p.State, p.Stages[i].State, p.Stages[i].Secs = "running", "running", 0
		v.toast.OK("Retrying " + stage.Name + " of " + p.Name)
	case "n":
		for j := range p.Stages {
			p.Stages[j].State, p.Stages[j].Secs = "queued", 0
		}
		p.State, p.Stages[0].State = "running", "running"
		v.toast.OK("Started " + p.Name)
	case "s":
		v.finish(p, i)
		v.toast.OK("Skipped " + stage.Name)
	case "x":
		v.confirm, v.yes = true, false
	case "c":
		v.toast.OK("Copied " + p.Name + " · " + strconv.Itoa(len(p.Name)) + " bytes")
	case "?":
		v.help.Show()
	}
	return true
}

// finish ends stage i and starts the next one, or ends the run.
func (v *view) finish(p *sample.Pipeline, i int) {
	p.Stages[i].State = "done"
	if i+1 < len(p.Stages) {
		p.Stages[i+1].State = "running"
		return
	}
	p.State = "done"
}

// Tick lets running stages take their time: a stage ends when its clock reaches a multiple of 20.
func (v *view) Tick(now time.Time) bool {
	redraw := v.toast.Tick(now)
	if !v.beat.Step(now, 500*time.Millisecond) {
		return redraw
	}
	for i := range v.pipes {
		p := &v.pipes[i]
		if p.State != "running" {
			continue
		}
		redraw = true
		_, at := current(*p)
		if p.Stages[at].State != "running" {
			p.Stages[at].State = "running"
		}
		if p.Stages[at].Secs++; p.Stages[at].Secs%20 == 0 {
			v.finish(p, at)
		}
	}
	if redraw {
		v.spin++
	}
	return redraw
}
