package domain

import (
	"strings"
	"unicode"
)

// SummariesPerHourSetting limits the model calls for summaries that Mabuchii makes by itself.
const SummariesPerHourSetting = "summary.calls_per_hour"

// SummaryRemakesSetting limits how often the summary of one turn is made again.
const SummaryRemakesSetting = "summary.again_per_turn"

const (
	summaryPromptLength = 2000
	summaryAnswerLength = 6000
)

// TurnCanBeSummarized reports whether a turn has what a summary is made from: a prompt and a
// finished answer, both from the agent itself. Text off the screen, a shell and stray keys do
// not count. Give it the copy of turntext.Whole.
func TurnCanBeSummarized(turn Record) bool {
	if !TurnIsWhole(turn) || turn.StringProp("harness") == "shell" || turn.StringProp(AnsweredWithProp) != "" {
		return false
	}
	return PromptFromAgent(turn) && holdsWord(turn.StringProp("prompt")) &&
		AnswerFromAgent(turn) && strings.TrimSpace(turn.StringProp("response")) != ""
}

// holdsWord is false for a single key such as "3".
func holdsWord(text string) bool {
	n := 0
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n > 1
}

// BuildTurnSummary is a summary without a model: the first line of the prompt and the first
// two of the answer, whole. It is empty for a turn that cannot be summarized.
func BuildTurnSummary(turn Record) string {
	if !TurnCanBeSummarized(turn) {
		return ""
	}
	out := []string{firstMeaningfulLine(WithoutOffLimitsNote(turn.StringProp("prompt")))}
	answer := meaningfulLines(TurnAnswer(turn))
	for _, line := range answer[:min(2, len(answer))] {
		if line != out[0] {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// turnSays is what the report of a pane, task or lane tells about a turn: the answer in its
// summary, because the report names the prompt itself, or else its own words. There is none for a turn that cannot be summarized.
func turnSays(turn Record) []string {
	if !TurnCanBeSummarized(turn) {
		return nil
	}
	if summary := meaningfulLines(SummaryAnswer(turn)); len(summary) > 0 {
		return summary
	}
	return meaningfulLines(BuildTurnSummary(turn))
}

// tellingTurns are the turns that a report can tell about, and how many others there are.
func tellingTurns(turns []Record) (telling []Record, others int) {
	for _, turn := range turns {
		if TurnCanBeSummarized(turn) {
			telling = append(telling, turn)
		}
	}
	return telling, len(turns) - len(telling)
}

// RenderTurnSummaryContext is all that a model gets of a turn: the prompt and the answer.
func RenderTurnSummaryContext(turn Record) string {
	prompt, answer := TurnSummaryTexts(turn.StringProp("prompt"), turn.StringProp("response"))
	return "Prompt:\n" + prompt + "\n\nResponse:\n" + answer
}

// TurnSummaryTexts prepares separate, redacted excerpts for helpers that read an exchange.
func TurnSummaryTexts(prompt, answer string) (string, string) {
	return middleOut(HideLikelySecrets(strings.TrimSpace(WithoutOffLimitsNote(prompt))), summaryPromptLength),
		shortReplies(HideLikelySecrets(strings.TrimSpace(answer)), summaryAnswerLength)
}

// shortReplies shortens a long response. Of several replies the first one keeps half of the room,
// because the answer to the prompt is mostly there; the others share the rest.
func shortReplies(response string, most int) string {
	first, more, several := strings.Cut(response, answerGoesOn)
	if !several || len([]rune(response)) <= most {
		return middleOut(response, most)
	}
	first = middleOut(first, most/2)
	return first + answerGoesOn + middleOut(more, most-len([]rune(first)))
}

// middleOut keeps the beginning and the end of a long text.
func middleOut(text string, most int) string {
	r := []rune(text)
	if len(r) <= most {
		return text
	}
	return string(r[:most*2/3]) + "\n[…]\n" + string(r[len(r)-most/3:])
}
