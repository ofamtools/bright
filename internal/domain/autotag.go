package domain

import (
	"strings"
	"unicode"
)

// InlineAutoTagFields are the text properties scanned for inline `#tag` tokens
// when creating or updating a record.
var InlineAutoTagFields = []string{"title", "body", "prompt", "description"}

// SupportsInlineAutoTags reports whether records of kind should automatically
// extract inline `#tag` tokens into their `tags` property. Internal/config
// kinds are excluded so setting descriptions or theme hex tokens stay untouched.
func SupportsInlineAutoTags(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "", "noun", "binding", "mode", "theme", "setting", "harness", "profile", "tag", "draft", "step_signal", "view", "scope":
		return false
	default:
		return true
	}
}

// ExtractInlineHashtags parses inline `#word`, `#foo-bar`, `#foo_bar`, and
// `#foo:bar` hashtag tokens from text, returning unique normalized lowercase
// tag names (without the leading `#`) in first-seen order.
//
// It intentionally ignores:
//   - Markdown headings (`# Heading`, `## Subheading`, `##tag`)
//   - Hex colors (`#fff`, `#000`, `#1a2b3c`, `#FF2E97`, `#1a2b3c80`, `#1a2b`)
//   - Pure numbers (`#123`, `#42`)
//   - URL fragments and mid-word hashes (`https://example.com#section`, `foo#bar`, `C#`, `&#123;`)
func ExtractInlineHashtags(text string) []string {
	if !strings.ContainsRune(text, '#') {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	n := len(text)
	for i := 0; i < n; i++ {
		if text[i] != '#' {
			continue
		}
		if i > 0 && !isInlineTagBoundary(rune(text[i-1])) {
			continue
		}
		j := i + 1
		for j < n && isInlineTagChar(text[j]) {
			j++
		}
		if j <= i+1 {
			continue
		}
		raw := strings.TrimRight(text[i+1:j], "-_:")
		if raw == "" {
			i = j - 1
			continue
		}
		if !isValidInlineHashtag(raw) {
			i = j - 1
			continue
		}
		norm := strings.ToLower(raw)
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
		i = j - 1
	}
	return out
}

// ExtractInlineHashtagsFromProps scans the given string properties (defaulting to
// InlineAutoTagFields when keys is empty) and returns unique normalized inline
// hashtag names in first-seen order.
func ExtractInlineHashtagsFromProps(props map[string]any, keys ...string) []string {
	if len(props) == 0 {
		return nil
	}
	if len(keys) == 0 {
		keys = InlineAutoTagFields
	}
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		raw, ok := props[k]
		if !ok {
			continue
		}
		text, ok := raw.(string)
		if !ok || text == "" {
			continue
		}
		for _, tag := range ExtractInlineHashtags(text) {
			if !seen[tag] {
				seen[tag] = true
				out = append(out, tag)
			}
		}
	}
	return out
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
