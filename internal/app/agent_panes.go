package app

import (
	"context"
	"slices"
	"strings"
	"time"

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

// selectedAgentPane is the pane that is selected on the Agents page. The page can show fewer
// panes than the workspace has, and in another order, so its row says nothing about ours.
func (a *App) selectedAgentPane() (mux.PaneInfo, bool) {
	panes := a.visibleWorkspacePanes()
	id := a.agentsFacts().Extra["pane"]
	if i := slices.IndexFunc(panes, func(p mux.PaneInfo) bool { return p.ID == id }); i >= 0 {
		return panes[i], true
	}
	if len(panes) == 0 && a.mux != nil {
		panes = a.mux.List()
	}
	if len(panes) == 0 {
		return mux.PaneInfo{}, false
	}
	return a.enrichPaneInfo(panes[clampIdx(a.agentPane(), len(panes))]), true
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
	hideExited := a.ui.settingString("ui.pane_on_exit", "remove") != "detach"
	var out []mux.PaneInfo
	for _, p := range a.mux.List() {
		p = a.enrichPaneInfo(p)
		if hideExited && p.Status == "exited" {
			continue
		}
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
	keysTo, attached := a.ui.attachedTerminal()
	for _, p := range a.workspacePanes(taskID) {
		off, history := a.paneScroll(p.ID)
		out = append(out, page.Pane{Record: a.livePaneRecord(p), Task: p.TaskID, Scrolled: off, History: history, Waiting: a.paneWaiting(p.ID), Edge: a.decisionEdge(p.ID, time.Now()), Attached: attached && keysTo == p.ID})
	}
	return out
}

func (a *App) paneScroll(id string) (off, history int) {
	return a.terms.scrollInfo(id)
}

func (a *App) paneLayout() string { return a.ui.muxLayout }

// reconcileExitedPanes handles exited terminals according to setting:ui.pane_on_exit:
// - always auto-detaches if the user was attached to a pane whose process exited;
// - in "remove" mode (default), hides/closes exited panes on Agents and focuses the next live pane;
// - in "detach" mode, leaves exited panes visible in normal mode.
func (a *App) reconcileExitedPanes() {
	if a.mux == nil {
		return
	}
	mode := a.ui.settingString("ui.pane_on_exit", "remove")
	detachedID := ""
	if pid, attached := a.ui.attachedTerminal(); attached && pid != "" {
		if info, ok := a.mux.Get(pid); !ok || info.Status == "exited" {
			a.ui.detachTerminal()
			detachedID = pid
		}
	}
	if mode == "detach" {
		if detachedID != "" {
			a.setStatus("Pane exited — auto-detached (ui.pane_on_exit=detach)", false)
		}
		return
	}

	// Only reap exited PTY sessions on backends that implement full terminal sessions
	// (real mux.Multiplexer or daemon.Client), and only while on Agents or for the pane
	// that just auto-detached, so Feed/Tasks history views keep their records intact.
	type liveSessionBackend interface {
		SnapshotHistory(paneID string) (mux.PaneHistory, error)
	}
	canClose := false
	if _, ok := a.mux.(liveSessionBackend); ok {
		canClose = true
	}

	removed := 0
	if a.ui.onPage(pageAgents) || detachedID != "" {
		for _, p := range a.mux.List() {
			if p.Status != "exited" {
				continue
			}
			if a.ui.onPage(pageReplay) && a.replay != nil && a.replay.pane() == p.ID {
				continue
			}
			if !a.ui.onPage(pageAgents) && p.ID != detachedID {
				continue
			}
			if canClose {
				_ = a.mux.Close(p.ID)
			}
			removed++
		}
	}
	if removed > 0 || detachedID != "" {
		a.tell(pageAgents, page.Settle{})
		if removed > 0 {
			a.setStatus("Pane exited — removed and focused next", false)
		} else {
			a.setStatus("Pane exited — auto-detached", false)
		}
	}
}

// quickSpawnAndAttachTerminal launches a new shell terminal in taskID (or active project)
// and immediately focuses and attaches to it in live PTY mode.
func (a *App) quickSpawnAndAttachTerminal(taskID string) {
	if a.dispatcher == nil {
		a.setStatus("Dispatcher unavailable", true)
		return
	}
	args := map[string]any{"harness": "shell"}
	if strings.TrimSpace(taskID) != "" {
		args["taskId"] = strings.TrimSpace(taskID)
	} else if activeProj := a.activeProjectID(); activeProj != "" {
		args["projectId"] = activeProj
	}
	res, err := a.dispatcher.Execute(context.Background(), "pane.spawn", args)
	if err != nil {
		a.setStatus("New terminal failed: "+err.Error(), true)
		return
	}
	a.refreshCacheIfNeeded()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		a.tell(pageAgents, agents.Jump(rec.ID))
		a.attachLivePane(rec.ID)
		return
	}
	a.setStatus(res.Message, false)
}

// drawPageTerminal keeps a page's terminal for renderTermViewports. It is live only if keys
// go to it now.
func (a *App) drawPageTerminal(t page.Terminal, pal render.Palette) {
	focused := t.Focused && a.ui.overlay == overlayNone
	attached := a.ui.activeTermPaneID
	hdrBG := pal.Surface
	if focused {
		hdrBG = pal.FocusBg
	}
	a.registerTermViewport(termViewport{
		paneID:     t.Pane,
		rect:       t.Area,
		window:     t.Window,
		headerRect: t.Header,
		bg:         a.queueBg(t.Pane, pal),
		headerBG:   hdrBG,
		focused:    focused,
		live:       focused && a.ui.majorMode == "terminal" && (attached == "" || attached == t.Pane),
		label:      "pane",
	})
}
