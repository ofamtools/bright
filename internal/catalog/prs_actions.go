package catalog

// pullActions open the Pull requests page and ask its reader to read. Nothing here sends anything
// to GitHub.
func pullActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.prs", Noun: "ui", Verb: "page_prs", Tier: "atomic", Mode: "normal", DefaultKey: "g h",
			Title: "Open Pull requests", ShortLabel: "pull requests",
			Description: "Open the Pull requests page: your own pull requests, what needs you first. Reviews that others ask of you are on the Noise page.",
		},
		{
			ID: "ui.page.noise", Noun: "ui", Verb: "page_noise", Tier: "atomic", Mode: "normal", DefaultKey: "g J",
			Title: "Open Noise (urusai, うるさい)", ShortLabel: "noise",
			Description: "Open the page for what other people want from you (noise, urusai, うるさい): reviews of pull requests that are asked of you, what needs you first, and every read that Bright made by itself.",
		},
		{
			ID: "prs.read_now", Noun: "prs", Verb: "read_now", Tier: "atomic", Mode: "normal",
			Title: "Read pull requests now", ShortLabel: "read PRs",
			Description: "Ask the reader in the Bright daemon to read your pull requests from GitHub now. It only reads.",
		},
	}
}
