package catalog

func bindingGapActions() []ActionSpec {
	return []ActionSpec{
		{
			ID:          "binding.gaps",
			Noun:        "binding",
			Verb:        "gaps",
			Tier:        "atomic",
			Mode:        "normal",
			Title:       "Show open binding gaps",
			ShortLabel:  "binding gaps",
			Description: "Inspect the live global reserved key set, open available key budget (the gap), minor-mode encroachments, and chord prefix occlusions.",
		},
	}
}
