package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

// sideFrame is an immutable drawing snapshot. Selection and scrolling stay
// live, while lines, keyboard targets and the accordion share one layout.
type sideFrame struct {
	layout      domain.PageLayout
	rows, lines []sideRow
	fixed       int
	targets     []string
	nav         page.SideNav
	activeFirst bool
	until       time.Time
}

type sideStamp struct {
	snapshot                                       *store.Snapshot
	pid                                            pageID
	width, height                                  int
	open, tasks, unified, activeFirst, unread      bool
	held                                           *domain.PageLayout
	order, numbers, revision, closed               string
	here, reading, search, project, tag, workspace string
	activeMinute                                   int64
	runs, dirty, asks                              int
	paneActive, paneWaiting, paneDone              int
	actions                                        string
	subagents                                      uint64 // which items have the line of subagents
}

type sideProjection struct {
	busy      <-chan sideFrame
	stamp     sideStamp
	displayed sideStamp
	provider  page.SideNav
	shown     sideFrame
	valid     bool
}

// sameNav compares the presentation, including selection changes which can
// happen without a write. Record contents are versioned by the snapshot.
func sameNav(a, b page.SideNav) bool {
	return a.Title == b.Title && slices.EqualFunc(a.Sections, b.Sections, func(x, y page.SideNavSection) bool {
		return x.ID == y.ID && x.Title == y.Title && x.Tone == y.Tone && x.Count == y.Count &&
			slices.EqualFunc(x.Items, y.Items, func(i, j page.SideNavItem) bool {
				return i.ID == j.ID && i.Active == j.Active && i.Label == j.Label && i.Badge == j.Badge &&
					i.Icon == j.Icon && i.Tone == j.Tone && i.BarTone == j.BarTone && i.BadgeTone == j.BadgeTone &&
					i.Record.Ref() == j.Record.Ref()
			})
	})
}

// A single buffered delivery prevents stale work from piling up. A data
// refresh may show the last drawing while a new one is prepared. Never use
// another page's targets or a layout from before a collapse or resize.
func (p *sideProjection) request(key sideStamp, nav page.SideNav, now time.Time, start func(chan<- sideFrame)) sideFrame {
	select {
	case done := <-p.busy:
		p.busy = nil
		p.shown, p.displayed, p.valid = done, p.stamp, true
	default:
	}
	if p.stamp.pid != key.pid || p.stamp.width != key.width || p.stamp.height != key.height ||
		p.stamp.open != key.open || p.stamp.tasks != key.tasks || p.stamp.unified != key.unified ||
		p.stamp.activeFirst != key.activeFirst ||
		p.stamp.search != key.search || p.stamp.project != key.project || p.stamp.tag != key.tag ||
		p.stamp.held != key.held || p.stamp.order != key.order || p.stamp.closed != key.closed ||
		p.stamp.actions != key.actions || p.stamp.workspace != key.workspace {
		p.valid = false
	}
	if p.busy == nil && (!p.valid || p.stamp != key || !sameNav(p.provider, nav) ||
		!p.shown.until.IsZero() && !now.Before(p.shown.until)) {
		result := make(chan sideFrame, 1)
		p.busy, p.stamp, p.provider = result, key, nav
		start(result)
	}
	if p.valid {
		return p.shown
	}
	return sideFrame{}
}

