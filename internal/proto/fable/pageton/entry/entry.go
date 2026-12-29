// Package entry is the form of the Pageton set: labels above their fields,
// errors below them, an explicit save, and a question before unsaved work is lost.
package entry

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

const (
	fTitle = iota
	fProject
	fPrio
	fOwner
	fLane
	fieldCount
)

var (
	projects = []string{"bright", "docs", "pipeline", "scheduler", "signals"}
	prios    = []string{"p0", "p1", "p2", "p3"}
	prioHelp = []string{"drop everything", "this week", "soon", "some day"}
)

type view struct {
	title   kit.Input
	owner   kit.Input
	project int
	prio    int
	lane    bool
	focus   int
	menu    bool // the project list is open
	pick    int  // the row of the open list
	errs    [fieldCount]string
	asking  bool // "unsaved changes" is open
	saving  int  // ticks left
	next    int  // number of the task being written
	spin    int
	beat    kit.Beat
	toast   kit.Toast
}

// New returns the form component.
func New() proto.Component {
	v := &view{title: kit.NewInput(""), owner: kit.NewInput(""), next: 232}
	v.reset()
	return kit.New(proto.KindForm, "New task", "A form: tab moves, enter opens the project list, ctrl+s saves and checks, esc asks before it drops your changes.", 40, 12, v)
}

func (v *view) reset() {
	v.title.Clear()
	v.owner.Clear()
	v.project, v.prio, v.lane, v.focus, v.menu = 0, 2, false, 0, false
	v.errs = [fieldCount]string{}
}

// changed counts the fields that differ from an empty form.
func (v *view) changed() int {
	n := 0
	for _, differs := range []bool{!v.title.Empty(), v.project != 0, v.prio != 2, !v.owner.Empty(), v.lane} {
		if differs {
			n++
		}
	}
	return n
}

func (v *view) id() string { return "T-" + strconv.Itoa(v.next) }

func (v *view) Hints() []proto.Hint {
	switch {
	case v.saving > 0:
		return kit.Hints("esc", "leave")
	case v.asking:
		return kit.Hints("c/enter", "keep editing", "d/esc", "discard")
	case v.menu:
		return kit.Hints("j/k", "choose", "enter", "take", "esc", "close list")
	}
	hs := kit.Hints("tab", "next field")
	switch v.focus {
	case fTitle, fOwner:
		hs = append(hs, kit.Hints("type", "text")...)
	case fProject:
		hs = append(hs, kit.Hints("enter", "open list")...)
	case fPrio:
		hs = append(hs, kit.Hints("left/right", "choose")...)
	case fLane:
		hs = append(hs, kit.Hints("space", "toggle")...)
	}
	hs = append(hs, kit.Hints("ctrl+s", "save")...)
	if v.changed() > 0 {
		hs = append(hs, kit.Hints("esc", "cancel")...)
	}
	return hs
}

func (v *view) Handle(k keymap.Key) bool {
	switch {
	case v.saving > 0:
		return k.Name != "esc"
	case v.asking:
		switch k.Name {
		case "d", "esc":
			v.asking = false
			v.reset()
			v.toast.Warn("Changes discarded")
		case "c", "enter":
			v.asking = false
		}
		return true
	case v.menu:
		return v.menuKey(k)
	}
	v.toast.Clear()
	switch k.Name {
	case "esc":
		if v.changed() == 0 {
			return false
		}
		v.asking = true
	case "ctrl+s":
		v.save()
	case "tab", "down":
		v.focus = (v.focus + 1) % fieldCount
	case "backtab", "up":
		v.focus = (v.focus + fieldCount - 1) % fieldCount
	default:
		return v.fieldKey(k)
	}
	return true
}

