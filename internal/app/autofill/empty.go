package autofill

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/notice"
)

const (
	// EmptyRecordNoticeSetting controls the red flash notice on blank tasks/checklist items.
	EmptyRecordNoticeSetting = "ui.empty_record_notice"
	// EmptyRecordNoticeText is displayed at the top of category-prop modals/forms/pickers.
	EmptyRecordNoticeText = "Editing an empty record"
	// EmptyRecordSkipStatus is displayed when direct category toggles are skipped on blank rows.
	EmptyRecordSkipStatus = "Editing an empty record — skipped on blank row"
)

// IsEmptyTarget reports whether rec is a blank/empty task or checklist item.
func IsEmptyTarget(rec domain.Record) bool {
	if rec.Kind != "task" && rec.Kind != "checklist_item" {
		return false
	}
	if rec.BoolProp("spacer") {
		return true
	}
	return strings.TrimSpace(rec.StringProp("title")) == "" && strings.TrimSpace(rec.StringProp("body")) == ""
}

// EmptyNotice returns the red flash notice text and tone when enabled and rec is empty.
func EmptyNotice(enabled bool, rec domain.Record) (msg, tone string) {
	if enabled && IsEmptyTarget(rec) {
		return EmptyRecordNoticeText, notice.ToneRose
	}
	return "", ""
}
