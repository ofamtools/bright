package domain

// QAReviewPageSetting shows the interactive QA Review page in navigation, picker, and pins.
const QAReviewPageSetting = "ui.qa_review_page"

// QA review status values for qa_review records.
const (
	QAReviewPending      = "pending"
	QAReviewApproved     = "approved"
	QAReviewRejected     = "rejected"
	QAReviewNeedsChanges = "needs_changes"
)
