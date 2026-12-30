package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageQAReview pageID = "qa_review"

func (a *App) openQAReview() dispatch.Result {
	if !a.ui.qaReviewInNavigation() {
		return dispatch.Result{Message: "QA Review page is turned off (ui.qa_review_page)"}
	}
	a.switchPage(pageQAReview)
	return dispatch.Result{Message: "Page -> QA Review"}
}

func (u *uiState) qaReviewInNavigation() bool {
	return u.settingBool(domain.QAReviewPageSetting, true)
}

func (u *uiState) qaReviewPickerItems() []picker.Item {
	if !u.qaReviewInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageQAReview),
		Label:  "☑ QA Review (Screens, Checklists & Approve/Reject)",
		Badge:  "page",
		Detail: "Interactive QA review page with left nav, test steps, Open Screen launcher, and approve/reject verdicts",
		Color:  "emerald",
	}}
}
