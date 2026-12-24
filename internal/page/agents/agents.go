// Package agents is the Agents page: the live terminals of one task's workspace, or of all
// tasks, with the task and artifacts of the selected pane in a sidebar. The shell owns the
// terminals: this page only says where they go.
package agents

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type Page struct {
	task string // the workspace, or "" for all panes
	// pane and artifact are the selected rows. They keep a row that is out of range for
	// when its list grows again.
	pane, artifact int
	artifacts      list.List // the scroll position of the sidebar
	lastW, lastH   int
	sidebar        bool // the sidebar has the focus, not the terminals
	zoomed         bool
}

// Spec registers the page and its empty-slot enter key.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{} },
		Keys: []page.Key{
			{Name: "enter", Mode: "normal", When: "emptySlot==true", EndsCount: true, Intent: page.Command{Name: "spawn_terminal"}},
		},
	}
}

// Workspace is the intent that shows the panes of one task, or all panes without one.
func Workspace(taskID string) page.Intent {
	return page.Show{Record: domain.Record{Kind: "task", ID: taskID}}
}

// Jump is the intent that focuses a pane, in the workspace of all panes if the current one
// does not have it.
func Jump(paneID string) page.Intent {
	return page.Show{Record: domain.Record{Kind: "pane", ID: paneID}}
}

// Pane is the command that selects the pane at row, whichever side has the focus.
func Pane(row int) page.Command { return page.Command{Name: "pane", N: row} }

// Terminals and Sidebar are the commands that focus one side of the page.
func Terminals() page.Command { return page.Command{Name: "terminals"} }
func Sidebar() page.Command   { return page.Command{Name: "sidebar"} }

// Zoom is the command that switches between the selected pane alone and all of them, and
// Unzoom shows all.
func Zoom() page.Command   { return page.Command{Name: "zoom"} }
func Unzoom() page.Command { return page.Command{Name: "unzoom"} }

// hasEmptySlot reports whether the workspace currently exposes a focusable "+ New Terminal"
// slot: always when empty (n == 0), and in 2x2 grid mode when the last page has 3 panes
// leaving the 4th quadrant blank.
func (p *Page) hasEmptySlot(n int, layout string) bool {
	if n == 0 {
		return true
	}
	if p.zoomed {
		return false
	}
	if layout != "" && layout != "grid" {
		return false
	}
	return n%pageSize == 3
}

func (p *Page) slotCount(n int, layout string) int {
	if p.hasEmptySlot(n, layout) {
		return n + 1
	}
	return n
}

func (p *Page) onEmptySlot(n int, layout string) bool {
	if !p.hasEmptySlot(n, layout) {
		return false
	}
	if n == 0 {
		return true
	}
	return clamp(p.pane, p.slotCount(n, layout)) == n
}

