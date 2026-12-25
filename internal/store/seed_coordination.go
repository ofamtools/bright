package store

import "bright/internal/domain"

func coordinationSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.CoordinationPageSetting: {
			"title": "Coordination Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Coordination page (who works on what in a repo) in the page picker and the page pins. Off: only the palette opens it.",
		},
	}
}

// coordinationNounProps are the facts that Coordination needs and lanes and repos did not have.
func coordinationNounProps() map[string][]map[string]any {
	return map[string][]map[string]any{
		"lane": {
			{"name": "files", "type": string(domain.PropText)},
			{"name": "waitingFor", "type": string(domain.PropString)},
		},
		"repo": {
			{"name": domain.ReleasePaneProp, "type": string(domain.PropRef), "targetKind": "pane"},
			{"name": domain.ReleaseSinceProp, "type": string(domain.PropDateTime)},
			{"name": domain.ReleaseVersionProp, "type": string(domain.PropString)},
		},
	}
}

// lateNounProps are all properties that newer versions add to nouns of an older database.
func lateNounProps() map[string][]map[string]any {
	all := gitNounProps()
	for noun, specs := range coordinationNounProps() {
		all[noun] = append(all[noun], specs...)
	}
	return all
}
