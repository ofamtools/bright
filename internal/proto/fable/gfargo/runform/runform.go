// Package runform is the form of the set: start a pipeline run, with errors
// that wait until a field is left and an explicit start.
package runform

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	kindText = iota
	kindPick
	kindFlag
)

// field is one input of the form. err is the error that is shown now.
type field struct {
	label, hint string
	kind        int
	input       kit.Input
	opts        []string
	pick        int
	on          bool
	check       func(string) string
	err         string
}

func value(f *field) string {
	switch f.kind {
	case kindPick:
		return f.opts[f.pick]
	case kindFlag:
		return strconv.FormatBool(f.on)
	}
	return f.input.Text()
}

func checkBranch(s string) string {
	switch {
	case strings.TrimSpace(s) == "":
		return "a run needs a branch"
	case strings.ContainsAny(s, " \t"):
		return "a branch name has no spaces"
	}
	return ""
}

func checkTime(s string) string {
	ok := len(s) == 5 && s[2] == ':'
	for i := range len(s) {
		ok = ok && (i == 2 || s[i] >= '0' && s[i] <= '9')
	}
	if !ok || s[:2] > "23" || s[3:] > "59" {
		return "use 24h time, for example 02:00"
	}
	return ""
}

type view struct {
	pipeline, branch, trigger, at, retries, notify, dry *field
	focus                                               int
	base                                                []string
	confirm, failed                                     bool
	toast                                               kit.Toast
	board                                               *keys.Board
}

// New returns the form with fresh state.
func New() proto.Component {
	return kit.New(proto.KindForm, "Start a run",
		"Type a branch with a space and leave the field: the error waits for that, then goes as you fix it.",
		44, 12, newView())
}

func newView() *view {
	var names []string
	for _, p := range sample.Pipelines() {
		names = append(names, p.Name)
	}
	v := &view{
		pipeline: &field{label: "Pipeline", kind: kindPick, opts: names},
		branch:   &field{label: "Branch (required)", hint: "lane/...", input: kit.NewInput("lane/daemon-mux"), check: checkBranch},
		trigger:  &field{label: "Trigger", kind: kindPick, opts: []string{"now", "at a time"}},
		at:       &field{label: "Time (required)", hint: "HH:MM", input: kit.NewInput(""), check: checkTime},
		retries:  &field{label: "Retries", kind: kindPick, opts: []string{"0", "1", "2", "3"}, pick: 1},
		notify:   &field{label: "Tell me when it fails", kind: kindFlag, on: true},
		dry:      &field{label: "Dry run", kind: kindFlag},
	}
	v.base = v.values()
	v.board = keys.New(v.prompts(), v.fieldKeys(), v.formKeys())
	return v
}

func (v *view) all() []*field {
	return []*field{v.pipeline, v.branch, v.trigger, v.at, v.retries, v.notify, v.dry}
}

// shown leaves out the time while the run starts now.
func (v *view) shown() []*field {
	var out []*field
	for _, f := range v.all() {
		if f != v.at || v.trigger.pick == 1 {
			out = append(out, f)
		}
	}
	return out
}

// values is what a run would start with. A time that is not shown is no part of it.
func (v *view) values() []string {
	var out []string
	for _, f := range v.all() {
		s := value(f)
		if f == v.at && v.trigger.pick == 0 {
			s = ""
		}
		out = append(out, s)
	}
	return out
}

// changes counts the fields that differ from the last started run.
func (v *view) changes() int {
	n := 0
	for i, s := range v.values() {
		if s != v.base[i] {
			n++
		}
	}
	return n
}

// cur is the focused field, or nil on the start button.
func (v *view) cur() *field {
	if s := v.shown(); v.focus < len(s) {
		return s[v.focus]
	}
	return nil
}

func (v *view) is(kind int) func() bool {
	return func() bool {
		f := v.cur()
		return !v.confirm && f != nil && f.kind == kind
	}
}

func (v *view) prompts() []keys.Bind {
	asked := func() bool { return v.confirm }
	return []keys.Bind{
		{Keys: "y", Label: "reset", Desc: "Drop the changes", Group: "Prompt", When: asked, Do: v.reset},
		{Keys: "n/enter/esc", Label: "keep editing", Group: "Prompt", When: asked, Do: func() { v.confirm = false }},
		{Keys: "esc", Label: "dismiss", Desc: "Dismiss the error", Group: "Prompt", When: func() bool { return v.failed && !v.confirm }, Do: v.dismiss},
	}
}

