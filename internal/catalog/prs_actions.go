package catalog

// pullActions open the Pull requests page and ask its reader to read. Nothing here sends anything
// to GitHub.
func pullActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.prs", Noun: "ui", Verb: "page_prs", Tier: "atomic", Mode: "normal", DefaultKey: "g h",
			Title: "Open Pull requests", ShortLabel: "pull requests",
			Description: "Open the Pull requests page: yours and those that wait for your review, what needs you first, and what Bright read from GitHub by itself.",
		},
		{
			ID: "prs.read_now", Noun: "prs", Verb: "read_now", Tier: "atomic", Mode: "normal",
			Title: "Read pull requests now", ShortLabel: "read PRs",
			Description: "Ask the reader in the Bright daemon to read your pull requests from GitHub now. It only reads.",
		},
	}
}
