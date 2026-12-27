package app

import (
	"slices"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/pipeline"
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

func (a *App) pipelinesPageOn() bool {
	return a.settingBool(domain.PipelinesPageSetting, true)
}

func (a *App) shownPipelineTabs() []workTab {
	if !a.pipelinesPageOn() {
		return nil
	}
	return a.shownTabs(pipelineTabs, a.ui.settingValue(domain.PipelinesTabsSetting, domain.DefaultPipelinesTabs))
}

// frontTab is what opens for a page of the list of pages or its number key: the first tab of
// Pipelines that has no tab of its own in the list, or the page itself. Who means one tab names
// it and does not ask here.
func (a *App) frontTab(id pageID) pageID {
	if id != pagePipelines {
		return id
	}
	listed := a.topBarTabs()
	for _, tab := range a.shownPipelineTabs() {
		if tab.id == id || !slices.ContainsFunc(listed, func(t topTab) bool { return t.id == tab.id }) {
			return tab.id
		}
	}
	return id
}

func (a *App) onPipelineTab() int {
	return slices.IndexFunc(a.shownPipelineTabs(), func(t workTab) bool { return a.ui.onPage(t.id) })
}

// tabLabel is what stands on a tab: Helpers also says how many are at work.
func (a *App) tabLabel(t workTab) string {
	if t.id == pageHelpers {
		return a.helpersTab()
	}
	return t.label
}

// tabRow is the row of tabs that the page on the screen belongs to, and its place in it, or -1.
func (a *App) tabRow() (name string, tabs []workTab, at int) {
	if at := a.onPipelineTab(); at >= 0 {
		return "Pipelines", a.shownPipelineTabs(), at
	}
	return "Work", a.shownWorkTabs(), a.onWorkTab()
}

// homeTab is the page that a noun names as the home of its records. Lanes were on the page of
// the pipelines, and have a tab of their own now. A release has a page of its own beside the list of them.
func (a *App) homeTab(place string, rec domain.Record) pageID {
	if rec.Kind == "lane" && pageID(place) == pagePipelines {
		return a.shownPage(pageLanes)
	}
	if rec.Kind == "release" && pageID(place) == pageReleases {
		return a.releaseTab()
	}
	return a.shownPage(pageID(place))
}

func (a *App) openPipelineTab(id pageID) dispatch.Result {
	id = a.shownPage(id)
	a.switchPage(id)
	return dispatch.Result{Message: "Page -> " + pageName(id)}
}

// StepOutput is the page.StepOutputs capability.
func (d pageSnapshot) StepOutput(run domain.Record, i int) string {
	logs := pipeline.ParseStepLogs(run)
	if i < 0 || i >= len(logs) {
		return ""
	}
	return pipeline.ReadStepOutput(run.StringProp("artifactsDir"), i, logs[i].ID, logs[i].Name)
}