func (v *view) fieldKeys() []keys.Bind {
	free := func() bool { return !v.confirm }
	button := func() bool { return free() && v.cur() == nil }
	return []keys.Bind{
		{Keys: "type", Label: "edit", Group: "Field", When: v.is(kindText), Text: v.edit},
		{Keys: "right/l", Hint: "left/right", Label: "change", Desc: "Next choice", Group: "Field", When: v.is(kindPick), Do: func() { v.choose(1) }},
		{Keys: "left/h", Desc: "Previous choice", Group: "Field", Quiet: true, When: v.is(kindPick), Do: func() { v.choose(-1) }},
		{Keys: "space", Label: "toggle", Desc: "Switch on or off", Group: "Field", When: v.is(kindFlag), Do: func() { f := v.cur(); f.on = !f.on }},
		{Keys: "enter/space", Hint: "enter", Label: "start run", Group: "Form", When: button, Do: v.start},
		{Keys: "tab/down", Hint: "tab", Label: "next", Desc: "Next field", Group: "Form", When: free, Do: func() { v.leave(1) }},
		{Keys: "backtab/up", Desc: "Previous field", Group: "Form", Quiet: true, When: free, Do: func() { v.leave(-1) }},
		{Keys: "enter", Desc: "Next field", Group: "Form", Quiet: true, When: func() bool { return free() && v.cur() != nil }, Do: func() { v.leave(1) }},
	}
}

func (v *view) formKeys() []keys.Bind {
	free := func() bool { return !v.confirm }
	return []keys.Bind{
		{Keys: "ctrl+s", Label: "start run", Desc: "Start the run from any field", Group: "Form", When: func() bool { return free() && v.cur() != nil }, Do: v.start},
		{Keys: "ctrl+r", Label: "reset", Desc: "Drop the changes (asks first)", Group: "Form", When: func() bool { return free() && v.changes() > 0 }, Do: func() { v.confirm = true }},
	}
}

func (v *view) Hints() []proto.Hint      { return v.board.Hints() }
func (v *view) Handle(k keymap.Key) bool { return v.board.Handle(k) }
func (v *view) Tick(now time.Time) bool  { return v.toast.Tick(now) }

// edit types into the field. An error that is already shown is checked again
// on each key, so it goes away the moment the value is right.
func (v *view) edit(k keymap.Key) {
	f := v.cur()
	f.input.Key(k)
	if f.err != "" {
		f.err = f.check(f.input.Text())
	}
}

func (v *view) choose(d int) {
	f := v.cur()
	f.pick = (f.pick + d + len(f.opts)) % len(f.opts)
}

// leave moves the focus. Leaving a text field is when it is checked.
func (v *view) leave(d int) {
	if f := v.cur(); f != nil && f.check != nil {
		f.err = f.check(f.input.Text())
	}
	n := len(v.shown()) + 1
	v.focus = (v.focus + d + n) % n
}

func (v *view) dismiss() {
	v.failed = false
	v.toast.Clear()
}

func (v *view) reset() {
	for i, f := range v.all() {
		f.err = ""
		switch f.kind {
		case kindPick:
			f.pick = max(indexOf(f.opts, v.base[i]), 0)
		case kindFlag:
			f.on = v.base[i] == "true"
		default:
			f.input.Set(v.base[i])
		}
	}
	v.confirm, v.focus = false, min(v.focus, len(v.shown()))
	v.dismiss()
	v.toast.OK("changes dropped")
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// start checks every shown field. With an error nothing starts and the focus
// goes to the first field to fix.
func (v *view) start() {
	bad, first := 0, -1
	for i, f := range v.shown() {
		if f.check == nil {
			continue
		}
		if f.err = f.check(f.input.Text()); f.err != "" {
			bad++
			if first < 0 {
				first = i
			}
		}
	}
	if bad > 0 {
		v.focus, v.failed = first, true
		v.toast.Fail(strconv.Itoa(bad) + " to fix; nothing was started")
		return
	}
	v.base, v.failed = v.values(), false
	v.toast.OK("started: " + v.command())
}

// command is the run as one line, as the form stands now.
func (v *view) command() string {
	s := "bright pipeline run " + value(v.pipeline) + " --branch " + value(v.branch)
	if v.trigger.pick == 1 {
		s += " --at " + value(v.at)
	}
	if r := value(v.retries); r != "0" {
		s += " --retries " + r
	}
	if v.notify.on {
		s += " --notify"
	}
	if v.dry.on {
		s += " --dry-run"
	}
	return s
}
