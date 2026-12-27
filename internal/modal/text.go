package modal

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Pos is a place in the text: a line and a character in it, both from 0.
type Pos struct{ Line, Col int }

// Before is whether p comes before q in the text.
func (p Pos) Before(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

// Edit replaces the bytes from Start up to End of the whole text.
type Edit struct {
	Start, End int
	Text       string
}

const maxUndo = 1000

// change is one replacement of whole lines. Lines are never written in place, so old and new
// versions share those that stayed the same.
type change struct {
	at            int
	before, after [][]rune
}

// step is what one undo takes back.
type step struct {
	changes   []change
	cursorWas Pos
	from, to  int // revisions
}

func (s *step) add(c change) { s.changes = append(s.changes, c) }

func (s *step) close(revision int) (used bool) {
	s.to = revision
	return len(s.changes) > 0
}

// back takes the changes back in the text, and says where the cursor was and which revision it
// is then. forth does them again.
func (s *step) back(d *document) (Pos, int) {
	for _, c := range slices.Backward(s.changes) {
		d.swap(c.at, len(c.after), c.before)
	}
	return s.cursorWas, s.from
}

func (s *step) forth(d *document) (Pos, int) {
	for _, c := range s.changes {
		d.swap(c.at, len(c.before), c.after)
	}
	return s.cursorWas, s.to
}

// document is the text and its history.
type document struct {
	lines        [][]rune
	final        bool // a line end after the last line, which is no line of its own
	past, future []step
	open         *step
	revision     int // names the content: undo brings back the old number
	lastRevision int

	text      string // of textAt
	textAt    int
	starts    []int // byte offset of each line in text
	textKnown bool
}

func newDocument(text string) *document {
	body, final := strings.CutSuffix(text, "\n")
	return &document{lines: splitLines(body), final: final || text == ""}
}

func splitLines(text string) [][]rune {
	parts := strings.Split(text, "\n")
	out := make([][]rune, len(parts))
	for i, part := range parts {
		out[i] = []rune(part)
	}
	return out
}

func (d *document) count() int { return len(d.lines) }

func (d *document) line(i int) []rune {
	if i < 0 || i >= len(d.lines) {
		return nil
	}
	return d.lines[i]
}

func (d *document) size(i int) int { return len(d.line(i)) }

func (d *document) at(p Pos) rune {
	line := d.line(p.Line)
	if p.Col < 0 || p.Col >= len(line) {
		return 0
	}
	return line[p.Col]
}

func (d *document) rev() int { return d.revision }

// clamp is the nearest place that exists. The end of a line, after its last character, does.
func (d *document) clamp(p Pos) Pos {
	p.Line = max(0, min(p.Line, len(d.lines)-1))
	p.Col = max(0, min(p.Col, len(d.lines[p.Line])))
	return p
}

func (d *document) end() Pos {
	last := len(d.lines) - 1
	return Pos{last, len(d.lines[last])}
}

func (d *document) index() {
	if d.textKnown && d.textAt == d.revision {
		return
	}
	var b strings.Builder
	d.starts = make([]int, len(d.lines))
	for i, line := range d.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		d.starts[i] = b.Len()
		for _, r := range line {
			b.WriteRune(r)
		}
	}
	if d.final && (len(d.lines) > 1 || len(d.lines[0]) > 0) {
		b.WriteByte('\n')
	}
	d.text, d.textAt, d.textKnown = b.String(), d.revision, true
}

func (d *document) string() string {
	d.index()
	return d.text
}

func (d *document) offset(p Pos) int {
	d.index()
	p = d.clamp(p)
	at := d.starts[p.Line]
	for _, r := range d.lines[p.Line][:p.Col] {
		at += utf8.RuneLen(r)
	}
	return at
}

func (d *document) pos(offset int) Pos {
	d.index()
	offset = max(0, min(offset, len(d.text)))
	line, exact := slices.BinarySearch(d.starts, offset)
	if !exact {
		line--
	}
	return d.clamp(Pos{line, utf8.RuneCountInString(d.text[d.starts[line]:offset])})
}

