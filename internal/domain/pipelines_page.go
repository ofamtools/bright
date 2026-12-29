package domain

import (
	"slices"
	"strings"
)

// PipelinesPageSetting off brings the page back that had a tab per pipeline, with the lanes on
// top of its runs.
const PipelinesPageSetting = "ui.pipelines_page"

// LanesOwnPageSetting keeps Lanes as its own page in the navigation rail and page picker.
// Off: Lanes returns as a tab inside Pipelines.
const LanesOwnPageSetting = "ui.lanes_own_page"

// LanesInPipelines reports whether Lanes lives as a tab of Pipelines instead of its own page.
func LanesInPipelines(on func(setting string) bool) bool {
	return on(PipelinesPageSetting) && !on(LanesOwnPageSetting)
}

// PipelinesTabsSetting is the order of the tabs on the page behind g 5. The first one is what
// g 5 opens.
const (
	PipelinesTabsSetting = "ui.pipelines_tabs"
	DefaultPipelinesTabs = "pipelines, helpers"
)

// InOrder sorts names as a setting says. Names that it does not have come at the end, as they
// stood, and words that are no name are ignored.
func InOrder(order string, names []string) []string {
	var out []string
	for _, word := range strings.Split(order, ",") {
		word = strings.ToLower(strings.TrimSpace(word))
		if slices.Contains(names, word) && !slices.Contains(out, word) {
			out = append(out, word)
		}
	}
	for _, name := range names {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// A step that fails can send its run back to an earlier step: UsualGoBacks times when the step
// does not say how often, and never more than MostGoBacks times.
const (
	UsualGoBacks = 2
	MostGoBacks  = 5
)
