package app

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/render"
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
	id := ""
	if a.ui.onPage(pageByPane) || a.ui.panesReplacesAgents() && !a.ui.onPage(pageAgents) {
		if f, ok := a.factsOf(pageByPane); ok {
			id = f.Extra["pane"]
		}
	}
	if id == "" {
		id = a.agentsFacts().Extra["pane"]
	}
	if i := slices.IndexFunc(panes, func(p mux.PaneInfo) bool { return p.ID == id }); i >= 0 {
		return panes[i], true
	}
	if len(panes) == 0 && a.mux != nil {
		panes = a.mux.List()
	}
	if len(panes) == 0 {
		return mux.PaneInfo{}, false
	}
	return a.lib.enrichPaneInfo(panes[clampIdx(a.agentPane(), len(panes))]), true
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
	keepUnassigned := a.ui.settingBool("ui.project_filter_keep_unassigned", true)
	hideExited := a.ui.settingString("ui.pane_on_exit", "remove") != "detach"
	var out []mux.PaneInfo
	for _, p := range a.mux.List() {
		p = a.lib.enrichPaneInfo(p)
		if hideExited && p.Status == "exited" {
			continue
		}
		if projFilter != "" {
			inProj := p.ProjectID == projFilter || members[domain.Ref{Kind: "pane", ID: p.ID}]
			if !inProj && p.TaskID != "" {
				inProj = members[domain.Ref{Kind: "task", ID: p.TaskID}]
			}
			if !inProj && !(keepUnassigned && a.lib.paneHasNoProject(p)) {
				continue
			}
		}
		if taskID == "" || p.TaskID == taskID || slices.Contains(a.lib.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}), taskID) {
			out = append(out, p)
		}
	}
	return out
}

// paneHasNoProject is whether a live pane is in no project, by itself or through its task.
func (l *library) paneHasNoProject(p mux.PaneInfo) bool {
	return p.ProjectID == "" && len(l.projectsForRecord(domain.Ref{Kind: "pane", ID: p.ID})) == 0 &&
		(p.TaskID == "" || len(l.projectsForRecord(domain.Ref{Kind: "task", ID: p.TaskID})) == 0)
}

func (a *App) workspace(taskID string) []page.Pane {
	var out []page.Pane
	keysTo, attached := a.ui.attachedTerminal()
	for _, p := range a.workspacePanes(taskID) {
		off, history := a.paneScroll(p.ID)
		out = append(out, page.Pane{Record: a.mail.livePaneRecord(p), Task: p.TaskID, Scrolled: off, History: history, Waiting: a.mail.paneWaiting(p.ID), Edge: a.decisionEdge(p.ID, time.Now()), Attached: attached && keysTo == p.ID})
	}
	return out
}

func (a *App) paneScroll(id string) (off, history int) {
	return a.terms.scrollInfo(id)
}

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
		if info, ok := a.livePane(pid); !ok || info.Status == "exited" {
			a.ui.detachTerminal()
			detachedID = pid
		}
	}
	if mode == "detach" {
		if detachedID != "" {
			a.ui.setStatus("Pane exited — auto-detached (ui.pane_on_exit=detach)", false)
		}
		return
	}

	type liveSessionBackend interface {
		SnapshotHistory(paneID string) (mux.PaneHistory, error)
	}
	_, canClose := a.mux.(liveSessionBackend)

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
			if canClose && !a.async.ClosePane(a.mux, p.ID, a.markDirty) {
				continue
			}
			removed++
		}
	}
	if removed > 0 || detachedID != "" {
		a.tell(pageAgents, page.Settle{})
		if removed > 0 {
			a.ui.setStatus("Pane exited — removed and focused next", false)
		} else {
			a.ui.setStatus("Pane exited — auto-detached", false)
		}
	}
}

// quickSpawnAndAttachTerminal launches a new shell terminal in taskID (or active project)
// and immediately focuses and attaches to it in live PTY mode.
func (a *App) quickSpawnAndAttachTerminal(taskID string) {
	if a.dispatcher == nil {
		a.ui.setStatus("Dispatcher unavailable", true)
		return
	}
	args := map[string]any{"harness": "shell"}
	if strings.TrimSpace(taskID) != "" {
		args["taskId"] = strings.TrimSpace(taskID)
	} else if activeProj := a.ui.activeProjectID(); activeProj != "" {
		args["projectId"] = activeProj
	}
	res, err := a.execute(context.Background(), "pane.spawn", args)
	if err != nil {
		a.ui.setStatus("New terminal failed: "+err.Error(), true)
		return
	}
	a.refreshCacheIfNeeded()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		a.attachLivePane(rec.ID)
		return
	}
	a.ui.setStatus(res.Message, false)
}

// drawPageTerminal keeps a page's terminal for renderTermViewports. It is live only if keys
// go to it now.
func (a *App) drawPageTerminal(t page.Terminal, pal render.Palette) {
	focused := t.Focused && !a.ui.hasOverlay()
	attached := a.ui.attachedPane()
	hdrBG := pal.Surface
	if focused {
		hdrBG = pal.FocusBg
	}
	a.registerTermViewport(termViewport{
		paneID:     t.Pane,
		rect:       t.Area,
		window:     t.Window,
		headerRect: t.Header,
		bg:         a.mail.queueBg(t.Pane, pal),
		headerBG:   hdrBG,
		focused:    focused,
		live:       focused && a.ui.inTerminal() && (attached == "" || attached == t.Pane),
		label:      "pane",
	})
}

