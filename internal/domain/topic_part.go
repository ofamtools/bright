package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TopicPart is a part of a turn's prompt or response. At is where it begins, in bytes. Words
// are its exact words, so it is found again after the text was corrected. A long part keeps
// only its beginning in Words and its end in Last.
type TopicPart struct {
	In    string `json:"in"`
	At    int    `json:"at"`
	Words string `json:"words"`
	Last  string `json:"last,omitempty"`
}

const (
	wholePartBytes = 2000
	partEndBytes   = 300
)

// NewTopicPart is text[from:to] of a turn's property.
func NewTopicPart(in, text string, from, to int) TopicPart {
	words := text[from:to]
	if len(words) <= wholePartBytes {
		return TopicPart{In: in, At: from, Words: words}
	}
	head, tail := partEndBytes, len(words)-partEndBytes
	for !utf8.RuneStart(words[head]) {
		head--
	}
	for !utf8.RuneStart(words[tail]) {
		tail++
	}
	return TopicPart{In: in, At: from, Words: words[:head], Last: words[tail:]}
}

// Find says where the part is in the text as it is now.
func (p TopicPart) Find(text string) (from, to int, ok bool) {
	if p.At >= 0 && p.At <= len(text) && p.Words != "" && strings.HasPrefix(text[p.At:], p.Words) {
		from, to, ok = p.At, p.At+len(p.Words), true
	} else {
		from, to, ok = FindWords(text, p.Words, p.At)
	}
	if ok && p.Last != "" {
		if _, end, found := FindWords(text[to:], p.Last, 0); found {
			to += end
		}
	}
	return from, to, ok
}

type textWord struct {
	text     string
	from, to int
}

func textWords(text string) []textWord {
	var out []textWord
	start := -1
	for i, r := range text {
		if inWord := unicode.IsLetter(r) || unicode.IsDigit(r); inWord && start < 0 {
			start = i
		} else if !inWord && start >= 0 {
			out = append(out, textWord{strings.ToLower(text[start:i]), start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, textWord{strings.ToLower(text[start:]), start, len(text)})
	}
	return out
}

// FindWords finds a quote in a text by its words. Spaces, line breaks, signs and capitals do
// not matter. Of several places it takes the one nearest to near. When the quote is not there
// it takes the most similar place, if at least three in four words agree.
func FindWords(text, quote string, near int) (from, to int, ok bool) {
	have, want := textWords(text), textWords(quote)
	if len(want) == 0 || len(have) == 0 {
		return 0, 0, false
	}
	n := min(len(want), len(have))
	best, bestAway, at := 0, 0, -1
	for i := 0; i+n <= len(have); i++ {
		same := 0
		for j := range n {
			if have[i+j].text == want[j].text {
				same++
			}
		}
		away := have[i].from - near
		if away < 0 {
			away = -away
		}
		if same > best || same == best && at >= 0 && away < bestAway {
			best, bestAway, at = same, away, i
		}
	}
	if at < 0 || best*4 < len(want)*3 {
		return 0, 0, false
	}
	return have[at].from, sentenceSigns(text, have[at+n-1].to), true
}

// sentenceSigns moves the end of a part behind the signs that close it.
func sentenceSigns(text string, end int) int {
	for end < len(text) && strings.ContainsRune(".,;:!?)\"'`", rune(text[end])) {
		end++
	}
	return end
}
