package domain

import (
	"slices"
	"strings"
	"unicode"
)

// InlineAutoTagFields are the text properties scanned for inline `#tag` tokens on every noun,
// also on one that does not declare them. InlineTagFields adds those of the schema.
var InlineAutoTagFields = []string{"title", "body", "prompt", "description"}

// SupportsInlineAutoTags reports whether records of kind should automatically
// extract inline `#tag` tokens into their `tags` property. Internal/config
// kinds are excluded so setting descriptions or theme hex tokens stay untouched.
func SupportsInlineAutoTags(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "", "noun", "binding", "mode", "theme", "setting", "harness", "profile", "tag", "draft", "step_signal", "view", "scope",
		"change", "seed", "data_version", "system_source":
		return false
	default:
		return true
	}
}

// InlineTag is one `#tag` in a text. Start and End are its place in bytes.
type InlineTag struct {
	Name       string
	Start, End int
	// Drop is set for `#!tag`: the tag counts, and its text goes away whatever the tag says.
	Drop bool
	// Quoted is set for a tag in quotes or code. It is only mentioned there, so the text stays
	// and the tag does nothing beyond being attached.
	Quoted bool
}

// InlineTags parses inline `#word`, `#foo-bar`, `#foo_bar`, `#foo:bar` and `#!word` tokens in the
// order of the text, with lowercase names.
//
// It intentionally ignores:
//   - Markdown headings (`# Heading`, `## Subheading`, `##tag`)
//   - Hex colors (`#fff`, `#000`, `#1a2b3c`, `#FF2E97`, `#1a2b3c80`, `#1a2b`)
//   - Pure numbers (`#123`, `#42`)
//   - URL fragments and mid-word hashes (`https://example.com#section`, `foo#bar`, `C#`, `&#123;`)
//   - A tag that a shortened title cuts off (`#urg…`)
func InlineTags(text string) []InlineTag {
	if !strings.ContainsRune(text, '#') {
		return nil
	}
	var out []InlineTag
	fence, code := false, false
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\n':
			code = false
			continue
		case '`':
			if strings.HasPrefix(text[i:], "```") {
				fence, code = !fence, false
				i += 2
			} else if !fence {
				code = !code
			}
			continue
		case '#':
		default:
			continue
		}
		if i > 0 && !isInlineTagBoundary(rune(text[i-1])) {
			continue
		}
		from := i + 1
		drop := from < len(text) && text[from] == '!'
		if drop {
			from++
		}
		end := from
		for end < len(text) && isInlineTagChar(text[end]) {
			end++
		}
		start, raw := i, strings.TrimRight(text[from:end], "-_:")
		if end > from {
			i = end - 1
		}
		if !isValidInlineHashtag(raw) || strings.HasPrefix(text[end:], "…") {
			continue
		}
		quoted := fence || code || start > 0 && strings.ContainsRune("\"'", rune(text[start-1]))
		out = append(out, InlineTag{Name: strings.ToLower(raw), Start: start, End: end, Drop: drop, Quoted: quoted})
	}
	return out
}

// ExtractInlineHashtags returns the unique lowercase names of the inline tags of a text, without
// the leading `#`, in first-seen order.
func ExtractInlineHashtags(text string) []string {
	var out []string
	for _, tag := range InlineTags(text) {
		if !slices.Contains(out, tag.Name) {
			out = append(out, tag.Name)
		}
	}
	return out
}

// ActingTags are the names of the inline tags that are not only mentioned in quotes or code.
func ActingTags(text string) []string {
	var out []string
	for _, tag := range InlineTags(text) {
		if !tag.Quoted && !slices.Contains(out, tag.Name) {
			out = append(out, tag.Name)
		}
	}
	return out
}

// StripInlineTags takes the tags that drop accepts out of a text. A tag between two spaces takes
// one of them along, and so does a tag at the start or the end of a line. A text that is nothing
// but such tags stays, because a record without any text says nothing.
func StripInlineTags(text string, drop func(InlineTag) bool) string {
	var out strings.Builder
	at := 0
	for _, tag := range InlineTags(text) {
		if !drop(tag) {
			continue
		}
		out.WriteString(text[at:tag.Start])
		at = tag.End
		left := out.String()
		open := left == "" || strings.HasSuffix(left, " ") || strings.HasSuffix(left, "\n")
		closed := at == len(text) || text[at] == '\n'
		switch {
		case open && !closed && text[at] == ' ':
			at++
		case closed && strings.HasSuffix(left, " "):
			out.Reset()
			out.WriteString(left[:len(left)-1])
		}
	}
	if at == 0 {
		return text
	}
	out.WriteString(text[at:])
	if strings.TrimSpace(out.String()) == "" {
		return strings.ReplaceAll(text, "#!", "#")
	}
	return out.String()
}

func isInlineTagBoundary(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '(', '[', '{', '"', '\'', '`', ',', ';':
		return true
	default:
		return false
	}
}

func isInlineTagChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '-' || ch == '_' || ch == ':'
}

func isValidInlineHashtag(raw string) bool {
	if raw == "" {
		return false
	}
	first := raw[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
		return false
	}
	hasLetter := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return false
	}
	if isInlineHexColor(raw) {
		return false
	}
	return true
}

func isInlineHexColor(s string) bool {
	l := len(s)
	if l != 3 && l != 4 && l != 6 && l != 8 {
		return false
	}
	hasDigit := false
	for i := 0; i < l; i++ {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			hasDigit = true
		case (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F'):
		default:
			return false
		}
	}
	// 4-char all-letter hex words like "feed" or "cafe" are common tags, whereas
	// 4-char hex tokens with digits (like "1a2b", "0000") are RGBA/hex literals.
	if l == 4 && !hasDigit {
		return false
	}
	return true
}
