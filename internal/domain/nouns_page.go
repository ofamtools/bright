package domain

import "strings"

const (
	// NounsPageSetting shows the Nouns page in the page picker and the page pins.
	NounsPageSetting = "ui.nouns_page"

	// TailorRootProp marks the root task and root lane of "Tailor every noun".
	TailorRootProp = "tailorRoot"
	// TailorNounKindProp names which noun a tailor task, tailor lane, or missing-action task belongs to.
	TailorNounKindProp = "nounKind"
	// TailorRootTitle is the canonical title of the Tailor every noun root task and lane.
	TailorRootTitle = "Tailor every noun"
	// MissingActionTag marks a task created as a wished-for missing action on a noun.
	MissingActionTag = "missing-action"

	// NounOpensOnKey is the noun property that names where enter takes records of that noun.
	NounOpensOnKey       = "opensOn"
	NounHomeShow         = "show"
	NounHomeSelf         = "self"
	NounHomeSource       = "source"
	NounHomeCustomPrefix = "custom:"
)

// IsTailorRoot reports whether rec is the root task or root lane of "Tailor every noun".
func IsTailorRoot(rec Record) bool {
	if rec.BoolProp(TailorRootProp) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(rec.Title()), TailorRootTitle) && strings.TrimSpace(rec.StringProp("parentId")) == ""
}

// IsMissingActionTask reports whether rec is a missing-action task for nounKind.
// A task qualifies when it is a child of the noun's tailor task, or when it carries
// nounKind with the missing-action tag/flag (excluding the tailor task itself).
func IsMissingActionTask(rec Record, nounKind, tailorTaskID string) bool {
	if rec.Kind != "task" || rec.BoolProp("archived") {
		return false
	}
	if tailorTaskID != "" && rec.ID == tailorTaskID {
		return false
	}
	if tailorTaskID != "" && rec.StringProp("parentId") == tailorTaskID {
		return true
	}
	if rec.StringProp(TailorNounKindProp) != nounKind {
		return false
	}
	return rec.HasTag(MissingActionTag) || rec.HasTag("missing_action") || rec.BoolProp("missingAction")
}