// errTerminalHidden is why keys do not go to a pane: nobody would see what they type.
var errTerminalHidden = errors.New("Cannot attach: terminal is hidden")

// cardTerminalView is the view of an expanded card that shows the terminal of its pane.
const cardTerminalView = "2"

// isTerminalVisible is whether the live terminal of a pane is on the screen. It asks the page
// or the card, so it is also right between a change and the next frame.
func (a *App) isTerminalVisible(paneID string) bool {
	return a.terminalVisible(paneID, a.focusFacts())
}

// terminalVisible is isTerminalVisible for a caller that has the facts of the page already.
func (a *App) terminalVisible(paneID string, here page.Facts) bool {
	if info, live := a.livePane(paneID); !live || info.Status == "exited" {
		return false
	}
	on := a.ui.currentPage()
	if a.ui.showsOverlay(overlayCard) {
		card, ok := a.cardModalFacts()
		return ok && card.Extra["view"] == cardTerminalView && (card.Extra["pane"] == paneID || a.ui.drewTerminal(on, paneID))
	}
	if _, modal := a.ui.focusModal(); modal {
		return false // it lies over the page and takes the keys
	}
	return a.pageShowsTerminal(on, here, paneID)
}

// pageShowsTerminal is whether a page with these facts has room for the terminal of a pane.
func (a *App) pageShowsTerminal(on pageID, f page.Facts, paneID string) bool {
	tab := f.Extra["stageTab"]
	switch on {
	case pageByPane:
		drawer := f.Extra["drawer"] == "open"
		if f.Extra["nested"] == "true" {
			drawer = tab == "live" || tab == "overview" && drawer
		}
		return drawer && f.Extra["pane"] == paneID
	case pageAgents:
		if f.Extra["nestedNav"] == "true" && tab != "live" && tab != "grid" {
			return false
		}
		return f.Extra["pane"] == paneID || a.ui.drewTerminal(on, paneID)
	}
	return a.ui.drewTerminal(on, paneID)
}

// focusedTerminalVisible is the fact termVisible: about the focused pane, or on a page that
// focuses something else, about the terminal that has its focus.
func (a *App) focusedTerminalVisible(rec domain.Record, here page.Facts) bool {
	if here.TerminalUnfocused {
		return false
	}
	id := rec.ID
	if a.ui.showsOverlay(overlayCard) {
		id = a.cardModalTargetPane()
	} else if rec.Kind != "pane" {
		id = cmp.Or(here.Extra["pane"], a.ui.focusedTerminal())
	}
	return id != "" && a.terminalVisible(id, here)
}

// revealTerminal puts the terminal of a pane on the screen, on the page of panes if this one
// does not show it. It is false, and the page stays, when that page cannot show it either.
func (a *App) revealTerminal(paneID string) bool {
	if a.isTerminalVisible(paneID) {
		return true
	}
	if a.ui.showsOverlay(overlayCard) {
		return false
	}
	target := a.ui.panesPage()
	if a.ui.onPage(pageAgents) {
		target = pageAgents
	}
	a.tell(target, agents.Jump(paneID))
	a.tell(target, agents.Terminals())
	f, ok := a.factsOf(target)
	if info, live := a.livePane(paneID); !ok || !live || info.Status == "exited" || !a.pageShowsTerminal(target, f, paneID) {
		return false
	}
	if _, modal := a.ui.focusModal(); modal {
		a.closeModal() // it would cover the terminal
	}
	a.ui.standOn(target)
	return true
}

// settleTerminals remembers which terminals this frame shows. Keys that go to one which it
// does not show any more go to Mabuchii again.
func (a *App) settleTerminals() {
	w, h := a.screen.Size()
	shown, focused := a.terms.shown(render.Rect{W: w, H: h}, a.ui.currentOverlayRect())
	a.ui.drewTerminals(shown, focused)
	id, attached := a.ui.attachedTerminal()
	if !attached || id == "" || shown[id] || a.showsCleanChat(id) {
		return
	}
	if a.livePaneAutoReadOn() {
		a.settlePaneRead(id)
	}
	a.ui.detachTerminal()
	a.ui.setStatus("Detached: terminal is hidden", false)
	a.markDirty()
}

// showsCleanChat is whether a clean pane is on the screen. Its chat stands for its terminal,
// also when the setting for the rows of its input box is 0.
func (a *App) showsCleanChat(paneID string) bool {
	if !a.ui.onPage(pageAgents) || a.ui.showsOverlay(overlayCard) {
		return false
	}
	f := a.agentsFacts()
	return f.Extra["noiseFree"] == "true" && f.Extra["pane"] == paneID
}

// shown gives the panes whose terminals have a cell on the screen that no overlay covers, and
// the one of them that has the focus.
func (s *termViewportState) shown(screen, overlay render.Rect) (panes map[string]bool, focused string) {
	for _, vp := range s.viewports {
		if !viewportOnScreen(vp, screen, overlay) {
			continue
		}
		if panes == nil {
			panes = map[string]bool{}
		}
		panes[vp.paneID] = true
		if vp.focused {
			focused = vp.paneID
		}
	}
	return panes, focused
}

func viewportOnScreen(vp termViewport, screen, overlay render.Rect) bool {
	if vp.inOverlay {
		overlay = render.Rect{}
	}
	return len(subtractRect(intersectRect(viewportShown(vp), screen), overlay)) > 0
}

func (a *App) livePanes() iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		if a.mux == nil {
			return
		}
		for _, p := range a.mux.List() {
			if !yield(paneToRecord(p)) {
				return
			}
		}
	}
}
