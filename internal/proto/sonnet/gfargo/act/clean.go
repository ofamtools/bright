// Package act holds the templates of the set that change things: the form and
// the overlay.
package act

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

type worktree struct {
	branch    string
	hours, mb int
	dirty     bool
}

var ages = []struct {
	label string
	hours int
}{{"30 minutes", 0}, {"1 day", 24}, {"7 days", 168}}

const (
	fieldAge = iota
	fieldMatch
	fieldDirty
	fieldReview
	fieldCount
)

// cleanup is a form whose effect is listed while it is filled in, and whose
// destructive step asks for the count to be typed.
type cleanup struct {
	trees   []worktree
	field   int
	age     int
	match   kit.Input
	dirty   bool
	err     string
	typed   kit.Input
	asking  bool
	removed []worktree // the list before the last removal, for undo
	toast   kit.Toast
}

// Cleanup is the form.
func Cleanup() proto.Component {
	return kit.New(proto.KindForm, "Clean up worktrees",
		"Change a rule and watch the list of what goes; removing asks for the count, u brings it back.", 44, 13,
		&cleanup{
			match: kit.NewInput(""),
			typed: kit.NewInput(""),
			trees: []worktree{
				{"lane/worktree-gc", 26, 612, false},
				{"lane/docs-handoff", 143, 188, false},
				{"lane/keymap-audit", 3, 740, true},
				{"proto/contract", 31, 455, false},
				{"lane/store-migrate", 1, 903, true},
				{"fix/vt-resize", 310, 571, false},
			},
		})
}

// keeps says why a worktree stays, or "" when it goes.
func (f *cleanup) keeps(w worktree) string {
	switch {
	case !strings.Contains(w.branch, f.match.Text()):
		return "no match"
	case w.hours < ages[f.age].hours:
		return "too new"
	case w.dirty && !f.dirty:
		return "dirty"
	}
	return ""
}

func (f *cleanup) going() (count, mb int) {
	for _, w := range f.trees {
		if f.keeps(w) == "" {
			count, mb = count+1, mb+w.mb
		}
	}
	return count, mb
}

func (f *cleanup) edited() bool { return f.age != 0 || !f.match.Empty() || f.dirty }

func (f *cleanup) Hints() []proto.Hint {
	if f.asking {
		return kit.Hints("type", "the count", "enter", "remove", "esc", "cancel")
	}
	h := kit.Hints("tab", "next field")
	switch f.field {
	case fieldAge:
		h = append(h, kit.Hints("left/right", "change")...)
	case fieldMatch:
		h = append(h, kit.Hints("type", "branch part")...)
	case fieldDirty:
		h = append(h, kit.Hints("space", "toggle")...)
	case fieldReview:
		h = append(h, kit.Hints("enter", "review")...)
	}
	if f.removed != nil && f.field != fieldMatch {
		h = append(h, kit.Hints("u", "undo")...)
	}
	if f.edited() {
		h = append(h, kit.Hints("esc", "reset rules")...)
	}
	return h
}

func (f *cleanup) Handle(k keymap.Key) bool {
	if f.asking {
		f.confirm(k)
		return true
	}
	switch k.Name {
	case "tab", "down", "backtab", "up":
		step := 1
		if k.Name == "backtab" || k.Name == "up" {
			step = fieldCount - 1
		}
		f.leave()
		f.field = (f.field + step) % fieldCount
		return true
	case "esc":
		if !f.edited() {
			return false
		}
		f.age, f.dirty, f.err = 0, false, ""
		f.match.Clear()
		return true
	case "enter":
		f.leave()
		switch {
		case f.field != fieldReview:
			f.field++
		case f.err == "":
			if n, _ := f.going(); n == 0 {
				f.err = "These rules match no worktree."
			} else {
				f.asking = true
				f.typed.Clear()
			}
		}
		return true
	}
	if f.field == fieldMatch {
		if !f.match.Key(k) {
			return false
		}
		f.err = ""
		return true
	}
	switch {
	case k.Name == "u" && f.removed != nil:
		f.trees, f.removed = f.removed, nil
		f.toast.OK("restored")
		return true
	case f.field == fieldAge && (k.Name == "left" || k.Name == "h"):
		f.age = max(f.age-1, 0)
	case f.field == fieldAge && (k.Name == "right" || k.Name == "l" || k.Name == "space"):
		f.age = (f.age + 1) % len(ages)
	case f.field == fieldDirty && k.Name == "space":
		f.dirty = !f.dirty
	default:
		return false
	}
	f.err = ""
	return true
}

