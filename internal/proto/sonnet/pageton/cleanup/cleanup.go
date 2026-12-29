// Package cleanup is the worktree list and the dialogs that guard removal.
package cleanup

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

const (
	removeBeat = 350 * time.Millisecond
	// word is what a removal that loses work must be answered with.
	word = "remove"
)

type tree struct {
	branch string
	state  string // merged, dirty or active
	note   string
	mb     int
	days   int
}

func trees() []tree {
	return []tree{
		{"lane/worktree-gc", "merged", "PR #316 merged", 312, 1},
		{"lane/docs-handoff", "merged", "PR #314 merged", 96, 2},
		{"proto/contract", "merged", "in v0.4.0", 208, 2},
		{"lane/keymap-audit", "dirty", "3 files not committed", 341, 0},
		{"lane/daemon-mux", "active", "p-41 is working here", 518, 0},
		{"fix/vt-resize", "merged", "PR #311 merged", 287, 6},
		{"lane/store-migrate", "active", "p-43 is working here", 604, 0},
		{"spike/sixel", "dirty", "1 file not committed", 129, 19},
	}
}

type sheet int

const (
	sheetNone sheet = iota
	sheetInfo
	sheetConfirm
)

type cleanup struct {
	toast  *kit.Toast
	beat   kit.Beat
	trees  []tree
	cursor kit.Cursor
	marked map[string]bool
	open   sheet
	typed  kit.Input
	queue  []string
	total  int
	freed  int
	frame  int
}

// New is the worktree list and its dialogs.
func New() proto.Component {
	toast := &kit.Toast{}
	c := &cleanup{toast: toast, trees: trees(), marked: map[string]bool{}, typed: kit.NewInput("")}
	return shell.New(proto.KindOverlay, "Worktree cleanup", "Dialogs that name their target: y for merged work, a typed word when work would be lost.", toast, c)
}

// targets are the marked trees, or the one under the cursor.
func (c *cleanup) targets() []tree {
	var out []tree
	for _, t := range c.trees {
		if c.marked[t.branch] {
			out = append(out, t)
		}
	}
	if len(out) == 0 && len(c.trees) > 0 {
		out = append(out, c.trees[c.cursor.At(len(c.trees))])
	}
	return out
}

func risky(ts []tree) bool {
	return slices.ContainsFunc(ts, func(t tree) bool { return t.state != "merged" })
}

func (c *cleanup) Crumbs() []string { return []string{"Bright", "Worktrees"} }
func (c *cleanup) Typing() bool     { return c.open == sheetConfirm && risky(c.targets()) }

func (c *cleanup) State(p kit.Pen) (string, vt.Color) {
	if len(c.queue) > 0 {
		return kit.Spinner(c.frame) + " removing", p.Pal().Cyan
	}
	if len(c.marked) > 0 {
		return fmt.Sprintf("◆ %d marked", len(c.marked)), p.Pal().Text
	}
	return "● ready", p.Pal().Emerald
}

func (c *cleanup) Context() string {
	if len(c.queue) > 0 {
		done := c.total - len(c.queue)
		return fmt.Sprintf("%s %d of %d · esc stops", strings.Repeat("█", done)+strings.Repeat("░", len(c.queue)), done, c.total)
	}
	mb := 0
	for _, t := range c.trees {
		mb += t.mb
	}
	return fmt.Sprintf("%d worktrees · %d MB · %d MB freed", len(c.trees), mb, c.freed)
}

func (c *cleanup) Keys() []proto.Hint {
	switch {
	case c.open == sheetInfo:
		return kit.Hints("x", "remove", "esc", "close")
	case c.open == sheetConfirm && risky(c.targets()):
		return kit.Hints("type", word, "enter", "confirm", "esc", "cancel")
	case c.open == sheetConfirm:
		return kit.Hints("y", "remove", "n/esc", "cancel")
	case len(c.queue) > 0:
		return kit.Hints("esc", "stop after this one", "j/k", "move")
	case len(c.trees) == 0:
		return kit.Hints("r", "bring the samples back")
	}
	keys := kit.Hints("j/k", "move", "space", "mark", "a", "mark merged", "enter", "details", "x", "remove")
	if len(c.marked) > 0 {
		keys = append(keys, proto.Hint{Key: "esc", Label: "unmark"})
	}
	return keys
}

func (c *cleanup) ask() {
	c.open = sheetConfirm
	c.typed.Clear()
}

// confirm queues the targets; Tick removes them one at a time.
func (c *cleanup) confirm() {
	for _, t := range c.targets() {
		c.queue = append(c.queue, t.branch)
	}
	c.total, c.open = len(c.queue), sheetNone
	clear(c.marked)
}