// Facts puts the workspace's task in Extra["workspace"].
func (p *Page) Facts(s page.Snapshot) page.Facts {
	panes := s.Workspace(p.task)
	n := len(panes)
	layout := s.PaneLayout()
	slots := p.slotCount(n, layout)
	empty := p.onEmptySlot(n, layout) && !p.sidebar
	f := page.Facts{
		Pane:   p.pane,
		Cursor: p.paneCursor(n, slots, layout),
		Extra:  map[string]string{"focus": "terminals", "workspace": p.task},
	}
	if p.sidebar {
		f.Extra["focus"] = "sidebar"
	}
	if p.zoomed {
		f.Extra["zoomed"] = "true"
	}
	if empty {
		f.Extra["emptySlot"] = "true"
		return f
	}
	if n == 0 {
		return f
	}
	pane := panes[clamp(p.pane, n)]
	f.Focused, f.HasFocused = pane.Record, true
	if p.sidebar {
		arts := s.Artifacts(pane.Record.ID, pane.Task)
		vt, vb := p.artifacts.ViewRange(len(arts))
		f.Cursor = page.Cursor{
			At: p.artifact, Size: len(arts), Chrome: 10, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		if len(arts) > 0 {
			f.Focused = arts[clamp(p.artifact, len(arts))]
		}
	}
	return f
}

func (p *Page) terminalViewRange(n int, layout string) (int, int) {
	if n == 0 {
		return 0, 0
	}
	if p.zoomed || layout == "focus" {
		active := clamp(p.pane, n)
		return active, active
	}
	slots := p.slotCount(n, layout)
	active := clamp(p.pane, slots)
	start, end := 0, n
	if n > pageSize {
		start = active - active%pageSize
		end = min(start+pageSize, n)
	}
	count := end - start
	if p.hasEmptySlot(n, layout) && end == n && count < pageSize {
		end++
	}
	return start, max(start, end-1)
}

// paneCursor is the cursor over slots (panes plus any empty "+ New Terminal" slot).
func (p *Page) paneCursor(n, slots int, layout string) page.Cursor {
	vt, vb := p.terminalViewRange(n, layout)
	c := page.Cursor{
		At: p.pane, Size: slots, Chrome: 3, RowHeight: 1000, // one row fills the page
		ViewTop: vt, ViewBottom: vb, HasViewport: true,
	}
	switch {
	case p.zoomed:
	case layout == "" || layout == "grid":
		c.Columns, c.RowHeight = 2, 10
	case layout == "columns":
		c.Columns = max(1, min(slots, 4))
	}
	return c
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in)
	case page.Select:
		if p.sidebar && len(s.Workspace(p.task)) > 0 {
			p.artifact = in.Index
			if p.lastW > 0 && p.lastH > 0 {
				p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
			}
		} else {
			p.pane = in.Index
		}
	case page.Column:
		if !p.sidebar {
			slots := p.slotCount(len(s.Workspace(p.task)), s.PaneLayout())
			p.pane = clamp(p.pane+in.Step, slots)
		}
	case page.Window:
		return p.window(in.Step)
	case page.Show:
		p.show(in.Record, s)
	case page.Settle:
		p.settle(in, s)
	}
	return nil
}

func (p *Page) command(c page.Command) []page.Effect {
	switch c.Name {
	case "pane":
		p.pane = c.N
	case "terminals":
		p.sidebar = false
	case "sidebar":
		p.sidebar = true
	case "zoom":
		p.zoomed = !p.zoomed
	case "unzoom":
		p.zoomed = false
	case "spawn_terminal":
		return []page.Effect{page.QuickTerminal{TaskID: p.task}}
	}
	return nil
}

func (p *Page) window(step int) []page.Effect {
	if step > 0 {
		p.sidebar = true
		return []page.Effect{page.Status{Text: "Focus -> Pane Context & Artifacts"}}
	}
	if p.sidebar {
		p.sidebar = false
		return []page.Effect{page.Status{Text: "Focus -> Agents Terminals"}}
	}
	return nil
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "task" {
		p.task, p.pane = rec.ID, 0
		return
	}
	p.sidebar = false
	is := func(pane page.Pane) bool { return pane.Record.ID == rec.ID }
	at := slices.IndexFunc(s.Workspace(p.task), is)
	if at < 0 {
		p.task = ""
		at = slices.IndexFunc(s.Workspace(""), is)
	}
	if at >= 0 {
		p.pane = at
	}
}

// settle keeps pane cursor in range when panes exit and scrolls the sidebar to its cursor.
func (p *Page) settle(size page.Settle, s page.Snapshot) {
	if size.W > 0 && size.H > 0 {
		p.lastW, p.lastH = size.W, size.H
	}
	panes := s.Workspace(p.task)
	slots := p.slotCount(len(panes), s.PaneLayout())
	if slots > 0 && p.pane >= slots {
		p.pane = slots - 1
	}
	_, side, ok := p.split(size.W, size.H)
	if !ok || side == 0 || len(panes) == 0 || p.onEmptySlot(len(panes), s.PaneLayout()) {
		return
	}
	pane := panes[clamp(p.pane, len(panes))]
	n := len(s.Artifacts(pane.Record.ID, pane.Task))
	if n == 0 {
		return
	}
	h := size.H - 1
	lines, _ := taskLines(pane.Task, h, s)
	_, first := artifactRows(len(lines), h)
	if first >= h-1 {
		p.artifacts.Reset()
		return
	}
	p.artifacts.Select(p.artifact, n)
	p.artifacts.Settle(n, h-1-first)
}

func clamp(i, n int) int { return max(0, min(i, n-1)) }