// leave validates a field when the focus leaves it, not while it is typed.
func (f *cleanup) leave() {
	if f.field == fieldMatch && strings.Contains(f.match.Text(), " ") {
		f.err = "A branch name has no spaces."
	}
}

func (f *cleanup) confirm(k keymap.Key) {
	n, mb := f.going()
	switch k.Name {
	case "esc":
		f.asking = false
		f.toast.Clear()
	case "enter":
		if f.typed.Text() != strconv.Itoa(n) {
			f.toast.Warn("type " + strconv.Itoa(n) + " to remove")
			return
		}
		f.removed = slices.Clone(f.trees)
		f.trees = slices.DeleteFunc(f.trees, func(w worktree) bool { return f.keeps(w) == "" })
		f.asking = false
		f.toast.OK("removed " + strconv.Itoa(n) + " worktrees, freed " + size(mb))
	default:
		f.typed.Key(k)
	}
}

func size(mb int) string {
	if mb >= 1000 {
		return strconv.Itoa(mb/1000) + "." + strconv.Itoa(mb%1000/100) + " GB"
	}
	return strconv.Itoa(mb) + " MB"
}

func (f *cleanup) Tick(now time.Time) bool { return f.toast.Tick(now) }

func (f *cleanup) Draw(p kit.Pen) {
	c := p.Pal()
	p.Bold(1, 0, "Clean up merged worktrees", c.Text)
	check := "[ ] skip them"
	if f.dirty {
		check = "[x] remove them too"
	}
	for i, label := range []string{"Merged for", "Branch has", "Dirty trees"} {
		y, on := 2+i, f.field == i && !f.asking
		fg := c.TextDim
		if on {
			fg = c.Text
			p.Bold(1, y, "▸", p.Focus())
		}
		p.Put(3, y, label, fg)
		switch i {
		case fieldAge:
			p.Put(16, y, "‹ "+ages[f.age].label+" ›", c.Text)
		case fieldMatch:
			f.match.Draw(p, 16, y, min(p.W()-18, 32), on, "any branch")
		case fieldDirty:
			p.Put(16, y, check, c.Text)
		}
	}
	n, mb := f.going()
	f.drawList(p.Sub(1, 6, min(p.W()-2, 64), p.H()-9))
	y, x := p.H()-3, 1
	if f.field == fieldReview && !f.asking {
		p.Sub(1, y, 18, 1).Select(0, true).Put(1, 0, "Review removal", c.Text)
		x = 19
	} else {
		x = p.Put(x, y, "[ Review removal ]", c.Text)
	}
	p.Cell(x+2, y, p.W()-x-3, strconv.Itoa(n)+" of "+strconv.Itoa(len(f.trees))+" go · "+size(mb), c.TextDim)
	if f.err != "" {
		p.Put(1, p.H()-2, "✗ "+f.err, c.Rose)
	}
	if !f.asking {
		f.toast.Draw(p, 1, p.H()-1, p.W()-2)
		return
	}
	in := p.Modal(min(p.W()-4, 54), 7, "Remove worktrees")
	in.Cell(0, 0, in.W(), "Remove "+strconv.Itoa(n)+" worktrees and free "+size(mb)+"?", c.Text)
	in.Cell(0, 1, in.W(), "Branches stay. u restores the folders.", c.TextDim)
	x = in.Put(0, 3, "Type "+strconv.Itoa(n)+" to remove: ", c.Text)
	f.typed.Draw(in, x, 3, in.W()-x, true, "")
	f.toast.Draw(in, 0, 4, in.W())
}

func (f *cleanup) drawList(p kit.Pen) {
	c := p.Pal()
	p.Put(0, 0, "Branch", c.TextDim)
	p.Right(p.W()-19, 0, 8, "Size", c.TextDim)
	p.Put(p.W()-9, 0, "Result", c.TextDim)
	for i, w := range f.trees {
		y := i + 1
		if y == p.H()-1 && i < len(f.trees)-1 {
			p.Put(0, y, "⋯ "+strconv.Itoa(len(f.trees)-i)+" more", c.TextDim)
			break
		}
		why, name, fg := f.keeps(w), c.Text, c.Rose
		result := "goes"
		if why != "" {
			result, name, fg = why, c.Muted, c.Muted
		}
		p.Cell(0, y, p.W()-20, w.branch, name)
		p.Right(p.W()-19, y, 8, size(w.mb), name)
		p.Put(p.W()-9, y, result, fg)
	}
}
