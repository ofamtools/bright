package catalog

// pullActions open the Pull requests page and ask its reader to read. Nothing here sends anything
// to GitHub.
func pullActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.prs", Surface: WindowOnly, Noun: "ui", Verb: "page_prs", Tier: "atomic", Mode: "normal", DefaultKey: "g h",
			Title: "Open Pull requests", ShortLabel: "pull requests",
			Description: "Open the Pull requests page: your own pull requests, what needs you first. Reviews that others ask of you are on the Noise page.",
		},
		{
			ID: "ui.page.noise", Surface: WindowOnly, Noun: "ui", Verb: "page_noise", Tier: "atomic", Mode: "normal", DefaultKey: "g J",
			Title: "Open Noise (urusai, うるさい)", ShortLabel: "noise",
			Description: "Open the page for what other people want from you (noise, urusai, うるさい): reviews of pull requests that are asked of you, what needs you first, and every read that Bright made by itself.",
		},
		{
			ID: "ui.page.pull", Surface: WindowOnly, Noun: "ui", Verb: "page_pull", Tier: "atomic", Mode: "normal",
			Title: "Open one pull request", ShortLabel: "pull request",
			Description: "Open the page of one pull request: its head with links, files, commits, checks, comments and the changes of a file or commit, in one column. It reads from GitHub and sends nothing. esc goes back.",
			Params:      []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pr", Required: true, Description: "The pull request record"}},
		},
		{
			ID: "prs.read_now", Noun: "prs", Verb: "read_now", Tier: "atomic", Mode: "normal",
			Title: "Read pull requests now", ShortLabel: "read PRs",
			Description: "Ask the reader in the Bright daemon to read your pull requests from GitHub now. It only reads.",
		},
		{
			ID: "prs.open_link", Noun: "prs", Verb: "open_link", Tier: "atomic", Mode: "normal",
			Title: "Open a link of a pull request", ShortLabel: "open link",
			Description: "Open a web address in the browser, such as the page of a check. Only http and https addresses are opened.",
			Params:      []ParamSpec{{Name: "url", Type: "string", Required: true, Description: "The web address"}},
		},
	}
}
