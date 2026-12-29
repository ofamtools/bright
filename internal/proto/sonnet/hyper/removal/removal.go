// Package removal is sonnet's hyperskills overlay: a removal dialog that asks as
// much as the loss is worth, keeps its target, and admits what it cannot know.
package removal

import (
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	clean    = iota // merged: the branch can be brought back
	unpushed        // commits that exist only here
	dirty           // files that were never committed
)

const steps = 30 // beats of 100 ms one removal takes

type tree struct {
	name, path, loss string
	risk             int
	unknown          bool
}

type view struct {
	trees   []tree
	sel     string // name of the selected worktree
	target  string // name the open dialog is about; "" when closed
	running string // name being removed
	done    int
	landed  map[string]bool // whether an unknown removal did happen
	typed   kit.Input
	undo    []tree
	note    string
	arrived bool
	waited  int
	frame   int
	toast   kit.Toast
	beat    kit.Beat
}

// New returns the worktree removal.
func New() proto.Component {
	v := &view{
		trees: []tree{
			{name: "worktree-gc", path: "../wt/worktree-gc", loss: "merged in #316", risk: clean},
			{name: "docs-handoff", path: "../wt/docs-handoff", loss: "merged in #314", risk: clean},
			{name: "pipeline-ci", path: "../wt/pipeline-ci", loss: "2 commits not pushed", risk: unpushed},
			{name: "store-migrate", path: "../wt/store-migrate", loss: "3 files not committed", risk: dirty},
			{name: "keymap-audit", path: "../wt/keymap-audit", loss: "1 file not committed", risk: dirty},
		},
		sel: "worktree-gc", typed: kit.NewInput(""), landed: map[string]bool{},
	}
	return kit.New(proto.KindOverlay, "Remove worktree", "Press d: the question grows with what would be lost. c stops waiting.", 46, 14, v)
}

func (v *view) find(name string) int {
	return slices.IndexFunc(v.trees, func(t tree) bool { return t.name == name })
}

// remove drops a worktree and moves the selection to its neighbour.
func (v *view) remove(name string) {
	i := v.find(name)
	if i < 0 {
		return
	}
	t := v.trees[i]
	v.trees = slices.Delete(v.trees, i, i+1)
	if t.risk == clean {
		v.undo = append(v.undo, t)
	}
	if v.sel == name && len(v.trees) > 0 {
		v.sel = v.trees[min(i, len(v.trees)-1)].name
	}
}

func (v *view) start() {
	v.running, v.done, v.note = v.target, 0, ""
}

func (v *view) stopWaiting() {
	i := v.find(v.running)
	v.trees[i].unknown = true
	// The host had the request; past half way it goes through without us.
	v.landed[v.running] = v.done*2 >= steps
	v.note = "stopped waiting on " + v.running + ": it may or may not be gone"
	v.running, v.target = "", ""
}

func (v *view) check() {
	i := v.find(v.sel)
	if i < 0 || !v.trees[i].unknown {
		return
	}
	name := v.sel
	v.trees[i].unknown = false
	if v.landed[name] {
		v.remove(name)
		v.note = "checked: " + name + " was removed"
		return
	}
	v.note = "checked: " + name + " is still there, nothing was lost"
}

func (v *view) Tick(now time.Time) bool {
	if !v.beat.Step(now, 100*time.Millisecond) {
		return v.toast.Tick(now)
	}
	changed := v.toast.Tick(now)
	// A new worktree lands above the list while a dialog is open.
	if v.target != "" && !v.arrived {
		if v.waited++; v.waited >= 8 {
			v.arrived = true
			v.trees = slices.Insert(v.trees, 0, tree{name: "queue-recovery", path: "../wt/queue-recovery", loss: "just made", risk: unpushed})
			changed = true
		}
	}
	if v.running != "" {
		v.done, v.frame, changed = v.done+1, v.frame+1, true
		if v.done >= steps {
			v.toast.OK("removed " + v.running)
			v.remove(v.running)
			if v.target == v.running {
				v.target = ""
			}
			v.running = ""
		}
	}
	return changed
}

func (v *view) Hints() []proto.Hint {
	if v.target != "" {
		if v.running == v.target {
			return kit.Hints("c", "stop waiting", "esc", "hide, keeps running")
		}
		switch v.trees[v.find(v.target)].risk {
		case clean:
			return kit.Hints("enter", "remove", "esc", "keep it")
		case unpushed:
			return kit.Hints("y", "remove", "esc", "keep it")
		}
		return kit.Hints("type", "the name", "enter", "remove", "esc", "keep it")
	}
	h := kit.Hints("j/k", "move", "d", "remove")
	if i := v.find(v.sel); i >= 0 && v.trees[i].unknown {
		h = append(h, kit.Hints("r", "check it")...)
	}
	if v.running != "" {
		h = append(h, kit.Hints("c", "stop waiting")...)
	}
	if len(v.undo) > 0 {
		h = append(h, kit.Hints("u", "restore")...)
	}
	return h
}

// dialog routes every key to the open dialog.
func (v *view) dialog(k keymap.Key) {
	t := v.trees[v.find(v.target)]
	switch {
	case k.Name == "esc":
		v.target = ""
	case v.running == v.target:
		if k.Name == "c" {
			v.stopWaiting()
		}
	case t.risk == clean && k.Name == "enter", t.risk == unpushed && k.Name == "y":
		v.start()
	case t.risk == dirty && k.Name == "enter":
		if v.typed.Text() == t.name {
			v.start()
		}
	case t.risk == dirty:
		v.typed.Key(k)
	}
}

func (v *view) Handle(k keymap.Key) bool {
	if v.target != "" {
		v.dialog(k)
		return true
	}
	at := max(v.find(v.sel), 0)
	switch k.Name {
	case "j", "down", "k", "up":
		if len(v.trees) == 0 {
			return true
		}
		d := 1
		if k.Name == "k" || k.Name == "up" {
			d = -1
		}
		v.sel = v.trees[kit.Clamp(at+d, 0, len(v.trees)-1)].name
	case "d":
		switch {
		case v.find(v.sel) < 0:
		case v.running != "" && v.running != v.sel:
			v.toast.Warn(v.running + " is still being removed; wait or press c")
		case v.trees[at].unknown:
			v.toast.Warn("check it first with r: it may be gone already")
		default:
			v.target, v.waited = v.sel, 0
			v.typed.Clear()
		}
	case "c":
		if v.running == "" {
			return false
		}
		v.stopWaiting()
	case "r":
		v.check()
	case "u":
		if n := len(v.undo); n > 0 {
			t := v.undo[n-1]
			v.undo = v.undo[:n-1]
			v.trees, v.sel, v.note = append(v.trees, t), t.name, "restored "+t.name+" from its branch"
		}
	default:
		return false
	}
	return true
}
