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
	sidebar        bool      // the sidebar has the focus, not the terminals
	zoomed         bool
}

// Spec registers the page. Its keys are all in the catalog.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return &Page{} }}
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

// Facts puts the workspace's task in Extra["workspace"].
func (p *Page) Facts(s page.Snapshot) page.Facts {
	panes := s.Workspace(p.task)
	n := len(panes)
	f := page.Facts{
		Pane:   p.pane,
		Cursor: p.paneCursor(n, s.PaneLayout()),
		Extra:  map[string]string{"focus": "terminals", "workspace": p.task},
	}
	if p.sidebar {
		f.Extra["focus"] = "sidebar"
	}
	if p.zoomed {
		f.Extra["zoomed"] = "true"
	}
	if n == 0 {
		return f
	}
	pane := panes[clamp(p.pane, n)]
	f.Focused, f.HasFocused = pane.Record, true
	if p.sidebar {
		arts := s.Artifacts(pane.Record.ID, pane.Task)
		f.Cursor = page.Cursor{At: p.artifact, Size: len(arts), Chrome: 10, RowHeight: 1}
		if len(arts) > 0 {
			f.Focused = arts[clamp(p.artifact, len(arts))]
		}
	}
	return f
}

// paneCursor is the cursor over n panes.
func (p *Page) paneCursor(n int, layout string) page.Cursor {
	c := page.Cursor{At: p.pane, Size: n, Chrome: 3, RowHeight: 1000} // one row fills the page
	switch {
	case p.zoomed:
	case layout == "grid":
		c.Columns, c.RowHeight = 2, 10
	case layout == "columns":
		c.Columns = max(1, min(n, 4))
	}
	return c
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		p.command(in)
	case page.Select:
		if p.sidebar && len(s.Workspace(p.task)) > 0 {
			p.artifact = in.Index
		} else {
			p.pane = in.Index
		}
	case page.Column:
		if !p.sidebar {
			p.pane = clamp(p.pane+in.Step, len(s.Workspace(p.task)))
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

func (p *Page) command(c page.Command) {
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
	}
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

// settle scrolls the sidebar to its cursor.
func (p *Page) settle(size page.Settle, s page.Snapshot) {
	panes := s.Workspace(p.task)
	_, side, ok := p.split(size.W, size.H)
	if !ok || side == 0 || len(panes) == 0 {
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
