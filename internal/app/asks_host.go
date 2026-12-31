package app

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const pageMyQuestions pageID = "my_questions"

// shownPage is the page to open for a name. Decisions has the place and the ID that the
// Questions page had, so that keys, pins and links to it still work.
func (u *uiState) shownPage(id pageID) pageID {
	if id == "panes" || id == pageAgents && u.panesReplacesAgents() && !u.alwaysShowAgentsInNav() {
		return pageByPane
	}
	if id == "decisions" {
		return pageQuestions
	}
	return id
}

// mainLabel is the name of a page that has a number key.
func (u *uiState) mainLabel(_ pageID, label string) string {
	return label
}

// openQuestionsPageFor opens the page of a decision or a question, on that record.
func (a *App) openQuestionsPageFor(rec domain.Record) {
	id := pageQuestions
	if domain.AskKind(rec) == domain.AskQuestion {
		id = pageMyQuestions
	}
	a.openHostedPage(id, page.Show{Record: rec})
}
