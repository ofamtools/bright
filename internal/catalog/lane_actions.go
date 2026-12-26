package catalog

func laneArchiveActions() []ActionSpec {
	return []ActionSpec{
		{
			ID:          "lane.archive_finished",
			Noun:        "lane",
			Verb:        "archive_finished",
			Title:       "Archive merged lane trees",
			ShortLabel:  "archive merged",
			Description: "Archive every lane tree whose root and all sublanes are merged into main (never archives done-only or partially merged trees). Pass id to target one tree.",
			Tier:        "mid",
			Mode:        "minor.lane",
			DefaultKey:  "A",
			When:        "page==pipelines",
			Destructive: true,
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "lane", Description: "Optional root lane ID to archive only that merged tree (omit to archive all merged trees)"},
				{Name: "includeCancelled", Type: "bool", Default: false, Description: "Allow cancelled sublanes inside an otherwise-merged tree"},
			},
		},
	}
}
