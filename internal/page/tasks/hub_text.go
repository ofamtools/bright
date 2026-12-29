package tasks

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// hubSpan is a piece of a line in one colour.
type hubSpan struct {
	text string
	col  vt.Color
	attr vt.Attr
}

func spansWidth(spans []hubSpan) int {
	w := 0
	for _, sp := range spans {
		w += runewidth.StringWidth(sp.text)
	}
	return w
}

// flowChips puts chips next to each other, two spaces apart, and starts a new line when one
// does not fit.
func flowChips(chips [][]hubSpan, w int) [][]hubSpan {
	var lines [][]hubSpan
	used := 0
	for _, chip := range chips {
		need := spansWidth(chip)
		if len(lines) == 0 || used+2+need > w {
			lines, used = append(lines, nil), 0
		}
		last := len(lines) - 1
		if used > 0 {
			lines[last] = append(lines[last], hubSpan{text: "  "})
			used += 2
		}
		lines[last] = append(lines[last], chip...)
		used += need
	}
	return lines
}

// wrapText breaks text into lines of at most w cells, without blank lines at either end.
func wrapText(text string, w int) []string {
	var out []string
	for _, para := range strings.Split(strings.Trim(text, "\r\n\t "), "\n") {
		lines, _, _ := render.WrapCells(strings.TrimRight(para, "\r\t "), 0, max(1, w))
		for i, ln := range lines {
			if i > 0 {
				ln = strings.TrimLeft(ln, " ")
			}
			out = append(out, ln)
		}
	}
	return out
}

// previewText is the first n lines that say something, and ends in … if there is more.
func previewText(text string, w, n int) []string {
	text = strings.TrimSpace(text)
	more := false
	// Wrapping a long answer for a few lines of it would cost too much on every frame.
	if room := 4 * w * (n + 1); len(text) > room {
		text, more = strings.ToValidUTF8(text[:room], ""), true
	}
	var lines []string
	for _, ln := range wrapText(text, w) {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) > n {
		lines, more = lines[:n], true
	}
	if more && len(lines) > 0 {
		last := strings.TrimRight(lines[len(lines)-1], " ")
		if runewidth.StringWidth(last)+2 > w {
			last = runewidth.Truncate(last, max(1, w-2), "")
			if at := strings.LastIndexByte(last, ' '); at > len(last)/2 {
				last = last[:at]
			}
			last = strings.TrimRight(last, " ")
		}
		lines[len(lines)-1] = last + " …"
	}
	return lines
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimRight(line, "\r\t ")
}

// hubDetailLine is one wrapped line of a task's right-column header/detail block.
type hubDetailLine struct {
	text   string
	isBody bool
	isNote bool
	rich   view.RichLine // how a line of the body looks
}

// bodyDetailLines lays out the text of a task below its heading.
func bodyDetailLines(s page.Snapshot, pills refpill.Set, text string, w int) []hubDetailLine {
	var out []hubDetailLine
	for _, ln := range view.Rich(s, pills, text, w) {
		out = append(out, hubDetailLine{text: ln.Text(), isBody: true, rich: ln})
	}
	return out
}

// wrapFirstThenRest wraps the first line at firstW (leaving room for right-aligned status
// and priority pills on line 0) and all subsequent lines at restW.
func wrapFirstThenRest(text string, firstW, restW int) []string {
	firstW = max(1, firstW)
	restW = max(1, restW)
	firstPara, restParas, hasNL := strings.Cut(text, "\n")
	l0, _, _ := render.WrapCells(strings.TrimRight(firstPara, "\r"), 0, firstW)
	out := []string{strings.TrimRight(l0[0], " ")}
	if len(l0) > 1 {
		rem := strings.TrimLeft(strings.Join(l0[1:], ""), " ")
		if rem != "" {
			more, _, _ := render.WrapCells(rem, 0, restW)
			for _, ln := range more {
				out = append(out, strings.TrimRight(ln, " "))
			}
		}
	}
	if hasNL {
		restLines, _, _ := render.WrapCells(restParas, 0, restW)
		for _, ln := range restLines {
			out = append(out, strings.TrimRight(ln, " "))
		}
	}
	return refpill.Carry(out)
}

// hubDetailLines builds the full, unwrapped-into-lines Title + Body display for the right
// column of the Tasks page. When a task has a distinct custom title and body, both are
// rendered in full; when title is an auto-compacted prefix of body, the full body is shown
// without duplicating the abbreviated title.
//
// References in the text become pills.
func hubDetailLines(s page.Snapshot, t domain.Record, pills refpill.Set, firstW, bodyW int) []hubDetailLine {
	rawTitle := pills.Show(strings.TrimSpace(t.StringProp("title")))
	rawBody := strings.TrimSpace(t.StringProp("body"))
	firstW = max(1, firstW)
	bodyW = max(1, bodyW)

	if rawBody == "" {
		text := cmp.Or(rawTitle, "(empty task)")
		wrapped := wrapFirstThenRest(text, firstW, bodyW)
		out := make([]hubDetailLine, len(wrapped))
		for i, ln := range wrapped {
			out[i] = hubDetailLine{text: ln}
		}
		return out
	}

	if hasDistinctTitle(t) {
		titleLines := wrapFirstThenRest(rawTitle, firstW, bodyW)
		out := make([]hubDetailLine, 0, len(titleLines))
		for _, ln := range titleLines {
			out = append(out, hubDetailLine{text: ln, isBody: false})
		}
		return append(out, bodyDetailLines(s, pills, rawBody, bodyW)...)
	}

	// Single unified body (title is absent or an abbreviated prefix of body): render first
	// paragraph bold as the heading and any subsequent paragraphs as body lines.
	firstPara, restParas, hasNL := strings.Cut(rawBody, "\n")
	headLines := wrapFirstThenRest(pills.Show(firstPara), firstW, bodyW)
	out := make([]hubDetailLine, 0, len(headLines))
	for _, ln := range headLines {
		out = append(out, hubDetailLine{text: ln, isBody: false})
	}
	if hasNL && strings.TrimSpace(restParas) != "" {
		out = append(out, bodyDetailLines(s, pills, restParas, bodyW)...)
	}
	return out
}

// hubDetailLinesWithNotes appends the notes of the task, unless ui.tasks_hub_notes is off, as
// callout lines right below its title and body in the right-hand Task Hub overview.
func hubDetailLinesWithNotes(s page.Snapshot, t domain.Record, pills refpill.Set, firstW, bodyW int) []hubDetailLine {
	out := hubDetailLines(s, t, pills, firstW, bodyW)
	notes := strings.TrimSpace(t.StringProp("notes"))
	if notes == "" || !tasksHubNotesEnabled(s) {
		return out
	}
	for _, ln := range bodyDetailLines(s, pills, notes, max(1, bodyW-2)) {
		ln.isNote = true
		out = append(out, ln)
	}
	return out
}
