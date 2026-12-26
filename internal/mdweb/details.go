package mdweb

import (
	"fmt"
	"regexp"
	"strings"
)

// A <details> disclosure, as GitHub renders it: an opening <details> (or
// <details open>) line, a <summary> on that line or the next one, Markdown
// content, and a closing </details> line. Only these two tags are read; any
// other raw HTML stays escaped text.
var (
	detailsOpenRe  = regexp.MustCompile(`^\s{0,3}<details(\s+open)?\s*>(.*)$`)
	detailsCloseRe = regexp.MustCompile(`^\s*</details>\s*$`)
	summaryRe      = regexp.MustCompile(`^\s*<summary>(.*)</summary>\s*$`)
)

// parseDetailsBlock reads a <details> block starting at lines[i]. Its inner
// content is parsed as Markdown, so nested <details> blocks nest. A block
// with no closing line is not a disclosure (ok is false).
func parseDetailsBlock(lines []lineInfo, i int, ctx *parseContext) (BlockNode, int, bool) {
	open := detailsOpenRe.FindStringSubmatch(lines[i].text)
	if open == nil {
		return BlockNode{}, i, false
	}
	end := detailsEnd(lines, i)
	if end < 0 {
		return BlockNode{}, i, false
	}
	block := BlockNode{Type: "details", Open: open[1] != "", Span: rangeSpan(lines[i], lines[end])}
	body := i + 1
	rest := open[2]
	summary := lineInfo{text: rest, start: lines[i].start + len(lines[i].text) - len(rest), end: lines[i].end, lineNo: lines[i].lineNo}
	if strings.TrimSpace(rest) == "" && body < end && summaryRe.MatchString(lines[body].text) {
		summary, body = lines[body], body+1
	}
	if m := summaryRe.FindStringSubmatchIndex(summary.text); m != nil {
		seg := textSegment{summary.text[m[2]:m[3]], summary.start + m[2], summary.lineNo}
		block.Inlines = (&offsetMapper{}).parseInlines([]textSegment{seg}, ctx, inlineOptions{})
	}
	block.Children = parseBlocks(lines[body:end], ctx)
	return block, end + 1, true
}

// detailsEnd finds the line closing the <details> opened at lines[i],
// counting nested blocks; -1 when there is none.
func detailsEnd(lines []lineInfo, i int) int {
	depth := 0
	for j := i; j < len(lines); j++ {
		t := lines[j].text
		if detailsOpenRe.MatchString(t) {
			depth++
		}
		if detailsCloseRe.MatchString(t) {
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func renderDetailsBlock(sb *strings.Builder, b BlockNode, lc LinkContext) {
	open := ""
	if b.Open {
		open = " open"
	}
	fmt.Fprintf(sb, `<details class="md-details"%s data-line="%d"><summary>`, open, b.Span.Line)
	renderInlines(sb, b.Inlines, lc)
	sb.WriteString(`</summary>`)
	renderBlocks(sb, b.Children, lc)
	sb.WriteString(`</details>`)
}
