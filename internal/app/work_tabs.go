package app

import (
	"cmp"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// tabOfPage is the Sub of a click on the line of tabs, which means that very tab.
const tabOfPage = 1

// workTab is a page that is a tab of Work. It is left out while its setting is off.
type workTab struct {
	id             pageID
	label, setting string
	key            string // its own key; g u goes to the first tab without one
	aside          bool   // g u does not go to it
}

// workTabs are the tabs of the Work page in their order. Each is a page of its own that knows
// nothing of the others, so a new tab is one line here. What's new is only one of them while a
// setting says so.
var workTabs = []workTab{
	{id: pageCoordination, label: "Coordination", setting: domain.CoordinationPageSetting},
	{id: pageQueues, label: "Queues", setting: "ui.queues_page", aside: true},
	{id: pageDirty, label: "Dirty", setting: domain.DirtyPageSetting, key: "g ~"},
	{id: pageWorktrees, label: "Worktrees"},
	{id: pageRepos, label: "Repos"},
	{id: pageWhatsNew, label: "What's new", setting: domain.WhatsNewPageSetting},
}

// shownWorkTabs are the tabs to show, or none while the Work page is off.
func (u *uiState) shownWorkTabs() []workTab {
	if !u.settingBool(domain.WorkPageSetting, true) {
		return nil
	}
	return slices.DeleteFunc(u.shownTabs(workTabs, ""), func(t workTab) bool { return t.id == pageWhatsNew && !u.whatsNewInWork() })
}

// shownTabs are the tabs of a row that are not off, in the order of a setting.
func (u *uiState) shownTabs(all []workTab, order string) []workTab {
	names := make([]string, len(all))
	for i, t := range all {
		names[i] = string(t.id)
	}
	var out []workTab
	for _, name := range domain.InOrder(order, names) {
		t := all[slices.Index(names, name)]
		if t.setting == "" || u.settingBool(t.setting, true) {
			out = append(out, t)
		}
	}
	return out
}

// homeTab is where g u goes.
func homeTab(tabs []workTab) int {
	return max(0, slices.IndexFunc(tabs, func(t workTab) bool { return t.key == "" && !t.aside }))
}

// onWorkTab is the tab that is on the screen, or -1.
func (u *uiState) onWorkTab() int {
	return slices.IndexFunc(u.shownWorkTabs(), func(t workTab) bool { return u.onPage(t.id) })
}

// feedWork runs before each frame, and reads for the tab of Work or the Branches page when
// that is on the screen.
func (a *App) feedWork(now time.Time) {
	a.feedCoordination()
	a.feedCheckouts()
	a.feedDirty(now)
	a.feedQueues(now)
	a.feedBranches(now)
}

// openWork opens Work on its first tab, or Coordination alone while Work is off.
func (a *App) openWork() dispatch.Result {
	id := pageCoordination
	if tabs := a.ui.shownWorkTabs(); len(tabs) > 0 {
		id = tabs[homeTab(tabs)].id
	}
	return a.openWorkTab(id)
}

func (a *App) openWorkTab(id pageID) dispatch.Result {
	a.switchPage(id)
	label := string(id)
	if i := slices.IndexFunc(workTabs, func(t workTab) bool { return t.id == id }); i >= 0 {
		label = workTabs[i].label
	}
	if a.ui.onWorkTab() >= 0 {
		label = "Work › " + label
	}
	return dispatch.Result{Message: "Page -> " + label}
}

// stepWorkTab goes to the next or previous tab of the row on the screen.
func (a *App) stepWorkTab(step int) dispatch.Result {
	name, tabs, at := a.ui.tabRow()
	if at < 0 {
		return dispatch.Result{Message: "This page has no tabs"}
	}
	next := tabs[((at+step)%len(tabs)+len(tabs))%len(tabs)].id
	if name == "Work" {
		return a.openWorkTab(next)
	}
	return a.openPipelineTab(next)
}

// drawWorkTabs draws the line of tabs above a page that is one of them, and returns the room below it.
func (a *App) drawWorkTabs(r render.Rect, pal render.Palette) (render.Rect, bool) {
	_, tabs, at := a.ui.tabRow()
	if at < 0 || r.H < 2 {
		return r, false
	}
	a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	x, end := r.X+3, r.X+r.W
	for i, t := range tabs {
		start, label := x, a.tabLabel(t)
		if i == at {
			x = a.screen.DrawBadge(x, r.Y, end, label, pal.Bg, pal.Cyan, true) + 1
		} else {
			x = a.screen.DrawBadge(x, r.Y, end, label, pal.TextDim, pal.Surface, false) + 1
		}
		a.screen.AddHit(render.HitZone{Rect: render.Rect{X: start, Y: r.Y, W: x - start - 1, H: 1}, Scope: "shell", Kind: "tab", ID: string(t.id), Sub: tabOfPage, Index: -1})
	}
	if hint := "( ) tab"; x+len(hint)+4 < end {
		a.screen.DrawText(end-len(hint)-3, r.Y, len(hint), hint, pal.Muted, pal.Surface, vt.Attr(0))
	}
	return render.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 1}, true
}

