package store

import "bright/internal/domain"

func pullSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.PullsPageSetting: {
			"title": "Pull Requests Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Pull requests page (your own) and read them from GitHub with gh. Off: no page, no entry in the list of pages, and nothing is read. The pull request records and their actions stay.",
		},
		domain.NoisePageSetting: {
			"title": "Noise Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the page for what other people want from you (reviews of pull requests first). Off: no such page and no entry in the list of pages; the reviews are then on no page.",
		},
		domain.NoiseTitleSetting: {
			"title": "Title of the Noise Page", "value": domain.NoiseTitle, "valueType": "string", "category": "display",
			"description": "The name of the page for what other people want from you, in the list of pages and on the page. Its command, action and settings keep the word noise.",
		},
		domain.PullsReadEverySetting: {
			"title": "Read Pull Requests Every (Minutes)", "value": 5, "valueType": "int", "category": "behavior",
			"description": "How often Bright reads your pull requests from GitHub by itself, in minutes. 0: only when you press R on the page. It only reads; it sends nothing.",
		},
		domain.PullsAccountsSetting: {
			"title": "GitHub Accounts for Pull Requests", "value": "", "valueType": "string", "category": "behavior",
			"description": "The GitHub logins to read pull requests as, with commas between them. Empty: every login that gh has. The active login of gh is never switched.",
		},
		domain.PullsReposSetting: {
			"title": "Repos for Pull Requests", "value": domain.PullsAllRepos, "valueType": "string", "category": "behavior",
			"description": "all: every pull request that GitHub lists for you. known: only those in repos that Bright has a record of.",
		},
		domain.PullsGroupSetting: {
			"title": "Group Pull Requests By", "value": domain.PullsByAccount, "valueType": "string", "category": "display",
			"description": "account: one group for each GitHub login, one under the other. repo: one group for each repo. none: one list, with the account as a column. Key b on the page steps through them.",
		},
		domain.PullsSortSetting: {
			"title": "Sort Pull Requests By", "value": "need", "valueType": "string", "category": "display",
			"description": "The order inside a group: need (what needs you first), repo, number, title, age, size or account. A - before it turns the order round. Keys s and S on the page change it.",
		},
		domain.PullsSizesSetting: {
			"title": "Pull Request Sizes", "value": "50,300,1000", "valueType": "string", "category": "display",
			"description": "The most changed lines of a pull request of size S, M and L. Above the last it is XL.",
		},
	}
}

// pullProperties are what the reader of GitHub writes on a pull request, besides those that it
// had before.
func pullProperties() []domain.PropertySpec {
	text := func(names ...string) (out []domain.PropertySpec) {
		for _, n := range names {
			out = append(out, domain.PropertySpec{Name: n, Type: domain.PropString})
		}
		return out
	}
	num := func(names ...string) (out []domain.PropertySpec) {
		for _, n := range names {
			out = append(out, domain.PropertySpec{Name: n, Type: domain.PropInt})
		}
		return out
	}
	out := text("account", "author", "base", "reviewAsked", "reviewTeam", "reviewers", "commenters", "reviewDecision", "myReview", "mergeable", "headCommit")
	out = append(out, num("checksFailed", "checksPending", "checksTotal", "openComments", "added", "removed", "files")...)
	out = append(out, domain.PropertySpec{Name: "mine", Type: domain.PropBool}, domain.PropertySpec{Name: "draft", Type: domain.PropBool})
	return append(out, text("createdOn", "askedAt", "pushedAt", "myReviewAt", "changedAt", "seenAt", "snoozedUntil")...)
}
