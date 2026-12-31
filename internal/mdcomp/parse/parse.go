package parse

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/page/refpill"
)

var (
	inlineMark = regexp.MustCompile(
		`(\*+)` +
			"|`([^`\n]+)`" +
			`|\[([^\]\n]+)\]\(([^\s)]+)\)` +
			`|((?:https?|file)://[^\s<>()\[\]"'` + "`" + `|]+)` +
			`|\\[\\*]`,
	)
	webAddr     = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `|]+`)
	fileBlockRe = regexp.MustCompile("^(`{3,})([a-z0-9]+) read=([0-9]+)( plain)?$")
	calloutRe   = regexp.MustCompile(`(?i)^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:\s+(.*))?$`)
	orderedRe   = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
)

func letterAt(s string, i int) bool {
	return i >= 0 && i < len(s) && (s[i] == '_' || unicode.IsLetter(rune(s[i])) || unicode.IsDigit(rune(s[i])))
}

// Inline splits a line into **bold**, *italic*, `code`, [label](url), bare URLs, and
// inline <tag ...>...</tag> markers while keeping inner styling intact.
func Inline(s string) []Span {
	if spans, ok := splitInlineXML(s, parseInlineMarks); ok {
		return spans
	}
	return parseInlineMarks(s)
}

// emphasis pairs whole runs of stars. A different run length is a literal,
// and escaped stars in the text do not end the span.
func emphasis(s string, start, body int) (Span, int, bool) {
	width := body - start
	if width > 3 || (width == 1 && letterAt(s, start-1)) {
		return Span{}, body, false
	}
	for i := body; i < len(s); i++ {
		switch s[i] {
		case '\n':
			return Span{}, body, false
		case '\\':
			if i+1 < len(s) && (s[i+1] == '*' || s[i+1] == '\\') {
				i++
			}
		case '*':
			end := i + width
			if !strings.HasPrefix(s[i:], s[start:body]) || (end < len(s) && s[end] == '*') ||
				(width == 1 && letterAt(s, end)) {
				return Span{}, body, false
			}
			text := s[body:i]
			if text == "" || strings.TrimSpace(text) != text {
				return Span{}, body, false
			}
			look := [...]string{"", "italic", "bold", "bold-italic"}[width]
			return Span{Text: unescapeStars.Replace(text), Look: look}, end, true
		}
	}
	return Span{}, body, false
}

