package catalog

// releasesPageActions open the tab Releases. The actions on a release are in releaseActions.
func releasesPageActions() []ActionSpec {
	return []ActionSpec{{
		ID: "ui.page.releases", Surface: WindowOnly, Noun: "ui", Verb: "page_releases", Tier: "atomic", Mode: "normal", DefaultKey: "g Z",
		Title: "Open Releases", ShortLabel: "releases",
		Description: "Open the tab Releases beside Pipelines: each version with what it brought, how far the next one is, and what was handed in and is not out yet, with the reason.",
	}}
}
