package store

import "bright/internal/domain"

func pipelinesPageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.PipelinesPageSetting: {
			"title": "New Pipelines Page", "value": true, "valueType": "bool", "category": "pipelines",
			"description": "Page 5 lists the runs of all pipelines by what they need, with Helpers and Lanes on tabs of their own. Off: the page as it was, with a tab per pipeline and the lanes above the runs.",
		},
		domain.PipelinesTabsSetting: {
			"title": "Order of the Pipelines Tabs", "value": domain.DefaultPipelinesTabs, "valueType": "string", "category": "pipelines",
			"description": "The tabs of page 5 from left to right, with commas between: lanes, helpers, pipelines. g 5 opens the first one that you did not pin. A tab that is not named comes at the end. As it was before: pipelines, helpers, lanes.",
		},
	}
}