var unescapeStars = strings.NewReplacer(`\*`, "*", `\\`, `\`)

func parseInlineMarks(s string) []Span {
	var out []Span
	pos := 0
	for scan := 0; scan < len(s); {
		m := inlineMark.FindStringSubmatchIndex(s[scan:])
		if m == nil {
			break
		}
		start, end := scan+m[0], scan+m[1]
		var span Span
		switch {
		case m[2] >= 0:
			var ok bool
			span, end, ok = emphasis(s, start, end)
			if !ok {
				scan = end
				continue
			}
		case m[4] >= 0:
			span = Span{Text: s[scan+m[4] : scan+m[5]], Look: "code"}
		case m[6] >= 0:
			span = Span{Text: s[scan+m[6] : scan+m[7]], Look: "link", URI: s[scan+m[8] : scan+m[9]]}
		case m[10] >= 0:
			raw := s[start:end]
			url := strings.TrimRight(raw, ".,;:!?*_")
			span = Span{Text: url, Look: "link", URI: url}
			end = start + len(url)
		default:
			span = Span{Text: s[start+1 : end]}
		}
		if start > pos {
			out = append(out, Span{Text: s[pos:start]})
		}
		out = append(out, span)
		pos, scan = end, end
	}
	if pos < len(s) {
		out = append(out, Span{Text: s[pos:]})
	}
	return out
}

// PlainText joins the text of spans.
func PlainText(spans []Span) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// Unmarked strips inline Markdown syntax from text.
func Unmarked(text string) string { return PlainText(Inline(text)) }

// FirstURL returns the first link target (Markdown [label](target) or bare http(s)/file URL)
// in text, trimming trailing punctuation on bare URLs.
func FirstURL(text string) string {
	for _, sp := range Inline(text) {
		if sp.Look == "link" && sp.URI != "" {
			return sp.URI
		}
	}
	return strings.TrimRight(webAddr.FindString(text), ".,;:!?*_")
}

// SpreadSpans distributes inline spans across wrapped lines in character order.
func SpreadSpans(spans []Span, lines []string) [][]Span {
	type tag struct{ look, uri string }
	var src []rune
	var tags []tag
	for _, sp := range spans {
		for _, r := range sp.Text {
			src, tags = append(src, r), append(tags, tag{sp.Look, sp.URI})
		}
	}
	out := make([][]Span, len(lines))
	at := 0
	for i, line := range lines {
		for _, r := range line {
			var t tag
			if unicode.IsSpace(r) {
				if at < len(src) && unicode.IsSpace(src[at]) {
					t = tags[at]
				}
				for at < len(src) && unicode.IsSpace(src[at]) {
					at++
				}
			} else {
				for at < len(src) && src[at] != r {
					at++
				}
				if at < len(src) {
					t, at = tags[at], at+1
				}
			}
			if n := len(out[i]); n > 0 && out[i][n-1].Look == t.look && out[i][n-1].URI == t.uri {
				out[i][n-1].Text += string(r)
			} else {
				out[i] = append(out[i], Span{Text: string(r), Look: t.look, URI: t.uri})
			}
		}
	}
	return out
}

// CarryPills carries open refpill markers across wrapped span lines.
func CarryPills(lines [][]Span) [][]Span {
	var texts []string
	for _, spans := range lines {
		for _, sp := range spans {
			texts = append(texts, sp.Text)
		}
	}
	texts = refpill.Carry(texts)
	for _, spans := range lines {
		for i := range spans {
			spans[i].Text, texts = texts[0], texts[1:]
		}
	}
	return lines
}

// Parse parses Markdown text into typed block components while preserving 0-based line indices.
func Parse(md string) []Block {
	raw := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var out []Block
	for i := 0; i < len(raw); {
		line, trim := raw[i], strings.TrimSpace(raw[i])
		switch {
		case trim == "":
			out, i = append(out, Blank{}), i+1
		case fileBlockRe.MatchString(line):
			if fb, next, ok := parseFileBlock(raw, i); ok {
				out, i = append(out, fb), next
				continue
			}
			fallthrough
		default:
			if ch, n, info, ok := openFence(trim); ok {
				var body []string
				for i++; i < len(raw); i++ {
					if isCloseFence(strings.TrimSpace(raw[i]), ch, n) {
						i++
						break
					}
					body = append(body, raw[i])
				}
				lang := ""
				if fields := strings.Fields(info); len(fields) > 0 {
					lang = strings.ToLower(fields[0])
				}
				out = append(out, CodeBlock{Lang: lang, Lines: body})
				continue
			}
			if isDivider(trim) {
				out, i = append(out, Divider{}), i+1
				continue
			}
			if xb, next, ok := parseXMLBlock(raw, i); ok {
				out, i = append(out, xb), next
				continue
			}
			if lvl, text, ok := HeadingLine(trim); ok {
				out, i = append(out, Heading{Level: lvl, Text: text, Spans: Inline(text)}), i+1
				continue
			}
			if isTableLine(trim) {
				tbl, next := parseTable(raw, i)
				out, i = append(out, tbl), next
				continue
			}
			if strings.HasPrefix(trim, ">") {
				blk, next := parseQuoteOrCallout(raw, i)
				out, i = append(out, blk), next
				continue
			}
			if item, ok := CheckLine(line, i); ok {
				items := []ChecklistItem{item}
				for i++; i < len(raw); i++ {
					next, ok := CheckLine(raw[i], i)
					if !ok {
						break
					}
					items = append(items, next)
				}
				out = append(out, Checklist{Items: items})
				continue
			}
			if item, ok := parseListItem(line); ok {
				items := []ListItem{item}
				for i++; i < len(raw); i++ {
					if _, chk := CheckLine(raw[i], i); chk {
						break
					}
					next, ok := parseListItem(raw[i])
					if !ok {
						break
					}
					items = append(items, next)
				}
				out = append(out, List{Ordered: item.Ordered, Items: items})
				continue
			}
			lines := []string{line}
			for i++; i < len(raw) && !startsBlock(raw[i]); i++ {
				if _, _, ok := parseXMLBlock(raw, i); ok {
					break
				}
				lines = append(lines, raw[i])
			}
			out = append(out, Paragraph{Lines: lines})
		}
	}
	return out
}

func startsBlock(line string) bool {
	trim := strings.TrimSpace(line)
	if trim == "" || isDivider(trim) || isTableLine(trim) || strings.HasPrefix(trim, ">") {
		return true
	}
	if _, _, _, ok := openFence(trim); ok {
		return true
	}
	if _, _, ok := HeadingLine(trim); ok {
		return true
	}
	if _, ok := CheckLine(line, 0); ok {
		return true
	}
	_, ok := parseListItem(line)
	return ok
}

func parseFileBlock(raw []string, start int) (FileBlock, int, bool) {
	m := fileBlockRe.FindStringSubmatch(raw[start])
	if m == nil {
		return FileBlock{}, start, false
	}
	for j := start + 1; j < len(raw); j++ {
		if strings.TrimRight(raw[j], " \t") == m[1] {
			return FileBlock{Raw: strings.Join(raw[start:j+1], "\n")}, j + 1, true
		}
	}
	return FileBlock{}, start, false
}

func openFence(trim string) (byte, int, string, bool) {
	if len(trim) < 3 || (trim[0] != '`' && trim[0] != '~') {
		return 0, 0, "", false
	}
	ch, n := trim[0], 0
	for n < len(trim) && trim[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	return ch, n, strings.TrimSpace(trim[n:]), true
}

