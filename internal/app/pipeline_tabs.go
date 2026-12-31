package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

const (
	pageLanes pageID = "lanes"
	// pagePipelinesBefore is the page that had the lanes above the runs of one pipeline. It is
	// drawn in the place of Pipelines while the setting is off.
	pagePipelinesBefore pageID = "pipelines_before"
)

// pipelineTabs are the tabs behind the number key of Pipelines. A setting says in which order they stand.
var pipelineTabs = []workTab{
	{id: pagePipelines, label: "Pipelines"},
	{id: pageHelpers, label: "Helpers", setting: domain.HelpersPageSetting},
	{id: pageLanes, label: "Lanes"},
	{id: pageReleases, label: "Releases", setting: domain.ReleasesPageSetting},
}

func (u *uiState) pipelinesPageOn() bool { return u.settingBool(domain.PipelinesPageSetting, true) }
func (u *uiState) lanesOwnPage() bool    { return u.settingBool(domain.LanesOwnPageSetting, true) }

func (u *uiState) shownPipelineTabs() []workTab {
	if !u.pipelinesPageOn() {
		return nil
	}
	tabs := u.shownTabs(pipelineTabs, u.settingValue(domain.PipelinesTabsSetting, domain.DefaultPipelinesTabs))
	return slices.DeleteFunc(tabs, func(t workTab) bool { return t.id == pageLanes && u.lanesOwnPage() })
}

// frontTab is what opens for a page of the list of pages or its number key: the first tab of
// Pipelines that has no tab of its own in the list, or the page itself. Who means one tab names
// it and does not ask here.
func (a *App) frontTab(id pageID) pageID {
	if id != pagePipelines {
		return id
	}
	listed := a.topBarTabs()
	for _, tab := range a.ui.shownPipelineTabs() {
		if tab.id == id || !slices.ContainsFunc(listed, func(t topTab) bool { return t.id == tab.id }) {
			return tab.id
		}
	}
	return id
}

func (u *uiState) onPipelineTab() int {
	return slices.IndexFunc(u.shownPipelineTabs(), func(t workTab) bool { return u.onPage(t.id) })
}

// tabLabel is what stands on a tab: Helpers also says how many are at work.
func (a *App) tabLabel(t workTab) string {
	if t.id == pageHelpers {
		return a.helpersTab()
	}
	return t.label
}

// tabRow is the row of tabs that the page on the screen belongs to, and its place in it, or -1.
func (u *uiState) tabRow() (name string, tabs []workTab, at int) {
	if at := u.onPipelineTab(); at >= 0 {
		return "Pipelines", u.shownPipelineTabs(), at
	}
	return "Work", u.shownWorkTabs(), u.onWorkTab()
}

// homeTab is the page that a noun names as the home of its records. Lanes were on the page of
// the pipelines, and have a tab of their own now. A release has a page of its own beside the list of them.
func (a *App) homeTab(place string, rec domain.Record) pageID {
	u := a.ui
	if pageID(place) == pageByPane && !u.panesReplacesAgents() {
		// Only a live target can be revealed on the legacy terminal workspace.
		if _, ok := a.liveRecord(rec.Ref()); ok {
			return u.panesPage()
		}
	}
	if rec.Kind == "lane" && (pageID(place) == pagePipelines || pageID(place) == pageLanes) {
		return u.shownPage(pageLanes)
	}
	if rec.Kind == "release" && pageID(place) == pageReleases {
		return u.releaseTab()
	}
	return u.shownPage(pageID(place))
}

func (a *App) openPipelineTab(id pageID) dispatch.Result {
	id = a.ui.shownPage(id)
	a.switchPage(id)
	return dispatch.Result{Message: "Page -> " + pageName(id)}
}

// StepOutput is the page.StepOutputs capability.
func (d pageSnapshot) StepOutput(run domain.Record, i int) string {
	return dispatch.StepOutput(run, i)
}
