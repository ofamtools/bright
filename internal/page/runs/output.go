package runs

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/render"
)

type output struct {
	key            string
	at, width, top int
	text, lines    []string
}

func (o output) step() int         { return o.at }
func (o output) all() []string     { return o.text }
func (o output) wrapped() []string { return o.lines }
func (o output) first() int        { return o.top }
func (o output) cursor(rows int) (at, n int) {
	n = max(1, len(o.lines)-rows+1)
	return max(0, min(o.top, n-1)), n
}
func (o *output) show(step int)  { *o = output{at: step} }
func (o *output) scrollTo(i int) { o.top = max(0, i) }
func (o *output) scrollBy(n int) { o.scrollTo(o.top + n) }

func (o *output) read(r run, step int, s page.Snapshot) {
	if step < 0 || step >= len(r.parts()) {
		*o = output{}
		return
	}
	key := fmt.Sprintf("%s %d %d %s", r.id(), step, len(r.part(step).Output), r.part(step).Status)
	if key == o.key {
		return
	}
	top := o.top
	if step != o.at {
		top = 0
	}
	*o = output{key: key, at: step, top: top}
	if text := strings.TrimRight(outputOf(r.record(), r.parts(), step, s), "\n "); text != "" {
		o.text = strings.Split(text, "\n")
	}
}

func clean(text string) string { return releasebook.Clean(text) }

func (o *output) wrap(width, rows, scrolloff int, pastEnd bool) {
	if o.width != width || o.lines == nil {
		o.lines, o.width = nil, width
		for _, line := range o.text {
			o.lines = append(o.lines, breakLine(line, width)...)
		}
	}
	limit := max(0, len(o.lines)-rows)
	if pastEnd {
		limit = list.MaxTopPastEnd(len(o.lines), rows, scrolloff)
	}
	o.top = max(0, min(o.top, limit))
}

func breakLine(line string, width int) []string {
	if render.StringWidth(line) <= width {
		return []string{line}
	}
	var out []string
	cur, w := strings.Builder{}, 0
	for _, r := range line {
		rw := render.StringWidth(string(r))
		if w+rw > width {
			out = append(out, cur.String())
			cur.Reset()
			w = 0
		}
		cur.WriteRune(r)
		w += rw
	}
	return append(out, cur.String())
}

func (o output) tail(n int) (last []string, all int) {
	for i := len(o.text) - 1; i >= 0 && len(last) < n; i-- {
		if strings.TrimSpace(o.text[i]) != "" {
			last = append([]string{o.text[i]}, last...)
		}
	}
	return last, len(o.text)
}
