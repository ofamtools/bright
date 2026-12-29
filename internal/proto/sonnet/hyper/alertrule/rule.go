// Package alertrule is sonnet's hyperskills form: every change is saved by
// itself, one write at a time, and another editor's save never eats your text.
package alertrule

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	fName = iota
	fMatch
	fCommand
	fNotify
	fQuiet
	fields
)

const (
	debounce  = 4  // beats of 100 ms without typing before a save is sent
	roundTrip = 12 // beats until the store answers
	newline   = "⏎"
)

var (
	labels  = [fields]string{"name", "match", "command", "notify", "at night"}
	notices = []string{"inbox", "sound", "inbox + sound"}
	quiets  = []string{"notify", "stay quiet"}
)

type values [fields]string

type view struct {
	text       [fields]kit.Input
	saved      values
	sent       values
	theirs     map[int]string // the other editor's value where yours was kept
	touched    map[int]bool
	history    []values
	focus      int
	rev        int
	idle, left int // beats since the last edit, and until the reply
	note       string
	frame      int
	beat       kit.Beat
}

// New returns the alert rule.
func New() proto.Component {
	v := &view{
		saved:  values{"CI red", "state=failed", "bright notify --lane $LANE", notices[0], quiets[0]},
		theirs: map[int]string{}, touched: map[int]bool{}, rev: 3,
	}
	v.fill()
	return kit.New(proto.KindForm, "Alert rule", "Type, then press ctrl+r: someone else saves while you edit.", 44, 14, v)
}

// fill puts the saved rule into the fields.
func (v *view) fill() {
	for i := range v.text {
		v.text[i] = kit.NewInput(v.saved[i])
	}
}

func (v *view) draft() values {
	var out values
	for i := range v.text {
		out[i] = v.text[i].Text()
	}
	return out
}

func (v *view) typed() bool { return v.focus <= fCommand }

func (v *view) edited() {
	v.touched[v.focus] = true
	v.idle, v.note = 0, ""
	delete(v.theirs, v.focus)
}

func (v *view) Tick(now time.Time) bool {
	if !v.beat.Step(now, 100*time.Millisecond) {
		return false
	}
	v.idle++
	switch {
	case v.left > 0:
		v.left--
		v.frame++
		if v.left == 0 {
			v.history = append(v.history, v.saved)
			v.saved, v.rev = v.sent, v.rev+1
		}
		return true
	case v.idle >= debounce && v.draft() != v.saved:
		v.sent, v.left = v.draft(), roundTrip
		return true
	}
	return false
}

// otherSave merges a save from someone else, field by field.
func (v *view) otherSave() {
	change := map[int]string{fName: "CI red on main", fMatch: "state=failed branch=main", fNotify: notices[2]}
	v.rev++
	kept := 0
	for i := range fields {
		val, ok := change[i]
		if !ok {
			continue
		}
		v.saved[i] = val
		// A save of yours still on its way must not undo hers where you typed nothing.
		if !v.touched[i] {
			v.sent[i] = val
		}
		switch {
		case v.text[i].Text() == val:
		case v.touched[i]:
			v.theirs[i] = val
			kept++
		default:
			v.text[i].Set(val)
		}
	}
	v.history = nil // an undo from before her save would take her work away
	v.note = "mira saved r" + strconv.Itoa(v.rev) + "; fields you did not touch took hers"
	if kept > 0 {
		v.note = "mira saved r" + strconv.Itoa(v.rev) + "; your text is kept in " + strconv.Itoa(kept) + " of them"
		v.idle = 0
	}
}

func (v *view) undo() {
	if len(v.history) == 0 || v.left > 0 {
		return
	}
	last := v.history[len(v.history)-1]
	v.history = v.history[:len(v.history)-1]
	for i := range v.text {
		v.text[i].Set(last[i])
	}
	// The undo is itself a save; it must not become the next thing to undo.
	v.saved, v.rev = last, v.rev+1
	v.note = "undone; saved as r" + strconv.Itoa(v.rev)
	clear(v.theirs)
}

// paste takes text as one event: its line ends are marks, not enter.
func (v *view) paste(s string) {
	if !v.typed() {
		return
	}
	mark := " "
	if v.focus == fCommand {
		mark = newline
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	v.text[v.focus].Set(v.text[v.focus].Text() + strings.ReplaceAll(s, "\n", mark))
	v.edited()
}

func (v *view) cycle(d int) {
	opts := notices
	if v.focus == fQuiet {
		opts = quiets
	}
	i := slices.Index(opts, v.text[v.focus].Text())
	v.text[v.focus].Set(opts[(i+d+len(opts))%len(opts)])
	v.edited()
}

func (v *view) Hints() []proto.Hint {
	h := kit.Hints("tab", "next field")
	if v.typed() {
		h = append(h, kit.Hints("type", "edit")...)
	} else {
		h = append(h, kit.Hints("left/right", "change")...)
	}
	if v.theirs[v.focus] != "" {
		h = append(h, kit.Hints("ctrl+o", "take hers")...)
	}
	if len(v.history) > 0 && v.left == 0 {
		h = append(h, kit.Hints("ctrl+z", "undo")...)
	}
	h = append(h, kit.Hints("ctrl+r", "mira saves")...)
	if v.typed() {
		h = append(h, kit.Hints("ctrl+v", "paste sample")...)
	}
	return h
}

func (v *view) Handle(k keymap.Key) bool {
	switch k.Name {
	case "tab", "down", "enter":
		v.focus = (v.focus + 1) % fields
	case "backtab", "up":
		v.focus = (v.focus + fields - 1) % fields
	case "ctrl+r":
		v.otherSave()
	case "ctrl+z":
		v.undo()
	case "ctrl+v":
		v.paste("\ngit status\ngit log -3")
	case keymap.PasteText:
		v.paste(string(k.Raw))
	case "ctrl+o":
		if val := v.theirs[v.focus]; val != "" {
			v.text[v.focus].Set(val)
			delete(v.theirs, v.focus)
		}
	case "esc":
		return false
	default:
		if !v.typed() {
			switch k.Name {
			case "left":
				v.cycle(-1)
			case "right", "space":
				v.cycle(1)
			default:
				return false
			}
			return true
		}
		before := v.text[v.focus].Text()
		if !v.text[v.focus].Key(k) {
			return false
		}
		if v.text[v.focus].Text() != before {
			v.edited()
		}
	}
	return true
}
