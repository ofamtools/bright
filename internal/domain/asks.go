package domain

import (
	"regexp"
	"strings"
)

// What a saved question is. This file is the only place that decides it, and that decides
// whether it needs the owner.
const (
	AskDecision  = "decision"   // an agent wants the owner to decide something
	AskQuestion  = "question"   // the owner asked something
	AskOffScreen = "off_screen" // a line in a terminal that looked like a question
)

// AskKind says which of the three a record is.
func AskKind(q Record) string {
	switch {
	case q.Kind == "decision":
		return AskDecision
	case readOffScreen(q):
		return AskOffScreen
	case askedByOwner(q):
		return AskQuestion
	}
	return AskDecision
}

// NeedsAnswer is true for a decision that the owner has not made yet. The owner's own
// questions and text read off a screen never need the owner.
func NeedsAnswer(q Record) bool {
	return (q.Kind == "decision" || q.Kind == "question") && AskKind(q) == AskDecision && strings.EqualFold(q.StringProp("status"), "open") && !q.BoolProp("archived")
}

// ScreenQuestionsSetting says whether lines on a terminal that look like questions are saved
// as records. Off, only what an agent asks through a tool or a hook is saved.
const ScreenQuestionsSetting = "signals.screen_questions"

var capturedID = regexp.MustCompile(`^qst-[0-9a-f]{8}$`)

// FiledAs is the noun that a new record belongs to. A question from an agent is a decision,
// whatever name it was saved under.
func FiledAs(kind, id string, props map[string]any) string {
	if kind == "question" && AskKind(Record{Kind: kind, ID: id, Props: props}) == AskDecision {
		return "decision"
	}
	return kind
}

// readOffScreen is true for text that was only seen in a terminal. A question tool saves its
// questions under the same kind of ID, but with a source or with choices.
func readOffScreen(q Record) bool {
	return strings.HasPrefix(q.ID, "qst-") && capturedID.MatchString(q.ID) && q.StringProp("source") != "hook" && !hasChoices(q)
}

// askedByOwner is true when any mark says so. The kind "for_me" does not speak against it:
// it was also filled in for questions that only had a direction.
func askedByOwner(q Record) bool {
	marks := []string{"questionKind", "direction"}
	for _, prop := range marks {
		switch askMark(q, prop) {
		case "my_question", "qa", "from_user", "user", "owner":
			return true
		}
	}
	for _, prop := range marks {
		switch askMark(q, prop) {
		case "for_me", "from_agent", "agent", "decision":
			return false
		}
	}
	if q.HasTag("my_question") || q.HasTag("qa") || q.HasTag("from_user") {
		return true
	}
	if q.HasTag("for_me") || q.HasTag("from_agent") {
		return false
	}
	// Old records have no mark. One with an answer and no options is a logged question.
	return q.StringProp("status") == "answered" && strings.TrimSpace(q.StringProp("answer")) != "" &&
		!hasChoices(q) && strings.TrimSpace(q.StringProp("recommended")) == ""
}

func askMark(q Record, prop string) string {
	return strings.ToLower(strings.TrimSpace(q.StringProp(prop)))
}

func hasChoices(q Record) bool {
	list := Strings(q.Props["choices"])
	return len(list) > 0 && list[0] != "[]"
}

// DecisionsPageSetting off brings the one Questions page back, for decisions and questions.
const DecisionsPageSetting = "ui.decisions_page"

// A decision can allow several options. PickedProp has the chosen ones as a list; the answer
// has them as text, with the owner's notes in a property of their own.
const (
	SeveralProp = "several"
	PickedProp  = "picked"
)
