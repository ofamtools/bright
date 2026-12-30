package project

import (
	"cmp"
	"slices"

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

func hintForTab(tab string) string {
	switch tab {
	case tabRules:
		return "j/k rule · n new rule · space on/off · enter open · tab view · esc back"
	case tabOverview:
		return "j/k item · enter open · r restore to review · tab view · esc back"
	default:
		return "a add · p add+pin · s add+star · c context · x dismiss · I ignore+rule · enter open · tab view · esc back"
	}
}
