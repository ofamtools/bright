package modal

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// search is the text that n goes to.
type search struct {
	text    string
	pattern *regexp.Regexp
}

func (s *search) phrase() string { return s.text }

// in gives the matches in a line, as columns from and to.
func (s *search) in(text string) [][2]int {
	if s.pattern == nil {
		return nil
	}
	var out [][2]int
	for _, m := range s.pattern.FindAllStringIndex(text, -1) {
		if m[0] < m[1] {
			from := utf8.RuneCountInString(text[:m[0]])
			out = append(out, [2]int{from, from + utf8.RuneCountInString(text[m[0]:m[1]])})
		}
	}
	return out
}

// compile reads a search as a regular expression, or as plain text if it is none. Small letters
// find capital ones too, a capital letter only itself.
func compile(text string) *regexp.Regexp {
	if text == "" {
		return nil
	}
	flags := "(?i)"
	if strings.ContainsFunc(text, unicode.IsUpper) {
		flags = ""
	}
	if re, err := regexp.Compile(flags + text); err == nil {
		return re
	}
	return regexp.MustCompile(flags + regexp.QuoteMeta(text))
}

// Search sets what n and N look for. Empty stops it.
func (e *Editor) Search(text string) {
	e.search = &search{text: text, pattern: compile(text)}
}

// Searching is the text of the search.
func (e *Editor) Searching() string { return e.search.phrase() }

// SearchFrom goes to the first match at or after p, for a search that is still being typed.
func (e *Editor) SearchFrom(p Pos) bool {
	p = e.doc.clamp(p)
	for _, m := range e.Matches(p.Line) {
		if m[0] >= p.Col {
			e.Go(Pos{p.Line, m[0]})
			return true
		}
	}
	to, ok := e.nextMatch(p, 1)
	if ok {
		e.Go(to)
	}
	return ok
}

// Matches are the matches in a line, as columns from and to.
func (e *Editor) Matches(line int) [][2]int { return e.search.in(string(e.doc.line(line))) }

// nextMatch is the n-th match after p, or before it if n is negative. It goes on at the other
// end of the text.
func (e *Editor) nextMatch(p Pos, n int) (Pos, bool) {
	step := 1
	if n < 0 {
		step, n = -1, -n
	}
	found := false
	for range min(n, 1000) {
		q, ok := e.oneMatch(p, step)
		if !ok {
			break
		}
		p, found = q, true
	}
	if !found && e.search.phrase() != "" {
		e.say("Not found: "+e.search.phrase(), true)
	}
	return p, found
}

func (e *Editor) oneMatch(p Pos, step int) (Pos, bool) {
	count := e.doc.count()
	for i := range count + 1 {
		line := ((p.Line+step*i)%count + count) % count
		all := e.Matches(line)
		for k := range all {
			m := all[k]
			if step < 0 {
				m = all[len(all)-1-k]
			}
			if i > 0 || step > 0 && m[0] > p.Col || step < 0 && m[0] < p.Col {
				return Pos{line, m[0]}, true
			}
		}
	}
	return p, false
}

// searchWord searches for the word under the cursor.
func (e *Editor) searchWord() bool {
	s, ok := e.doc.wordObject(e.cursor, false, false)
	word := e.doc.slice(s.from, s.to)
	if !ok || strings.TrimSpace(word) == "" {
		return false
	}
	text := regexp.QuoteMeta(word)
	if class(e.doc.at(s.from), false) == 2 {
		text = `\b` + text + `\b`
	}
	e.search = &search{text: word, pattern: compile(text)}
	e.cursor = s.from
	return true
}
