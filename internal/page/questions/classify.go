package questions

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

const (
	// KindForMe is an agent-to-owner question awaiting a decision or input.
	KindForMe = "for_me"
	// KindMyQuestion is an owner-asked question / informational Q&A log entry.
	KindMyQuestion = "my_question"
)

// Classify returns the canonical question kind ("for_me" or "my_question") for a
// question record. It recognizes explicit questionKind values ("for_me", "my_question",
// legacy "qa"), direction ("from_user" / "from_agent"), tags ("my_question" / "qa"),
// and answered-only Q&A records without choices, defaulting unknown/empty to "for_me".
func Classify(q domain.Record) string {
	switch strings.ToLower(strings.TrimSpace(q.StringProp("questionKind"))) {
	case KindMyQuestion, "qa", "from_user", "user", "owner":
		return KindMyQuestion
	case KindForMe, "from_agent", "agent", "decision":
		return KindForMe
	}
	switch strings.ToLower(strings.TrimSpace(q.StringProp("direction"))) {
	case "from_user", KindMyQuestion, "qa", "user", "owner":
		return KindMyQuestion
	case "from_agent", KindForMe, "agent":
		return KindForMe
	}
	if q.HasTag(KindMyQuestion) || q.HasTag("qa") || q.HasTag("from_user") {
		return KindMyQuestion
	}
	if q.HasTag(KindForMe) || q.HasTag("from_agent") {
		return KindForMe
	}
	// Legacy answered-only Q&A records (no explicit direction/kind, no decision choices).
	if q.StringProp("status") == "answered" &&
		strings.TrimSpace(q.StringProp("answer")) != "" &&
		len(choices(q)) == 0 &&
		strings.TrimSpace(q.StringProp("recommended")) == "" {
		return KindMyQuestion
	}
	return KindForMe
}

// IsMyQuestion reports whether q is an owner-asked question / informational Q&A.
func IsMyQuestion(q domain.Record) bool { return Classify(q) == KindMyQuestion }

// IsForMe reports whether q is an agent-to-owner question awaiting owner input.
func IsForMe(q domain.Record) bool { return Classify(q) == KindForMe }

// CountsAsUnreadDecision reports whether q counts toward unread decision-nag badges.
// Only open "for_me" questions nag; "my_question" / "qa" records never nag.
func CountsAsUnreadDecision(q domain.Record) bool {
	return IsForMe(q) && q.StringProp("status") == "open"
}

// UnreadDecisionCount counts open agent-to-owner questions in s.
// Owner-asked "my_question" / "qa" records are never included.
func UnreadDecisionCount(s page.Snapshot) int {
	n := 0
	for q := range s.Records("question") {
		if CountsAsUnreadDecision(q) {
			n++
		}
	}
	return n
}

// KindTag returns the compact display badge label for a canonical question kind.
func KindTag(kind string) string {
	if kind == KindMyQuestion {
		return "MY Q&A"
	}
	return "FOR ME"
}

// SectionTitle returns the left-nav section heading for a canonical question kind.
func SectionTitle(kind string) string {
	if kind == KindMyQuestion {
		return "MY QUESTIONS"
	}
	return "QUESTIONS FOR ME"
}
