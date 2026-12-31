package domain

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
)

// QuestionFirstSetting on gives the summary of a turn this form: what you asked, a blank line,
// the answer, and how it ended. Off, it is only what the model says.
const QuestionFirstSetting = "summary.question_first"

const (
	questionLength = 400
	questionGap    = "\n\n" // between the question and the answer; neither of the two has one
)

// answerOnlyRule tells the model that Mabuchii itself writes the question.
const answerOnlyRule = `

Form: Mabuchii puts the question, which is the prompt above, in front of what you write. So write only the answer, and do not repeat or describe the question.
- "headline" is the direct answer to what was asked, in one or two short plain sentences. The response can have several parts with "*Continued*" between them, and the answer is often in an early one. Give that answer, not only the last news.
- "summary" says in one or two short plain sentences how it ended, if the response went on after that answer. Otherwise it is empty.
- Say what is so. Never begin with "The turn", "The assistant", "The agent" or "The user".`

// TurnQuestion is what the owner asked in a turn, in the owner's words: without the note of who
// sent it, the files put in front of it, and blank lines. A long one keeps its beginning and its
// end, because the question can stand after what was pasted. It is empty without a prompt.
func TurnQuestion(turn Record) string {
	said := HideLikelySecrets(SaidText(turn))
	text := strings.Join(meaningfulLines(cmp.Or(withoutLeadingFiles(said), said)), "\n")
	if len([]rune(text)) <= questionLength {
		return text
	}
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) <= questionLength {
		return string(r)
	}
	head, tail := string(r[:questionLength*2/3]), string(r[len(r)-questionLength/3:])
	if at := strings.LastIndexByte(head, ' '); at > 0 {
		head = head[:at]
	}
	if _, rest, ok := strings.Cut(tail, " "); ok {
		tail = rest
	}
	return head + " … " + tail
}

// withoutLeadingFiles is a prompt without the paths of attached files and the marks of attached
// images that it begins with.
func withoutLeadingFiles(text string) string {
	for {
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, "[Image #") {
			if _, rest, ok := strings.Cut(text, "]"); ok {
				text = rest
				continue
			}
		}
		word, end := text, len(text)
		for i, r := range text {
			if (r == ' ' || r == '\t' || r == '\n') && (i == 0 || text[i-1] != '\\') { // "\ " is in a path
				word, end = text[:i], i
				break
			}
		}
		if alone := end == len(text) || text[end] == '\n'; !attachedFile(word, alone) {
			return text
		}
		text = text[end:]
	}
}

// attachedFile reports whether a word is the path of a file that was attached: a picture, a copy
// that Mabuchii made, or a path alone on its line. Another path can be what the sentence is about,
// and a command such as /review is none.
func attachedFile(word string, alone bool) bool {
	path := strings.ToLower(strings.TrimPrefix(strings.Trim(word, `"'`), "@"))
	if !strings.HasPrefix(path, "~/") && (!strings.HasPrefix(path, "/") || !strings.Contains(path[1:], "/")) {
		return false
	}
	return alone || strings.Contains(path, "/attachments/") ||
		slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".pdf"}, filepath.Ext(path))
}

// questionFirst puts a summary together. Without a question it is the answer alone.
func questionFirst(question string, answer []string) string {
	var lines []string
	for _, line := range answer {
		for _, line = range meaningfulLines(line) {
			if line != question && !slices.Contains(lines, line) {
				lines = append(lines, line)
			}
		}
	}
	said := strings.Join(lines, "\n")
	if question == "" || said == "" {
		return said
	}
	return question + questionGap + said
}

// QuestionFirstSummary is the summary of a turn from what the model wrote about it. It is empty
// when the model gave no answer.
func QuestionFirstSummary(turn Record, out AgentSummaryOutput) string {
	out = normalizeAgentSummaryOutput(out)
	answer := []string{out.Headline, out.Summary}
	if strings.TrimSpace(out.Headline+out.Summary) == "" {
		answer = out.Bullets
	}
	return questionFirst(TurnQuestion(turn), answer)
}

// QuestionFirstWithoutModel is that summary from the words of the agent: the start of its first
// reply, and of its last one if it went on. Give it the turn with all replies.
func QuestionFirstWithoutModel(turn Record) string {
	if !TurnCanBeSummarized(turn) {
		return ""
	}
	replies := Replies(turn.StringProp("response"))
	start := func(reply string, most int) []string {
		lines := meaningfulLines(AnswerPreview(reply))
		return lines[:min(most, len(lines))]
	}
	if len(replies) == 0 {
		return ""
	}
	answer := start(replies[0], 2)
	if len(replies) > 1 {
		answer = append(answer, start(replies[len(replies)-1], 1)...)
	}
	return questionFirst(TurnQuestion(turn), answer)
}

// SummaryAnswer is the summary of a turn without the question that Mabuchii put in front, for a
// place that shows the prompt too, or has room for one line.
func SummaryAnswer(turn Record) string {
	summary := strings.TrimSpace(turn.StringProp("summary"))
	if question, answer, ok := strings.Cut(summary, questionGap); ok && question == TurnQuestion(turn) {
		return strings.TrimSpace(answer)
	}
	return summary
}

// InLine is what a place with room for one line shows of a property whose text is text. Of the
// summary of a turn that is the answer, because the prompt stands next to it.
func InLine(rec Record, name, text string) string {
	if rec.Kind == "turn" && name == "summary" {
		return strings.Join(meaningfulLines(SummaryAnswer(rec)), " ")
	}
	return text
}
