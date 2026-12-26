package store

// queuesPageSettings turn the tab Queues of the Work page off.
func queuesPageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"ui.queues_page": {
			"title": "Queues Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show Queues (what is in each queue, what its pipeline does with it now, and the runs before) as a tab of the Work page.",
		},
	}
}
