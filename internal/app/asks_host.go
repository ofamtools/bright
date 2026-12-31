package app

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	pageMyQuestions pageID = "my_questions"
	// pageAsksBefore is the one page that had both decisions and questions. It is drawn in the
	// place of Decisions while the setting is off.
	pageAsksBefore pageID = "questions_before"
)

// decisionsPageOn is false when the setting brings the one Questions page back.
func (u *uiState) decisionsPageOn() bool {
	return u.settingBool(domain.DecisionsPageSetting, true)
}

// shownPage is the page to open for a name. Decisions has the place and the ID that the
// Questions page had, so that keys, pins and links to it still work.
func (u *uiState) shownPage(id pageID) pageID {
	if id == "panes" || id == pageAgents && u.panesReplacesAgents() && !u.alwaysShowAgentsInNav() {
		return pageByPane
	}
	if id == "decisions" || id == pageMyQuestions && !u.decisionsPageOn() {
		return pageQuestions
	}
	if id == pageLanes && !u.pipelinesPageOn() && !u.lanesOwnPage() {
		return pagePipelines
	}
	return id
}

// standIn is the page to draw at the place of another one.
func (u *uiState) standIn(id pageID) pageID {
	if id == pageQuestions && !u.decisionsPageOn() {
		return pageAsksBefore
	}
	if (id == pagePipelines || id == pageLanes && !u.lanesOwnPage()) && !u.pipelinesPageOn() {
		return pagePipelinesBefore
	}
	return id
}

func (a *App) standIn(id pageID) pageID { return a.ui.standIn(id) }

// mainLabel is the name of a page that has a number key.
func (u *uiState) mainLabel(id pageID, label string) string {
	if u.standIn(id) == pageAsksBefore {
		return "Questions"
	}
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
