package app

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/page/agents"
	"bright/internal/render"
)

// The Agents page selects panes. The shell keeps the terminals themselves: their layout,
// scrollback, size and keys.

func (a *App) agentsFacts() page.Facts {
	f, _ := a.factsOf(pageAgents)
	return f
}

// agentPane is the selected row of visibleWorkspacePanes. It can be out of range.
func (a *App) agentPane() int { return a.agentsFacts().Pane }

func (a *App) agentsZoomed() bool { return a.agentsFacts().Extra["zoomed"] == "true" }

func (a *App) agentTerminalsFocused() bool { return a.agentsFacts().Extra["focus"] == "terminals" }

func (a *App) toggleAgentsZoom() bool {
	a.tell(pageAgents, agents.Zoom())
	return a.agentsZoomed()
}

// visibleWorkspacePanes are the panes in the workspace that the Agents page shows.
func (a *App) visibleWorkspacePanes() []mux.PaneInfo {
	return a.workspacePanes(a.agentsFacts().Extra["workspace"])
}

// workspacePanes are the live panes of a task (and active project filter, if any), or all of them without one.
func (a *App) workspacePanes(taskID string) []mux.PaneInfo {
	if a.mux == nil {
		return nil
	}
	projFilter := a.ui.activeProject()
	var members map[domain.Ref]bool
	if projFilter != "" {
		members = a.ui.projectMembers(projFilter)
	}
	var out []mux.PaneInfo
	for _, p := range a.mux.List() {
		p = a.enrichPaneInfo(p)
		if projFilter != "" {
			inProj := p.ProjectID == projFilter || members[domain.Ref{Kind: "pane", ID: p.ID}]
			if !inProj && p.TaskID != "" {
				inProj = members[domain.Ref{Kind: "task", ID: p.TaskID}]
			}
			if !inProj {
				continue
			}
		}
		if taskID == "" || p.TaskID == taskID || slices.Contains(a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}), taskID) {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) workspace(taskID string) []page.Pane {
	var out []page.Pane
	for _, p := range a.workspacePanes(taskID) {
		off, history := a.paneScroll(p.ID)
		out = append(out, page.Pane{Record: a.livePaneRecord(p), Task: p.TaskID, Scrolled: off, History: history})
	}
	return out
}

func (a *App) paneScroll(id string) (off, history int) {
	return a.terms.scrollInfo(id)
}

func (a *App) paneLayout() string { return a.ui.muxLayout }

// drawPageTerminal keeps a page's terminal for renderTermViewports. It is live only if keys
// go to it now.
func (a *App) drawPageTerminal(t page.Terminal, pal render.Palette) {
	focused := t.Focused && a.ui.overlay == overlayNone
	attached := a.ui.activeTermPaneID
	a.registerTermViewport(termViewport{
		paneID:  t.Pane,
		rect:    t.Area,
		bg:      pal.Bg,
		focused: focused,
		live:    focused && a.ui.majorMode == "terminal" && (attached == "" || attached == t.Pane),
		label:   "pane",
	})
}
