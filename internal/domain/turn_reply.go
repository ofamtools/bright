package domain

import "strings"

// LastAnswerPart is the Markdown of an answer that a card starts with: of an answer in
// several parts the last one, its outcome.
func LastAnswerPart(md string) string {
	if at := strings.LastIndex(md, answerGoesOn); at >= 0 {
		md = md[at+len(answerGoesOn):]
	}
	return strings.TrimSpace(md)
}
