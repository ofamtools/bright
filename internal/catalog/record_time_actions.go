package catalog

// recordTimeActions controls the page-wide right-edge record timestamp overlay mode.
func recordTimeActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.time_overlay.pick", Surface: WindowOnly, Noun: "ui", Verb: "pick_time_overlay",
			Title: "Record time overlay", Description: "Pick a date/time property (or off) and relative/local format to overlay on the right edge of every record on the page.",
			Tier: "atomic", Mode: "normal", ShortLabel: "time overlay",
			Params: []ParamSpec{
				{Name: "prop", Type: "string", Description: "Datetime property name (e.g. updatedAt, createdAt, dueAt) or off to hide"},
				{Name: "format", Type: "string", Enum: []string{"relative", "absolute"}, Description: "relative age or absolute time in your local timezone"},
			},
		},
	}
}
