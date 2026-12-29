package sheet

import (
	"strconv"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// State is a status as a word. What is fine stays quiet; what needs the
// reader is upper case and has the one colour of its kind.
func State(c render.Palette, state string) (string, vt.Color) {
	switch state {
	case "failed", "failing":
		return "FAIL", c.Rose
	case "blocked":
		return "BLOCKED", c.Rose
	case "needs_input", "waiting":
		return "WAITING", c.Amber
	case "review":
		return "REVIEW", c.Amber
	case "working", "running", "in_progress", "open":
		return strings.ReplaceAll(state, "_", " "), c.Text
	}
	return strings.ReplaceAll(state, "_", " "), c.TextDim
}

// Num writes n with thousands separators.
func Num(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Tokens writes a token count in thousands: 184.2k.
func Tokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return strconv.Itoa(n/1000) + "." + strconv.Itoa(n%1000/100) + "k"
}

// Ago writes minutes as one unit: 38m, 2h, 2d.
func Ago(mins int) string {
	switch {
	case mins < 60:
		return strconv.Itoa(mins) + "m"
	case mins < 60*24:
		return strconv.Itoa(mins/60) + "h"
	}
	return strconv.Itoa(mins/(60*24)) + "d"
}

// Dur writes seconds as 22s or 21m 00s.
func Dur(secs int) string {
	if secs < 60 {
		return strconv.Itoa(secs) + "s"
	}
	s := strconv.Itoa(secs % 60)
	if len(s) < 2 {
		s = "0" + s
	}
	return strconv.Itoa(secs/60) + "m " + s + "s"
}

// Tail cuts a path at its start, so the last part stays readable.
func Tail(path string, w int) string {
	r := []rune(path)
	if kit.Width(path) <= w || w < 2 {
		return kit.Cut(path, w)
	}
	for len(r) > 0 && kit.Width(string(r)) > w-1 {
		r = r[1:]
	}
	return "…" + string(r)
}

// Match finds query in text and returns the rune range of the match. A query
// in lower case ignores case; one with a capital letter does not.
func Match(query, text string) (from, to int, ok bool) {
	if query == "" {
		return 0, 0, true
	}
	q, t := []rune(query), []rune(text)
	if !strings.ContainsFunc(query, unicode.IsUpper) {
		t = []rune(strings.ToLower(text))
		if len(t) != len([]rune(text)) {
			t = []rune(text)
		}
	}
	for i := 0; i+len(q) <= len(t); i++ {
		if string(t[i:i+len(q)]) == query {
			return i, i + len(q), true
		}
	}
	return 0, 0, false
}

// Wrap breaks prose into lines of at most w cells, at spaces.
func Wrap(s string, w int) []string {
	if w < 1 {
		return nil
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = kit.Cut(word, w)
		case kit.Width(line)+1+kit.Width(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = kit.Cut(word, w)
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