// fit makes an edit at the very end mean the same without the final line end: a new last line
// goes below the last one, and a last line that is taken away goes with the line end before it.
func (d *document) fit(e Edit) Edit {
	d.index()
	body := len(d.text)
	if d.final && body > 0 {
		body--
	}
	switch {
	case e.Start > body && e.Text != "":
		return Edit{Start: body, End: body, Text: "\n" + strings.TrimSuffix(e.Text, "\n")}
	case e.End > body && strings.HasSuffix(e.Text, "\n"):
		e.Text = strings.TrimSuffix(e.Text, "\n")
	case e.End > body && e.Text == "" && e.Start > 0 && e.Start <= len(d.text) && d.text[e.Start-1] == '\n':
		e.Start--
	}
	e.Start, e.End = min(e.Start, body), min(e.End, body)
	return e
}

// slice is the text from a up to b.
func (d *document) slice(a, b Pos) string {
	a, b = d.clamp(a), d.clamp(b)
	if !a.Before(b) {
		return ""
	}
	if a.Line == b.Line {
		return string(d.lines[a.Line][a.Col:b.Col])
	}
	var out strings.Builder
	out.WriteString(string(d.lines[a.Line][a.Col:]))
	for i := a.Line + 1; i < b.Line; i++ {
		out.WriteByte('\n')
		out.WriteString(string(d.lines[i]))
	}
	out.WriteByte('\n')
	out.WriteString(string(d.lines[b.Line][:b.Col]))
	return out.String()
}

// begin opens an undo step, so that all that follows is taken back at once. It is false when
// one is open already.
func (d *document) begin(cursor Pos) bool {
	if d.open != nil {
		return false
	}
	d.open = &step{cursorWas: cursor, from: d.revision}
	return true
}

func (d *document) commit(cursor Pos) {
	s := d.open
	d.open = nil
	if s == nil || !s.close(d.revision) {
		return
	}
	d.past = append(d.past, *s)
	if len(d.past) > maxUndo {
		d.past = slices.Clone(d.past[len(d.past)-maxUndo:])
	}
	d.future = nil
}

// replace puts text in place of what is between a and b, and returns where the new text ends.
func (d *document) replace(a, b Pos, text string) Pos {
	a, b = d.clamp(a), d.clamp(b)
	if b.Before(a) {
		a, b = b, a
	}
	if a == b && text == "" {
		return a
	}
	alone := d.begin(a)
	fresh := splitLines(text)
	head, tail := d.lines[a.Line][:a.Col], d.lines[b.Line][b.Col:]
	last := len(fresh) - 1
	end := Pos{a.Line + last, len(fresh[last])}
	if last == 0 {
		end.Col += a.Col
	}
	fresh[0] = slices.Concat(head, fresh[0])
	fresh[last] = slices.Concat(fresh[last], tail)
	d.put(change{at: a.Line, before: slices.Clone(d.lines[a.Line : b.Line+1]), after: fresh})
	if alone {
		d.commit(end)
	}
	return end
}

func (d *document) put(c change) {
	d.open.add(c)
	d.lastRevision++
	d.revision = d.lastRevision
	d.swap(c.at, len(c.before), c.after)
}

func (d *document) swap(at, n int, with [][]rune) {
	if n == len(with) {
		copy(d.lines[at:], with)
		return
	}
	d.lines = slices.Concat(d.lines[:at], with, d.lines[at+n:])
}

func (d *document) undo() (Pos, bool) {
	if len(d.past) == 0 {
		return Pos{}, false
	}
	s := d.past[len(d.past)-1]
	d.past = d.past[:len(d.past)-1]
	d.future = append(d.future, s)
	var cursor Pos
	cursor, d.revision = s.back(d)
	return cursor, true
}

func (d *document) redo() (Pos, bool) {
	if len(d.future) == 0 {
		return Pos{}, false
	}
	s := d.future[len(d.future)-1]
	d.future = d.future[:len(d.future)-1]
	d.past = append(d.past, s)
	var cursor Pos
	cursor, d.revision = s.forth(d)
	return cursor, true
}
