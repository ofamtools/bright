package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// RefTokenPrefix starts a reference written in a text: /ref:task-1234abcd or /ref:task:my-id.
const RefTokenPrefix = "/ref:"

// RefToken is one reference written in a text. Start and End are its place in bytes. Kind is
// empty when the text names only an ID. Only a lookup can tell if there is such a record.
type RefToken struct {
	Kind, ID   string
	Start, End int
}

// Written is what puts a reference to ref into a text. It always names the noun, so it finds
// the record whatever its ID looks like.
func (r Ref) Written() string { return RefTokenPrefix + r.Kind + ":" + r.ID }

// RefTokens finds what may be references in a text: /ref:… and plain IDs such as task-1234abcd.
// Like every sigil they stand at the start of a line or after a space, so quotes and
// brackets around one keep it plain text, and so does Markdown code. A full stop or comma after
// it does not belong to it.
func RefTokens(text string) []RefToken {
	if !strings.Contains(text, "-") && !strings.Contains(text, RefTokenPrefix) {
		return nil
	}
	var out []RefToken
	code := codeRanges(text)
	for at := 0; at < len(text); {
		r, size := utf8.DecodeRuneInString(text[at:])
		if unicode.IsSpace(r) {
			at += size
			continue
		}
		end := len(text)
		if n := strings.IndexFunc(text[at:], unicode.IsSpace); n >= 0 {
			end = at + n
		}
		for len(code) > 0 && code[0].end <= at {
			code = code[1:]
		}
		if len(code) > 0 && code[0].start <= at {
			at = end
			continue
		}
		word := strings.TrimRight(text[at:end], ".,;:!?")
		if kind, id, ok := parseRefWord(word); ok {
			out = append(out, RefToken{Kind: kind, ID: id, Start: at, End: at + len(word)})
		}
		at = end
	}
	return out
}

// textRange is a part of a text, in bytes.
type textRange struct{ start, end int }

// codeRanges are the fenced blocks and the `code` parts of a Markdown text, in order. A fence
// closes at one that is at least as long, so a block can hold a shorter one. One that never
// closes goes on to the end of the text, but a single backtick without a partner is no code.
func codeRanges(text string) []textRange {
	if !strings.Contains(text, "`") {
		return nil
	}
	var out []textRange
	fence, from, at := 0, 0, 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		start := at
		at += len(line)
		ticks := leadingTicks(strings.TrimLeft(line, " \t"))
		switch {
		case fence > 0:
			if ticks >= fence {
				out, fence = append(out, textRange{from, at}), 0
			}
		case ticks >= 3:
			fence, from = ticks, start
		default:
			out = append(out, inlineCode(line, start)...)
		}
	}
	if fence > 0 {
		out = append(out, textRange{from, len(text)})
	}
	return out
}

// inlineCode are the parts of a line between two equally long runs of backticks. offset is the
// place of the line in the text.
func inlineCode(line string, offset int) []textRange {
	var out []textRange
	for i := 0; i < len(line); {
		ticks := leadingTicks(line[i:])
		if ticks == 0 {
			i++
			continue
		}
		start := i
		i += ticks
		for j := i; j < len(line); j++ {
			n := leadingTicks(line[j:])
			if n == ticks {
				i = j + n
				out = append(out, textRange{offset + start, offset + i})
				break
			}
			j += n
		}
	}
	return out
}

func leadingTicks(s string) int { return len(s) - len(strings.TrimLeft(s, "`")) }

func parseRefWord(word string) (kind, id string, ok bool) {
	if rest, written := strings.CutPrefix(word, RefTokenPrefix); written {
		if before, after, both := strings.Cut(rest, ":"); both {
			return before, after, before != "" && after != ""
		}
		return "", rest, rest != ""
	}
	head, tail, dashed := strings.Cut(word, "-")
	if !dashed || len(head) < 2 || len(tail) < 2 || strings.ContainsFunc(head, func(r rune) bool { return r < 'a' || r > 'z' }) {
		return "", "", false
	}
	return "", word, !strings.ContainsFunc(tail, func(r rune) bool {
		return r != '-' && r != '_' && r != '.' && (r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r))
	})
}

// IDMayBeOf reports whether an ID begins like those of a noun: with the first letters of its
// name (task-, proj-, chec-) or a short form of it (cmd- for command, wt- for worktree).
func IDMayBeOf(id, kind string) bool {
	head, _, dashed := strings.Cut(id, "-")
	if !dashed || head == "" || kind == "" || head[0] != kind[0] {
		return false
	}
	at := 0
	for i := 0; i < len(kind) && at < len(head); i++ {
		if kind[i] == head[at] {
			at++
		}
	}
	return at == len(head)
}
