package parse

import (
	"regexp"
	"strings"
)

var (
	xmlOpenLineRe = regexp.MustCompile(`^<([A-Za-z][A-Za-z0-9_.:-]*)(\s+[^<>]*)?>(.*)$`)
	xmlInlineRe   = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9_.:-]*)(\s+[^<>]*)?>`)
)

func validXMLAttrs(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(trimmed, "/") {
		return "", false // self-closing tag, not a wrapper
	}
	return trimmed, true
}

func isXMLAutolink(tag, attrs string) bool {
	if attrs != "" {
		return false
	}
	low := strings.ToLower(tag)
	return strings.HasPrefix(low, "http:") || strings.HasPrefix(low, "https:") || strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "file:")
}

// parseXMLBlock parses a matched block-level <tag ...>...</tag> region (single-line or
// multi-line) and recursively parses its inner content as Markdown blocks so inner styling
// is preserved intact. Returns false if no matching closing </tag> exists.
func parseXMLBlock(raw []string, start int) (XMLBlock, int, bool) {
	trim := strings.TrimSpace(raw[start])
	m := xmlOpenLineRe.FindStringSubmatch(trim)
	if m == nil {
		return XMLBlock{}, start, false
	}
	tag := m[1]
	attrs, ok := validXMLAttrs(m[2])
	if !ok || isXMLAutolink(tag, attrs) {
		return XMLBlock{}, start, false
	}
	rest := m[3]
	closeTok := "</" + tag + ">"

	// Single-line wrapper: <tag attrs>inner</tag>
	if strings.HasSuffix(rest, closeTok) {
		inner := rest[:len(rest)-len(closeTok)]
		if xmlTagDepthDelta(inner, tag) == 0 {
			var blocks []Block
			if strings.TrimSpace(inner) != "" {
				blocks = Parse(inner)
			}
			return XMLBlock{Tag: tag, Attrs: attrs, Blocks: blocks}, start + 1, true
		}
	}

	// Multi-line wrapper: scan forward respecting code fences and same-tag nesting.
	var body []string
	if strings.TrimSpace(rest) != "" {
		body = append(body, rest)
	}
	depth := 1 + xmlTagDepthDelta(rest, tag)
	var fence Fence
	for j := start + 1; j < len(raw); j++ {
		lineTrim := strings.TrimSpace(raw[j])
		mark, inCode := fence.Next(lineTrim)
		if mark || inCode {
			body = append(body, raw[j])
			continue
		}
		if strings.HasSuffix(lineTrim, closeTok) {
			before := strings.TrimRight(raw[j], " \t")
			before = before[:len(before)-len(closeTok)]
			nextDepth := depth + xmlTagDepthDelta(before, tag) - 1
			if nextDepth == 0 {
				if strings.TrimSpace(before) != "" {
					body = append(body, before)
				}
				var blocks []Block
				if inner := strings.Join(body, "\n"); strings.TrimSpace(inner) != "" {
					blocks = Parse(inner)
				}
				return XMLBlock{Tag: tag, Attrs: attrs, Blocks: blocks}, j + 1, true
			}
			depth = nextDepth
			body = append(body, raw[j])
			continue
		}
		depth += xmlTagDepthDelta(raw[j], tag)
		body = append(body, raw[j])
	}
	return XMLBlock{}, start, false
}

// xmlTagDepthDelta counts net unclosed <tag...> vs </tag> occurrences in s.
func xmlTagDepthDelta(s, tag string) int {
	delta := 0
	closeTok := "</" + tag + ">"
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], closeTok) {
			delta--
			i += len(closeTok)
			continue
		}
		if s[i] == '<' {
			if m := xmlInlineRe.FindStringSubmatchIndex(s[i:]); m != nil && m[0] == 0 {
				openTag := s[i+m[2] : i+m[3]]
				rawAttrs := ""
				if m[4] >= 0 {
					rawAttrs = s[i+m[4] : i+m[5]]
				}
				if openTag == tag {
					if _, ok := validXMLAttrs(rawAttrs); ok {
						delta++
					}
				}
				i += m[1]
				continue
			}
		}
		i++
	}
	return delta
}

// xmlOpenLabel formats the before marker label: ‹tag› or ‹tag attrs›.
func xmlOpenLabel(tag, attrs string) string {
	if attrs != "" {
		return "‹" + tag + " " + attrs + "›"
	}
	return "‹" + tag + "›"
}

// splitInlineXML finds paired inline <tag attrs>inner</tag> spans outside backtick code
// spans, wrapping them with themed before/after markers while recursively styling inner text.
func splitInlineXML(s string, parseInner func(string) []Span) ([]Span, bool) {
	if !strings.Contains(s, "<") || !strings.Contains(s, "</") {
		return nil, false
	}
	var out []Span
	pos, found := 0, false
	inCode := false
	for i := 0; i < len(s); {
		if s[i] == '`' {
			inCode = !inCode
			i++
			continue
		}
		if inCode || s[i] != '<' {
			i++
			continue
		}
		m := xmlInlineRe.FindStringSubmatchIndex(s[i:])
		if m == nil || m[0] != 0 {
			i++
			continue
		}
		tag := s[i+m[2] : i+m[3]]
		rawAttrs := ""
		if m[4] >= 0 {
			rawAttrs = s[i+m[4] : i+m[5]]
		}
		attrs, ok := validXMLAttrs(rawAttrs)
		if !ok || isXMLAutolink(tag, attrs) {
			i += m[1]
			continue
		}
		contentStart := i + m[1]
		closeAt, closeEnd, ok := findInlineXMLClose(s, contentStart, tag)
		if !ok {
			i = contentStart
			continue
		}
		if i > pos {
			out = append(out, parseInner(s[pos:i])...)
		}
		out = append(out, Span{Text: xmlOpenLabel(tag, attrs) + " ", Look: "orchid"})
		if inner := s[contentStart:closeAt]; inner != "" {
			out = append(out, Inline(inner)...)
		}
		out = append(out, Span{Text: " ‹/" + tag + "›", Look: "plum"})
		found = true
		pos, i = closeEnd, closeEnd
	}
	if !found {
		return nil, false
	}
	if pos < len(s) {
		out = append(out, parseInner(s[pos:])...)
	}
	return out, true
}

func findInlineXMLClose(s string, from int, tag string) (int, int, bool) {
	closeTok := "</" + tag + ">"
	depth := 1
	inCode := false
	for i := from; i < len(s); {
		if s[i] == '`' {
			inCode = !inCode
			i++
			continue
		}
		if inCode {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], closeTok) {
			depth--
			if depth == 0 {
				return i, i + len(closeTok), true
			}
			i += len(closeTok)
			continue
		}
		if s[i] == '<' {
			if m := xmlInlineRe.FindStringSubmatchIndex(s[i:]); m != nil && m[0] == 0 {
				openTag := s[i+m[2] : i+m[3]]
				rawAttrs := ""
				if m[4] >= 0 {
					rawAttrs = s[i+m[4] : i+m[5]]
				}
				if openTag == tag {
					if _, ok := validXMLAttrs(rawAttrs); ok {
						depth++
					}
				}
				i += m[1]
				continue
			}
		}
		i++
	}
	return 0, 0, false
}