func (a *App) plannedSideTabs(w, h int, actions []sideAction) sideFrame {
	in, view, held := a.sideCounts(), a.pageOrderView(), a.moves.holding()
	pid := a.sideNavPage()
	unified, activeFirst, open, tasks := a.unifiedSideNavActive(), a.ui.sideNavActiveFirstOn(pid), a.pagesAccordionOpen(), a.sideTabs.IsOpen(domain.PagesTask)
	var nav page.SideNav
	if unified && (w > foldedTabs || a.sideTabsFocused()) {
		nav = a.providedNav(pid)
	}
	unread := w > foldedTabs && a.needsUnreadNav(pid, nav)
	workspace := ""
	if unread && pid == pageAgents {
		workspace = a.agentsFacts().Extra["workspace"]
	}
	var activeMinute int64
	if unread && a.ui.settingBool(domain.ActivePanesOnlySetting, false) {
		activeMinute = in.Now.Truncate(time.Minute).Unix()
	}
	project := func(worker *App) sideFrame {
		return worker.planSideFrame(in, view, held, actions, nav, open, w <= foldedTabs, unified, activeFirst, tasks, unread, workspace)
	}
	if !a.projecting {
		return project(a)
	}
	var buttons string
	for _, act := range actions {
		buttons += act.id + "\x00"
	}
	paneActive, paneWaiting, paneDone := a.livePaneStatusCounts()
	key := sideStamp{
		snapshot: a.reads.shown().Projection().Latest(), pid: pid, width: w, height: h,
		open: open, tasks: tasks, unified: unified, activeFirst: activeFirst, unread: unread, held: held, workspace: workspace, activeMinute: activeMinute,
		order: view.Text, numbers: view.Numbers, revision: a.projectionRevision(), closed: strings.Join(view.Closed, "\n"),
		here: in.Here, reading: in.Reading, search: a.ui.pageSearch(), project: a.ui.activeProject(), tag: a.ui.activeTag(),
		runs: in.Runs, dirty: in.Dirty, asks: in.NewAsks,
		paneActive: paneActive, paneWaiting: paneWaiting, paneDone: paneDone,
		actions: buttons, subagents: newPageSnapshot(a).SubagentStamp(),
	}
	return a.sidePlan.request(key, nav, in.Now, func(result chan<- sideFrame) {
		worker := a.projectionHost(in.Now)
		a.inBackground(func(context.Context) { result <- project(worker) })
	})
}

func (a *App) planSideFrame(in domain.PageListInput, view domain.PageOrderView, held *domain.PageLayout, actions []sideAction, nav page.SideNav, open, folded, unified, activeFirst, tasks, unread bool, workspace string) sideFrame {
	var out sideFrame
	if held != nil {
		out.layout = *held
	} else {
		in = a.pageListInput(in, tasks)
		out.layout = view.Layout(in.OrderRows())
		// An expiry can change the list or a badge without a write.
		expire := func(t time.Time) {
			if t.After(in.Now) && (out.until.IsZero() || t.Before(out.until)) {
				out.until = t
			}
		}
		for _, rec := range in.Pages {
			until, _ := domain.PageTabUntil(rec, in.Now, in.Keep)
			expire(until)
		}
		for _, rec := range a.ui.cachedPulls() {
			_, until := domain.PullAway(rec, in.Now)
			expire(until)
		}
	}
	if unread {
		nav = a.unreadNav(workspace)
	}
	out.nav = nav
	out.activeFirst = activeFirst && unified && !folded && hasSideNavItems(nav)
	out.rows = planSideRows(out.layout, view, tasks)
	out.targets = a.ui.sideNavTargets(out.rows, actions, open, out.activeFirst, nav)
	out.lines, out.fixed = sideLines(out.rows, out.layout, nav, open, folded, unified, out.activeFirst, tasks, a.sideItemHasSubagentLine)
	return out
}

// Navigation uses what was drawn. After an edit or a change of view, a direct
// action can resolve against the new state before the next frame arrives.
func (a *App) drawnRail() (sideFrame, bool) {
	if !a.projecting || !a.ui.sideTabsOn() {
		return sideFrame{}, false
	}
	return a.sidePlan.current(a.sideNavPage(), a.reads.shown().Projection().Latest(), a.moves.holding(), a.pageOrderView().Text, a.pagesAccordionOpen(), a.sideTabs.IsOpen(domain.PagesTask), a.ui.sideNavActiveFirstOn(a.sideNavPage()))
}

func (p *sideProjection) current(pid pageID, snapshot *store.Snapshot, held *domain.PageLayout, order string, open, tasks, activeFirst bool) (sideFrame, bool) {
	k := p.displayed
	return p.shown, p.valid && k.snapshot == snapshot && k.pid == pid && k.open == open && k.tasks == tasks && k.activeFirst == activeFirst && k.held == held && k.order == order && k.width > foldedTabs
}
