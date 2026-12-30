package domain

import (
	"regexp"
	"strings"
)

// answerGoesOn separates the parts of an answer that an agent gave in more than one go,
// for example before and after background work.
const answerGoesOn = "\n\n---\n*Continued*\n\n"

// JoinAnswers adds a later answer to the turn's earlier one.
func JoinAnswers(before, more string) string {
	before, more = strings.TrimSpace(before), strings.TrimSpace(more)
	switch {
	case more == "" || before == more || strings.HasSuffix(before, answerGoesOn+more):
		return before
	case before == "", strings.HasPrefix(more, before+answerGoesOn): // it holds the earlier one
		return more
	}
	return before + answerGoesOn + more
}

var (
	reMDLink  = regexp.MustCompile(`!?\[([^\]\n]+)\]\([^)\n]*\)`)
	reMDMarks = regexp.MustCompile("\\*\\*|`")
	reMDItem  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?`)
)

// AnswerPreview is the start of a Markdown answer as short plain text, for a card: no
// code, tables or marks. An answer in several parts shows the last one, its outcome.
func AnswerPreview(md string) string {
	const maxLines, maxBytes = 12, 1200
	md = LastReply(md)
	var kept, blocks []string // blocks: code and tables, used when there is nothing else
	size, fence := 0, ""
	for raw := range strings.Lines(md) {
		line := strings.TrimSpace(raw)
		mark := ""
		for _, f := range []string{"```", "~~~"} {
			if strings.HasPrefix(line, f) {
				mark = f
			}
		}
		switch {
		case line == "":
		case fence != "":
			if mark == fence {
				fence = ""
			} else if len(blocks) < maxLines {
				blocks = append(blocks, line)
			}
		case mark != "":
			fence = mark
		case strings.HasPrefix(line, "|"):
			if len(blocks) < maxLines && strings.Trim(line, "|-: ") != "" {
				blocks = append(blocks, strings.TrimSpace(strings.Trim(line, "|")))
			}
		case strings.Trim(line, "-*_= ") == "":
		default:
			if strings.HasPrefix(line, "#") {
				line = strings.TrimSpace(strings.TrimLeft(line, "#"))
			}
			line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
			if item := reMDItem.FindString(line); item != "" && !(item[0] >= '0' && item[0] <= '9') {
				line = "• " + line[len(item):]
			}
			line = reMDMarks.ReplaceAllString(reMDLink.ReplaceAllString(line, "$1"), "")
			if line != "" {
				kept, size = append(kept, line), size+len(line)
			}
		}
		if len(kept) == maxLines || size > maxBytes {
			break
		}
	}
	if len(kept) == 0 {
		kept = blocks
	}
	return strings.Join(kept, "\n")
}

// TurnHasAnswer reports whether a turn carries a non-empty answer without running
// Markdown preview formatting or regular expressions.
func TurnHasAnswer(turn Record) bool {
	if !AnswerFromAgent(turn) {
		return strings.TrimSpace(turn.StringProp("response")) != ""
	}
	return strings.TrimSpace(AnswerOf(turn)) != ""
}

// TurnAnswer is a turn's answer for a card. What was read from the screen is short and
// plain already, and stays as it is.
func TurnAnswer(turn Record) string {
	if !AnswerFromAgent(turn) {
		return strings.TrimSpace(turn.StringProp("response"))
	}
	return AnswerPreview(AnswerOf(turn))
}
