package domain

import "time"

// Settings of the sign for new decisions.
const (
	DecisionBorderSetting   = "ui.decision_border"
	DecisionMovementSetting = "ui.decision_border_movement"
	DecisionTopRowSetting   = "ui.decision_top_row"

	BorderGradient = "gradient"
	BorderPlain    = "plain"
	BorderOff      = "off"

	TopRowWords = "words"
	TopRowBadge = "badge"
)

// SeenAtProp is when the owner first had a decision on the screen. Without it, it is new.
const SeenAtProp = "seenAt"

// IsNewDecision is true for an open decision that the owner has not seen yet.
func IsNewDecision(q Record) bool { return NeedsAnswer(q) && DecisionSeenAt(q).IsZero() }

// DecisionSeenAt is zero for a decision that was never on the screen.
func DecisionSeenAt(q Record) time.Time { return pageTime(q, SeenAtProp) }

// DecisionSeen is what changes on a decision when the owner sees it.
func DecisionSeen(now time.Time) map[string]any {
	return map[string]any{SeenAtProp: now.UTC().Format(time.RFC3339Nano)}
}
