package structdoc

import (
	"fmt"
	"regexp"
	"strings"
)

// Section is a heading of a Markdown text with all up to the next heading of its level or a
// higher one.
type Section struct {
	level int
	title string
	line  int
	head  Span // the marks of the heading, as in ##
	span  Span
}

func (s Section) Level() int    { return s.level }
func (s Section) Title() string { return s.title }
func (s Section) Line() int     { return s.line }
func (s Section) Span() Span    { return s.span }

func (s Section) marks() Span           { return s.head }
func (s Section) until(end int) Section { s.span.End = end; return s }

// Outline is the headings of a Markdown text.
type Outline struct {
	text     string
	sections []Section
}

var (
	heading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*\r?$`)
	fence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	taskBox = regexp.MustCompile(`^(\s*(?:[-*+]|\d+[.)]) \[)([ xX])\]`)
)

// ParseOutline finds the headings, but not those in code blocks.
func ParseOutline(text string) *Outline {
	o := &Outline{text: text}
	at, fenced := 0, ""
	for i, line := range strings.SplitAfter(text, "\n") {
		bare := strings.TrimSuffix(line, "\n")
		if m := fence.FindStringSubmatch(bare); m != nil {
			switch {
			case fenced == "":
				fenced = m[1]
			case m[1][0] == fenced[0] && len(m[1]) >= len(fenced):
				fenced = ""
			}
		} else if m := heading.FindStringSubmatchIndex(bare); m != nil && fenced == "" {
			title := ""
			if m[4] >= 0 {
				title = bare[m[4]:m[5]]
			}
			o.sections = append(o.sections, Section{level: m[3] - m[2], title: title, line: i, head: Span{at + m[2], at + m[3]}, span: Span{at, len(text)}})
		}
		at += len(line)
	}
	for i := range o.sections {
		if end := o.after(i); end < len(o.sections) {
			o.sections[i] = o.sections[i].until(o.sections[end].Span().Start)
		}
	}
	return o
}

// after is the first section that does not belong to section i.
func (o *Outline) after(i int) int {
	for k := i + 1; k < len(o.sections); k++ {
		if o.sections[k].Level() <= o.sections[i].Level() {
			return k
		}
	}
	return len(o.sections)
}

func (o *Outline) Sections() []Section { return o.sections }

// Shift moves a section with all below it to a deeper level, or to a higher one with -1.
func (o *Outline) Shift(i, by int) ([]Splice, error) {
	var out []Splice
	for k := i; k < o.after(i); k++ {
		s := o.sections[k]
		if to := s.Level() + by; to < 1 || to > 6 {
			return nil, fmt.Errorf("headings have the levels 1 to 6")
		}
		out = append(out, Splice{s.marks().Start, s.marks().End, strings.Repeat("#", s.Level()+by)})
	}
	return out, nil
}

// Move changes places with the next section of the same level, or with the one before with -1,
// and says which section it is then.
func (o *Outline) Move(i, step int) ([]Splice, int) {
	first, second := i, o.after(i)
	if step < 0 {
		second = i
		for first = i - 1; first >= 0 && o.sections[first].Level() > o.sections[i].Level(); first-- {
		}
	}
	if first < 0 || second >= len(o.sections) || o.sections[first].Level() != o.sections[second].Level() {
		return nil, i
	}
	a, b := o.sections[first].Span().Of(o.text), o.sections[second].Span().Of(o.text)
	// The empty lines between the two and after them stay where they are.
	textA, textB := strings.TrimRight(a, "\n"), strings.TrimRight(b, "\n")
	text := textB + a[len(textA):] + textA + b[len(textB):]
	at := Span{o.sections[first].Span().Start, o.sections[second].Span().End}
	to := first
	if step > 0 {
		to = first + o.after(second) - second
	}
	return []Splice{{at.Start, at.End, text}}, to
}

// ToggleBox checks the box of a list item such as "- [ ] milk" and takes the check away again.
// It is nil if the line has no box.
func ToggleBox(text string, line int) []Splice {
	at := 0
	for i, l := range strings.SplitAfter(text, "\n") {
		if i == line {
			m := taskBox.FindStringSubmatchIndex(l)
			if m == nil {
				return nil
			}
			mark := "x"
			if l[m[4]] != ' ' {
				mark = " "
			}
			return []Splice{{at + m[4], at + m[5], mark}}
		}
		at += len(l)
	}
	return nil
}
