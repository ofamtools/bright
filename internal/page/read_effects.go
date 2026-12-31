package page

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// PaneReadEffects returns silent Patch effects clearing unread finished turns, pane unread flag,
// pane-scoped unread agent_tasks, and pane-scoped unread summary_reports for paneID.
func PaneReadEffects(s Snapshot, paneID string) []Effect {
	if s == nil || paneID == "" {
		return nil
	}
	var out []Effect
	read := map[string]any{"unread": false}
	for tr := range s.Records("turn") {
		if tr.StringProp("paneId") == paneID && domain.IsFinishedUnreadTurn(tr) {
			out = append(out, Patch{Ref: tr.Ref(), Props: read})
		}
	}
	if rec, ok := s.Record(domain.Ref{Kind: "pane", ID: paneID}); ok && rec.BoolProp("unread") {
		out = append(out, Patch{Ref: rec.Ref(), Props: read})
	}
	for rec := range s.Records("agent_task") {
		if !rec.BoolProp("archived") && rec.StringProp("paneId") == paneID && rec.BoolProp("unread") {
			out = append(out, Patch{Ref: rec.Ref(), Props: read})
		}
	}
	readAt := ""
	for rec := range s.Records("summary_report") {
		if domain.IsUnreadPaneSummaryReport(rec, paneID) {
			if readAt == "" {
				now := s.Now()
				if now.IsZero() {
					now = time.Now()
				}
				readAt = now.UTC().Format(time.RFC3339)
			}
			out = append(out, Patch{Ref: rec.Ref(), Props: map[string]any{"read": true, "readAt": readAt}})
		}
	}
	return out
}

// RecordReadEffect returns a silent Patch effect marking a single record read (and seenAt for
// decision/page) when ui.view_auto_read is enabled and rec is unread or an unseen decision.
func RecordReadEffect(s Snapshot, rec domain.Record) (Effect, bool) {
	if s == nil || rec.Kind == "" || rec.ID == "" || !s.Flag(domain.ViewAutoReadSetting, true) {
		return nil, false
	}
	switch rec.Kind {
	case "page":
		if !rec.BoolProp("unread") {
			return nil, false
		}
		now := s.Now()
		if now.IsZero() {
			now = time.Now()
		}
		return Patch{Ref: rec.Ref(), Props: domain.PageSeen(now)}, true
	case "decision", "question":
		props := map[string]any{}
		if rec.BoolProp("unread") {
			props["unread"] = false
		}
		if domain.IsNewDecision(rec) {
			now := s.Now()
			if now.IsZero() {
				now = time.Now()
			}
			props[domain.SeenAtProp] = now.UTC().Format(time.RFC3339Nano)
		}
		if len(props) == 0 {
			return nil, false
		}
		return Patch{Ref: rec.Ref(), Props: props}, true
	case "turn", "comment", "agent_task", "slack_message":
		if !rec.BoolProp("unread") {
			return nil, false
		}
		return Patch{Ref: rec.Ref(), Props: map[string]any{"unread": false}}, true
	default:
		return nil, false
	}
}