func (c *cleanup) Handle(k keymap.Key) bool {
	switch c.open {
	case sheetConfirm:
		return c.answer(k)
	case sheetInfo:
		switch k.Name {
		case "esc", "enter":
			c.open = sheetNone
		case "x":
			c.ask()
		}
		return true
	}
	n := len(c.trees)
	switch {
	case c.cursor.Key(k, n):
	case len(c.queue) > 0:
		if k.Name != "esc" {
			return false
		}
		left := len(c.queue)
		c.queue = nil
		c.toast.Warn(fmt.Sprintf("stopped: %d left in place", left))
	case n == 0:
		if k.Name != "r" {
			return false
		}
		c.trees, c.freed = trees(), 0
	case k.Name == "space":
		b := c.trees[c.cursor.At(n)].branch
		if c.marked[b] {
			delete(c.marked, b)
		} else {
			c.marked[b] = true
		}
		c.cursor.Set(min(c.cursor.At(n)+1, n-1))
	case k.Name == "a":
		for _, t := range c.trees {
			if t.state == "merged" {
				c.marked[t.branch] = true
			}
		}
	case k.Name == "enter":
		c.open = sheetInfo
	case k.Name == "x":
		c.ask()
	case k.Name == "esc" && len(c.marked) > 0:
		clear(c.marked)
	default:
		return false
	}
	return true
}

// answer keeps the dialog's focus: no key reaches the list while it is open.
func (c *cleanup) answer(k keymap.Key) bool {
	if k.Name == "esc" {
		c.open = sheetNone
		return true
	}
	if !risky(c.targets()) {
		// Anything that is not y cancels.
		if k.Name == "y" {
			c.confirm()
		} else {
			c.open = sheetNone
		}
		return true
	}
	if k.Name == "enter" {
		if c.typed.Text() == word {
			c.confirm()
		} else {
			c.toast.Warn("type " + word + " to confirm, or esc")
		}
		return true
	}
	c.typed.Key(k)
	return true
}

func (c *cleanup) Tick(now time.Time) bool {
	if len(c.queue) == 0 || !c.beat.Step(now, removeBeat) {
		return false
	}
	branch := c.queue[0]
	c.queue = c.queue[1:]
	if i := slices.IndexFunc(c.trees, func(t tree) bool { return t.branch == branch }); i >= 0 {
		c.freed += c.trees[i].mb
		c.trees = slices.Delete(c.trees, i, i+1)
	}
	c.frame++
	if len(c.queue) == 0 {
		c.toast.OK(fmt.Sprintf("removed %d · %d MB freed in all", c.total, c.freed))
	}
	return true
}

func (c *cleanup) Body(p kit.Pen) {
	pal := p.Pal()
	if len(c.trees) == 0 {
		shell.Empty(p, "No worktrees left", "r brings the samples back")
		return
	}
	nameW := min(max(p.W()-30, 16), 22)
	stateAt := 4 + nameW + 2
	p.Put(4, 0, "branch", pal.Muted)
	p.Put(stateAt, 0, "state", pal.Muted)
	p.Right(stateAt+8, 0, 7, "size", pal.Muted)
	noteAt := stateAt + 24
	if p.W() > noteAt+12 {
		p.Put(stateAt+17, 0, "age", pal.Muted)
		p.Put(noteAt, 0, "why", pal.Muted)
	}
	list := p.Sub(0, 1, p.W(), p.H()-1)
	from, to := c.cursor.Window(len(c.trees), list.H())
	for y, t := range c.trees[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == c.cursor.At(len(c.trees)) {
			row = list.Select(y, c.open == sheetNone)
			row.Put(0, 0, "▸", p.Focus())
		}
		if c.marked[t.branch] {
			row.Put(2, 0, "◆", pal.Text)
		}
		state, fg := t.state, pal.TextDim
		switch t.state {
		case "dirty":
			state, fg = "! dirty", pal.Amber
		case "active":
			state, fg = "● active", pal.Cyan
		}
		row.Cell(4, 0, nameW, t.branch, pal.Text)
		row.Cell(stateAt, 0, 8, state, fg)
		row.Right(stateAt+8, 0, 7, fmt.Sprintf("%d MB", t.mb), pal.TextDim)
		if row.W() > noteAt+12 {
			row.Right(stateAt+17, 0, 3, fmt.Sprintf("%dd", t.days), pal.TextDim)
			row.Cell(noteAt, 0, row.W()-noteAt, t.note, pal.TextDim)
		}
	}
	switch c.open {
	case sheetInfo:
		t := c.trees[c.cursor.At(len(c.trees))]
		shell.Confirm(p, t.branch, []string{
			"state   " + t.state + " — " + t.note,
			fmt.Sprintf("size    %d MB", t.mb),
			fmt.Sprintf("age     %d days", t.days),
			"path    .worktrees/" + t.branch[strings.LastIndex(t.branch, "/")+1:],
		}, "x remove   esc close")
	case sheetConfirm:
		c.confirmSheet(p)
	}
}

func (c *cleanup) confirmSheet(p kit.Pen) {
	ts := c.targets()
	var lines []string
	mb := 0
	for i, t := range ts {
		mb += t.mb
		if i < 4 {
			line := "  " + t.branch
			if t.state != "merged" {
				line = "! " + t.branch + " — " + t.note
			}
			lines = append(lines, line)
		}
	}
	if len(ts) > 4 {
		lines = append(lines, fmt.Sprintf("  and %d more", len(ts)-4))
	}
	lines = append(lines, "", fmt.Sprintf("frees %d MB · cannot be undone", mb))
	answer := "y remove   n cancel"
	if risky(ts) {
		answer = "type " + word + ": " + c.typed.Text() + "▏  enter · esc"
	}
	title := "Remove 1 worktree?"
	if len(ts) != 1 {
		title = fmt.Sprintf("Remove %d worktrees?", len(ts))
	}
	shell.Confirm(p, title, lines, answer)
}