func isCloseFence(trim string, ch byte, minN int) bool {
	if len(trim) < minN {
		return false
	}
	for i := range len(trim) {
		if trim[i] != ch {
			return false
		}
	}
	return true
}

// Fence follows the code fences of a text line by line, as Parse does.
type Fence struct {
	ch byte
	n  int // how long the open fence is, 0 outside of code
}

// Next says of a trimmed line whether it opens or closes a fence, and whether it is code.
func (f *Fence) Next(trim string) (mark, code bool) {
	if f.n > 0 {
		if isCloseFence(trim, f.ch, f.n) {
			f.n = 0
			return true, false
		}
		return false, true
	}
	ch, n, _, ok := openFence(trim)
	if ok {
		f.ch, f.n = ch, n
	}
	return ok, false
}

// Checks lists the checkboxes of a text.
func Checks(md string) []ChecklistItem {
	var out []ChecklistItem
	for _, blk := range Parse(md) {
		if list, ok := blk.(Checklist); ok {
			out = append(out, list.Items...)
		}
	}
	return out
}

func isDivider(trim string) bool {
	if len(trim) < 3 {
		return false
	}
	var mark rune
	count := 0
	for _, r := range trim {
		if r == ' ' || r == '\t' {
			continue
		}
		if r != '-' && r != '*' && r != '_' || (mark != 0 && r != mark) {
			return false
		}
		mark, count = r, count+1
	}
	return count >= 3
}

// HeadingLine parses an ATX heading line (# to ###### followed by whitespace).
func HeadingLine(trim string) (int, string, bool) {
	n := 0
	for n < len(trim) && n < 6 && trim[n] == '#' {
		n++
	}
	if n == 0 || n >= len(trim) || (trim[n] != ' ' && trim[n] != '\t') {
		return 0, "", false
	}
	return n, strings.TrimSpace(trim[n:]), true
}

