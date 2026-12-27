package catalog

// todayViewActions switch the Tasks page Today filter between Assigned and Created & Modified.
func todayViewActions() []ActionSpec {
	return []ActionSpec{{
		ID:          "task.hub_cycle_today_view",
		Noun:        "task",
		Verb:        "hub_cycle_today_view",
		Title:       "Switch the Tasks Today filter view",
		Description: "Switch the Tasks page Today filter between Assigned and Created & Modified.",
		Tier:        "atomic",
		Mode:        "normal",
		DefaultKey:  "alt+y",
		ShortLabel:  "today view",
		When:        "page==tasks",
		Params: []ParamSpec{{
			Name:        "view",
			Type:        "string",
			Enum:        []string{"assigned", "created_modified"},
			Description: "Today filter view: assigned or created_modified",
		}},
	}}
}
