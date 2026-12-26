package domain

// PipelinesPageSetting off brings the page back that had a tab per pipeline, with the lanes on
// top of its runs.
const PipelinesPageSetting = "ui.pipelines_page"

// A step that fails can send its run back to an earlier step: UsualGoBacks times when the step
// does not say how often, and never more than MostGoBacks times.
const (
	UsualGoBacks = 2
	MostGoBacks  = 5
)
