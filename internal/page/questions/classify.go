package questions

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	// KindForMe is an agent-to-owner question awaiting a decision or input.
	KindForMe = "for_me"
	// KindMyQuestion is an owner-asked question / informational Q&A log entry.
	KindMyQuestion = "my_question"
	// KindOffScreen is text that was only read off a terminal.
	KindOffScreen = "off_screen"
)

// Classify says which section a record belongs to. domain.AskKind decides it.
func Classify(q domain.Record) string {
	switch domain.AskKind(q) {
	case domain.AskQuestion:
		return KindMyQuestion
	case domain.AskOffScreen:
		return KindOffScreen
	}
	return KindForMe
}

// IsMyQuestion reports whether q is an owner-asked question / informational Q&A.
func IsMyQuestion(q domain.Record) bool { return Classify(q) == KindMyQuestion }

// IsForMe reports whether q is an agent-to-owner question awaiting owner input.
func IsForMe(q domain.Record) bool { return Classify(q) == KindForMe }

// UnreadDecisionCount counts open agent-to-owner questions in s.
// Owner-asked "my_question" / "qa" records are never included.
func UnreadDecisionCount(s page.Snapshot) int {
	n := 0
	for q := range page.Asks(s) {
		if domain.NeedsAnswer(q) {
			n++
		}
	}
	return n
}

// KindTag returns the compact display badge label for a canonical question kind.
func KindTag(kind string) string {
	switch kind {
	case KindMyQuestion:
		return "MY Q&A"
	case KindOffScreen:
		return "OFF SCREEN"
	}
	return "FOR ME"
}

// SectionTitle returns the left-nav section heading for a canonical question kind.
func SectionTitle(kind string) string {
	switch kind {
	case KindMyQuestion:
		return "MY QUESTIONS"
	case KindOffScreen:
		return "READ OFF THE SCREEN"
	}
	return "QUESTIONS FOR ME"
}