func isTableLine(trim string) bool {
	return strings.HasPrefix(trim, "|") && strings.Count(trim, "|") >= 2
}

func parseTable(raw []string, start int) (Table, int) {
	var rows [][][]Span
	var aligns []Align
	headIdx, i := -1, start
	for ; i < len(raw) && strings.HasPrefix(strings.TrimSpace(raw[i]), "|"); i++ {
		body := strings.Trim(strings.TrimSpace(raw[i]), "|")
		if strings.Contains(body, "-") && strings.Trim(body, "-:| ") == "" {
			headIdx = len(rows) - 1
			for _, part := range strings.Split(body, "|") {
				p := strings.TrimSpace(part)
				switch {
				case strings.HasPrefix(p, ":") && strings.HasSuffix(p, ":"):
					aligns = append(aligns, AlignCenter)
				case strings.HasSuffix(p, ":"):
					aligns = append(aligns, AlignRight)
				default:
					aligns = append(aligns, AlignLeft)
				}
			}
			continue
		}
		var cells [][]Span
		for _, cell := range strings.Split(body, "|") {
			cells = append(cells, Inline(strings.TrimSpace(cell)))
		}
		rows = append(rows, cells)
	}
	t := Table{Aligns: aligns}
	if headIdx >= 0 && headIdx < len(rows) {
		t.Headers, t.HasHeader = rows[headIdx], true
		t.Rows = append(rows[:headIdx], rows[headIdx+1:]...)
	} else {
		t.Rows = rows
	}
	return t, i
}

func parseQuoteOrCallout(raw []string, start int) (Block, int) {
	var lines []string
	i := start
	for ; i < len(raw) && strings.HasPrefix(strings.TrimSpace(raw[i]), ">"); i++ {
		s := strings.TrimPrefix(strings.TrimSpace(raw[i]), ">")
		lines = append(lines, strings.TrimPrefix(s, " "))
	}
	if len(lines) > 0 {
		if m := calloutRe.FindStringSubmatch(strings.TrimSpace(lines[0])); m != nil {
			return Callout{CalloutKind: strings.ToUpper(m[1]), Title: strings.TrimSpace(m[2]), Lines: lines[1:]}, i
		}
	}
	return Blockquote{Lines: lines}, i
}

func leadingIndent(line string) int {
	spaces := 0
	for _, r := range line {
		if r == ' ' {
			spaces++
		} else if r == '\t' {
			spaces += 2
		} else {
			break
		}
	}
	return spaces / 2
}

// CheckLine parses a task-list item (- [ ] / - [x] / * [ ] / * [x]) preserving its 0-based index.
func CheckLine(line string, idx int) (ChecklistItem, bool) {
	trim := strings.TrimSpace(line)
	for _, p := range []struct {
		s    string
		done bool
	}{
		{"- [ ] ", false}, {"- [x] ", true}, {"- [X] ", true},
		{"* [ ] ", false}, {"* [x] ", true}, {"* [X] ", true},
	} {
		if label, ok := strings.CutPrefix(trim, p.s); ok {
			return ChecklistItem{Checked: p.done, LineIdx: idx, Indent: leadingIndent(line), Text: label, Spans: Inline(label)}, true
		}
	}
	return ChecklistItem{}, false
}

func parseListItem(line string) (ListItem, bool) {
	trim := strings.TrimSpace(line)
	for _, pfx := range []string{"- ", "* ", "+ "} {
		if body, ok := strings.CutPrefix(trim, pfx); ok {
			return ListItem{Indent: leadingIndent(line), Text: body, Spans: Inline(body)}, true
		}
	}
	if m := orderedRe.FindStringSubmatch(trim); m != nil {
		num, _ := strconv.Atoi(m[1])
		return ListItem{Ordered: true, Number: num, Indent: leadingIndent(line), Text: m[2], Spans: Inline(m[2])}, true
	}
	return ListItem{}, false
}
