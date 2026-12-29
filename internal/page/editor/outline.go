package editor

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/o-edit/modal"
	"ofam.dev/o-edit/structdoc"
)

// headLens shows the sections of a Markdown file.
type headLens struct {
	file  *file
	rows  list.List
	shown []int // the sections that match the search
	goal  int   // the section that the cursor goes to when the rows are known, from 1
}

func (t *headLens) view() view { return viewOutline }

func (t *headLens) sections() []structdoc.Section {
	if t.file.outlineNow() == nil {
		return nil
	}
	return t.file.outlineNow().Sections()
}

func (t *headLens) open(at int) string {
	t.settle(domain.FilterMatcher{})
	for i, s := range t.sections() {
		if s.Span().Start <= at {
			t.choose(i)
		}
	}
	return ""
}

func (t *headLens) place() int {
	if i := t.section(); i >= 0 {
		return t.sections()[i].Span().Start
	}
	return 0
}

func (t *headLens) settle(matcher domain.FilterMatcher) {
	t.shown = nil
	for i, s := range t.sections() {
		if matcher.IsEmpty() {
			t.shown = append(t.shown, i)
		} else if _, ok := matcher.MatchText(s.Title()); ok {
			t.shown = append(t.shown, i)
		}
	}
	if i := slices.Index(t.shown, t.goal-1); i >= 0 {
		t.choose(i)
	}
	t.goal = 0
}

func (t *headLens) size(_, h, scrolloff int, pastEnd bool) {
	t.rows.SetScrollPastEnd(pastEnd)
	t.rows.SettleWithScrolloff(len(t.shown), h, scrolloff)
}
func (t *headLens) choose(row int) { t.rows.Select(row, len(t.shown)) }
func (t *headLens) wheel(delta int) {
	t.rows.ScrollPast(delta, len(t.shown))
	t.choose(t.rows.At(len(t.shown)) + delta)
}
func (t *headLens) click(in page.Click)                 { t.choose(in.Index) }
func (t *headLens) column(int)                          {}
func (t *headLens) answer(string, string) []page.Effect { return nil }

func (t *headLens) facts(out *page.Facts) {
	top, bottom := t.rows.ViewRange(len(t.shown))
	out.Cursor = cursorOf(t.rows.At(len(t.shown)), len(t.shown), top, bottom, chrome)
}

// section is the index of the focused section, or -1.
func (t *headLens) section() int {
	if len(t.shown) == 0 {
		return -1
	}
	return t.shown[t.rows.At(len(t.shown))]
}

func (t *headLens) command(c page.Command) []page.Effect {
	i := t.section()
	if i < 0 {
		return problem("There is no heading here. A line that starts with # is one")
	}
	section := t.sections()[i]
	n := max(1, c.N)
	switch c.Name {
	case "open", "edit":
		t.file.toText(modal.Pos{Line: section.Line()})
		return nil
	case "deeper", "higher":
		if c.Name == "higher" {
			n = -n
		}
		return t.file.apply(t.file.outlineNow().Shift(i, n))
	case "up", "down":
		step := 1
		if c.Name == "up" {
			step = -1
		}
		var splices []structdoc.Splice
		if splices, i = t.file.outlineNow().Move(i, step); splices == nil {
			return problem("There is no section of that level on that side")
		}
		t.file.change(splices)
		t.goal = i + 1
	case "copy":
		return []page.Effect{page.Copy{Text: section.Span().Of(t.file.text()), What: "the section " + section.Title()}}
	case "copy_path":
		return []page.Effect{page.Copy{Text: section.Title(), What: "the heading"}}
	}
	return nil
}