// workEntry is how the page pins and the top bar name the page behind g u: Work, or plain
// Coordination while Work is off. Its pin keeps the token that it has had from the start.
func (u *uiState) workEntry(aux auxPageMeta) (auxPageMeta, bool) {
	switch aux.id {
	case pageCoordination:
	case pageWhatsNew:
		return aux, u.whatsNewInNavigation()
	case pageMyQuestions:
		return aux, u.decisionsPageOn()
	case pageByPane:
		return aux, u.byPaneInNavigation()
	case pagePulls:
		return aux, u.pullsInNavigation()
	case pageNoise:
		aux.label = u.noiseTitle()
		return aux, u.noiseInNavigation()
	case pageNouns:
		return aux, u.nounsInNavigation()
	case pageTags:
		return aux, u.tagsInNavigation()
	case pageSystem:
		return aux, u.systemInNavigation()
	case pageWrites:
		return aux, u.writesInNavigation()
	case pageUsage:
		return aux, u.usageInNavigation()
	case pageAudio:
		return aux, u.audioInNavigation()
	case pageHelpers:
		return aux, u.helpersInNavigation()
	case pageLanes:
		return aux, u.lanesOwnPage() || u.pipelinesPageOn()
	case pageReleases:
		return aux, u.releasesInNavigation()
	case pageReleaseTiming:
		return aux, u.releaseTimingInNavigation()
	case pageAgentTasks:
		return aux, u.agentTasksInNavigation()
	case pageTopics:
		return aux, u.topicsInNavigation()
	case pageBranches:
		return aux, u.branchesInNavigation()
	case pageFlatBranches:
		return aux, u.flatBranchesInNavigation()
	case pageUndoTree:
		return aux, u.undoTreeInNavigation()
	case pageDashboard:
		return aux, u.dashboardInNavigation()
	default:
		return aux, true
	}
	tabs := u.shownWorkTabs()
	if len(tabs) == 0 {
		return aux, u.coordinationInNavigation()
	}
	aux.id, aux.label, aux.hint = tabs[homeTab(tabs)].id, "Work", "Who works on what, worktrees and repos (g u)"
	return aux, true
}

// workPickerItems are the rows of the page picker for Work with its tabs, and for What's new.
func (q *searching) workPickerItems() []picker.Item {
	news := cmp.Or(q.whatsNewBadge(), "page")
	details := map[pageID]string{
		pageCoordination: "Agents and lanes of each repo, overlapping files and the release turn",
		pageQueues:       "What is in each queue, what its pipeline does with it now, and the runs before",
		pageDirty:        "Unsaved work: files that are not saved in a commit, whose they are, and what is lost if the folder goes",
		pageWorktrees:    "Every branch and folder: who works in it, what is not committed, merged or finished",
		pageRepos:        "Every repo with its worktrees, agents, open lanes and release turn",
		pageWhatsNew:     "What each release changed, how to get there and which keys to try",
	}
	tabs := q.ui.shownWorkTabs()
	var out []picker.Item
	if len(tabs) == 0 { // Work is off: Coordination is a page of its own
		if q.ui.coordinationInNavigation() {
			out = append(out, picker.Item{ID: "page:" + string(pageCoordination), Label: "⇄ Coordination (Who Works on What)", Badge: "g u", Detail: details[pageCoordination], Color: "cyan"})
		}
	}
	for i, t := range tabs {
		badge := "tab"
		switch {
		case i == homeTab(tabs):
			badge = "g u"
		case t.key != "":
			badge = t.key
		case t.id == pageWhatsNew:
			badge = news
		}
		out = append(out, picker.Item{ID: "page:" + string(t.id), Label: "⇄ Work › " + t.label, Badge: badge, Detail: details[t.id], Color: "cyan"})
	}
	if q.ui.whatsNewInNavigation() && !q.ui.whatsNewInWork() {
		out = append(out, picker.Item{ID: "page:" + string(pageWhatsNew), Label: "✦ What's new (Changes of Each Release)", Badge: news, Detail: details[pageWhatsNew], Color: "sky"})
	}
	return out
}