func (v *view) fieldKey(k keymap.Key) bool {
	switch v.focus {
	case fTitle, fOwner:
		if k.Name == "enter" {
			v.focus++ // enter never submits: it moves on
			return true
		}
		in := v.title
		if v.focus == fOwner {
			in = v.owner
		}
		if !in.Key(k) {
			return false
		}
		v.errs[v.focus] = "" // an error goes away when its field is edited
	case fProject:
		if k.Name != "enter" && k.Name != "space" {
			return false
		}
		v.menu, v.pick = true, v.project
	case fPrio:
		switch k.Name {
		case "left", "h":
			v.prio = max(v.prio-1, 0)
		case "right", "l", "space":
			v.prio = min(v.prio+1, len(prios)-1)
		case "enter":
			v.focus++
		default:
			return false
		}
	case fLane:
		if k.Name != "space" && k.Name != "enter" {
			return false
		}
		v.lane = !v.lane
	}
	return true
}

// menuKey owns the keyboard while the list is open. Esc closes it and keeps the old value.
func (v *view) menuKey(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		v.menu = false
	case "enter", "space", "tab":
		v.project, v.menu = v.pick, false
	case "up", "k":
		v.pick = max(v.pick-1, 0)
	case "down", "j":
		v.pick = min(v.pick+1, len(projects)-1)
	default:
		// Type-ahead: a letter jumps to the next project that starts with it.
		for i := 1; i <= len(projects) && k.Rune != 0; i++ {
			if at := (v.pick + i) % len(projects); strings.HasPrefix(projects[at], string(k.Rune)) {
				v.pick = at
				break
			}
		}
	}
	return true
}

func (v *view) check() {
	v.errs = [fieldCount]string{}
	title := strings.TrimSpace(v.title.Text())
	switch {
	case title == "":
		v.errs[fTitle] = "A task needs a title"
	case len([]rune(title)) < 4:
		v.errs[fTitle] = "Too short: use at least 4 letters"
	case slices.ContainsFunc(sample.Tasks(), func(t sample.Task) bool { return strings.EqualFold(t.Title, title) }):
		v.errs[fTitle] = "A task with this title exists already"
	}
	owner := strings.TrimSpace(v.owner.Text())
	if owner != "" && !slices.ContainsFunc(sample.Agents(), func(a sample.Agent) bool { return a.Name == owner }) {
		v.errs[fOwner] = "No agent is called " + owner + ". Try daemon-mux or pipeline-ci"
	}
	if v.lane && owner == "" && v.errs[fOwner] == "" {
		v.errs[fOwner] = "A lane needs an owner: name an agent, or switch the lane off"
	}
}

func (v *view) save() {
	v.check()
	bad := 0
	for i := fieldCount - 1; i >= 0; i-- {
		if v.errs[i] != "" {
			bad++
			v.focus = i // ends on the first field with an error
		}
	}
	if bad > 0 {
		v.toast.Fail(ui.Plural(bad, "field") + " to fix")
		return
	}
	v.saving = 10
}

func (v *view) Tick(now time.Time) bool {
	redraw := v.toast.Tick(now)
	if v.saving == 0 || !v.beat.Step(now, 100*time.Millisecond) {
		return redraw
	}
	v.spin++
	if v.saving--; v.saving == 0 {
		v.toast.OK("Saved " + v.id() + " · " + strings.TrimSpace(v.title.Text()))
		v.next++
		v.reset()
	}
	return true
}

func (v *view) status() ui.Status {
	switch n := v.changed(); {
	case v.saving > 0:
		return ui.Status{Tone: ui.Busy, State: "Saving", Context: v.id(), Spin: v.spin}
	case v.errs != [fieldCount]string{}:
		return ui.Status{Tone: ui.Fail, State: "Not saved", Context: "fix the marked fields, then ctrl+s"}
	case n > 0:
		return ui.Status{Tone: ui.Warn, State: "Unsaved", Context: ui.Plural(n, "field") + " changed · field " +
			strconv.Itoa(v.focus+1) + " of " + strconv.Itoa(fieldCount)}
	}
	return ui.Status{State: "Connected", Context: "nothing to save · field " + strconv.Itoa(v.focus+1) + " of " + strconv.Itoa(fieldCount)}
}
