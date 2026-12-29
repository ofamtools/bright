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
	full, last     int // the first lines that top may be: of the last full screen, and past the end
	text, lines    []string
}

func (o output) step() int         { return o.at }
func (o output) all() []string     { return o.text }
func (o output) wrapped() []string { return o.lines }
func (o output) first() int        { return o.top }
func (o output) cursor() (at, n int) {
	return min(o.top, o.last), o.last + 1
}

// toRow goes to line i. A step goes on past the end; a jump, such as G, stops at a full screen.
func (o *output) toRow(i int) {
	if i > o.top+1 {
		i = min(i, max(o.full, o.top))
	}
	o.scrollTo(i)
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
	o.full = max(0, len(o.lines)-rows)
	o.last = o.full
	if pastEnd {
		o.last = list.MaxTopPastEnd(len(o.lines), rows, scrolloff)
	}
	o.top = max(0, min(o.top, o.last))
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
