package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TopicPart is the place of a part in a turn's prompt or response: where it begins and how
// long it is, in bytes. The text itself is not copied. Words are its first words and Last its
// last ones, just enough to find it again after the text was corrected.
type TopicPart struct {
	In    string `json:"in"`
	At    int    `json:"at"`
	Len   int    `json:"len"`
	Words string `json:"words"`
	Last  string `json:"last,omitempty"`
}

const (
	partWordsBytes = 80
	partLastBytes  = 40
)

// NewTopicPart is text[from:to] of a turn's property.
func NewTopicPart(in, text string, from, to int) TopicPart {
	words := text[from:to]
	p := TopicPart{In: in, At: from, Len: len(words), Words: words}
	if len(words) <= partWordsBytes+partLastBytes {
		return p
	}
	head, tail := partWordsBytes, len(words)-partLastBytes
	for !utf8.RuneStart(words[head]) {
		head--
	}
	for !utf8.RuneStart(words[tail]) {
		tail++
	}
	if at := strings.LastIndexAny(words[:head], " \n"); at > 0 {
		head = at
	}
	if at := strings.IndexAny(words[tail:], " \n"); at >= 0 && tail+at+1 < len(words) {
		tail += at + 1
	}
	p.Words, p.Last = words[:head], words[tail:]
	return p
}

// Find says where the part is in the text as it is now.
func (p TopicPart) Find(text string) (from, to int, ok bool) {
	if end := p.At + p.Len; p.At >= 0 && p.Len > 0 && end <= len(text) && strings.HasPrefix(text[p.At:end], p.Words) && strings.HasSuffix(text[p.At:end], p.Last) {
		return p.At, end, true
	}
	if from, to, ok = FindWords(text, p.Words, p.At); ok && p.Last != "" {
		if _, end, found := FindWords(text[to:], p.Last, max(0, p.Len-len(p.Words)-len(p.Last))); found {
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
