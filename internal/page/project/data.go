package project

import (
	"cmp"
	"slices"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/project/model"
)

const (
	tabReview, tabContext, tabTracked, tabRules, tabOverview                     = model.TabReview, model.TabContext, model.TabTracked, model.TabRules, model.TabOverview
	statusUnreviewed, statusAdded, statusContext, statusDismissed, statusIgnored = "unreviewed", "added", "context", "dismissed", "ignored"
)

var tabOrder = []string{tabReview, tabContext, tabTracked, tabRules, tabOverview}

func stepTab(cur string, step int) string {
	n := len(tabOrder)
	return tabOrder[((max(0, slices.Index(tabOrder, cur))+step)%n+n)%n]
}

func emptyMessage(tab string) string {
	msgs := map[string]string{
		tabReview:  "All caught up — no unreviewed items in this project.",
		tabContext: "No official or suggested context items match this filter yet.",
		tabTracked: "No tracked items yet.",
		tabRules:   "No ignore rules yet.",
	}
	return cmp.Or(msgs[tab], "No directories, tasks, or related items in this project.")
}

func hintForTab(tab string, s page.Snapshot) string {
	pk := func(cmd, fb string) string { return page.CommandKey(s, "project_review", cmd, 0, fb) }
	mvJ, mvK := page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")
	tabKey := page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")
	openKey := pk("open", "enter")
	switch tab {
	case tabRules:
		return page.JoinHints(
			page.Hint("rule", mvJ, mvK),
			page.Hint("new rule", pk("new_rule", "n")),
			page.Hint("on/off", pk("space", "space")),
			page.Hint("open", openKey),
			page.Hint("view", tabKey),
			page.Hint("back", "esc"),
		)
	case tabOverview:
		return page.JoinHints(
			page.Hint("item", mvJ, mvK),
			page.Hint("open", openKey),
			page.Hint("restore to review", pk("triage_restore", "r")),
			page.Hint("view", tabKey),
			page.Hint("back", "esc"),
		)
	default:
		return page.JoinHints(
			page.Hint("add", pk("triage_add", "a")),
			page.Hint("add+pin", pk("triage_pin", "p")),
			page.Hint("add+star", pk("triage_star", "s")),
			page.Hint("context", pk("triage_context", "c")),
			page.Hint("dismiss", pk("triage_dismiss", "x")),
			page.Hint("ignore+rule", pk("triage_ignore", "I")),
			page.Hint("open", openKey),
			page.Hint("view", tabKey),
			page.Hint("back", "esc"),
		)
	}
}
