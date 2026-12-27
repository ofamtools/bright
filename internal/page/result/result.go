// Package result is the Result page: what an action answered, as a list, a tree or a text,
// under a header that says what was run.
package result

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
	"bright/internal/render"
)

const (
	viewList = "list"
	viewText = "text"
	viewRow  = "row" // one row that is no record, read as a text

	wheelStep = 3
)

// Page keeps the last answer, and where the owner is in it.
type Page struct {
	answer page.Answer
	body   body
	ran    bool

	view     string
	shown    []int // the rows that the search lets through
	rows     list.List
	columns  []column
	choice   choice
	strip    strip
	ask      ask
	past     []visit
	target   string // what an action would run on, in words
	search   *searchbox.Box
	siftedBy string // the filter mode of shown
	scroll   int

	lastW, lastH int
}

// Spec registers the page. No key here is one that acts on a record elsewhere.
func Spec() page.Spec {
	key := func(name, when, command string, n int) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: n == 0, Intent: page.Command{Name: command, N: n}}
	}
	keys := []page.Key{
		key("enter", "acting == true", "act", 0),
		key("tab", "reading == false", "strip", 0),
		key("space", "reading == false", "select", 0),
		key("+", "reading == false", "select-all", 0),
		key("-", "reading == false", "select-none", 0),
		key("enter", "", "open", 0),
		key("esc", "!counting", "back", 0),
		key("N", "", "again", 0),
		key("O", "", "home", 0),
		key("V", "", "values", 0),
		key("J", "", "text", 0),
		key("y", "reading == true", "copy", 0),
		key("G", "reading == true", "end", 0),
	}
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, key(name, "reading == true && !counting", "scroll", step))
	}
	for name, step := range map[string]int{"ctrl+d": 1, "pgdn": 1, "ctrl+u": -1, "pgup": -1} {
		keys = append(keys, key(name, "reading == true", "page", step))
	}
	for name, step := range map[string]int{"l": 1, "right": 1, "h": -1, "left": -1} {
		keys = append(keys, key(name, "acting == true", "strip-step", step))
	}
	return page.Spec{New: func() page.Page { return &Page{view: viewList, search: searchbox.New(), choice: newChoice()} }, Keys: keys, KeysFirst: true}
}

func (p *Page) reading() bool { return p.view != viewList }

func (p *Page) current() (row, bool) {
	if len(p.shown) == 0 {
		return row{}, false
	}
	return p.body.at(p.shown[p.rows.At(len(p.shown))]), true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{
		Badge: page.Badge{Text: "≡ Result", Color: "cyan"},
		Extra: map[string]string{"reading": fmt.Sprint(p.reading()), "acting": fmt.Sprint(p.acting())},
	}
	f.Search, f.ModeFor, f.MarksMatches = p.search.Facts(), "*", true
	if p.body.size() > 0 {
		f.ModeFor = cmp.Or(p.body.kind(), "*")
	}
	if p.reading() {
		return f
	}
	f.NewKind = p.body.kind()
	n := len(p.shown)
	top, bottom := p.rows.ViewRange(n)
	f.Cursor = page.Cursor{At: p.rows.At(n), Size: n, Chrome: 6, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true}
	if r, ok := p.current(); ok && r.isRecord() && !r.isGone() {
		f.Focused, f.HasFocused = r.record(), true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Answered:
		if a := in.Answer; !a.Stay || p.ask.waitsFor(a.Action) {
			out = p.take(a, s)
		}
	case page.Asking:
		p.ask.start(in)
		if !in.Answer.Shown {
			out = []page.Effect{page.GoTo{Page: domain.ResultPage}}
		}
	case page.Outcome:
		p.choice.took(in)
		p.columns = p.fitColumns(s)
	case page.Settle:
		if p.siftedBy != searchbox.Mode(s, p.body.kind()).ID {
			p.sift(s) // the mode was changed in a dialog over this page
		}
		wider := p.lastW != in.W
		p.lastW, p.lastH = in.W, in.H
		p.strip.resize(in.W - 2*margin)
		p.rows.SetScrolloff(in.Scrolloff)
		if wider {
			p.columns = p.fitColumns(s)
		}
		out = p.endAsk(s)
	case page.Search:
		if p.search.Do(in) {
			p.rows.Reset()
		}
		p.sift(s)
		p.findText(s)
	case page.Select:
		p.rows.Select(in.Index, len(p.shown))
	case page.Show:
		p.goTo(in.Record.Ref())
	case page.Reveal:
		p.goTo(in.Record.Ref())
	case page.Click:
		if in.Kind == "row" {
			p.rows.Select(in.Index, len(p.shown))
			if in.Double {
				out = p.open()
			}
			p.strip.setFocus(false)
		} else if in.Kind == "act" {
			p.strip.goTo(in.Index)
			out = p.act(p.strip.current())
		}
	case page.Wheel:
		if p.reading() {
			p.scroll += in.Delta * wheelStep
		} else {
			p.rows.Move(in.Delta, len(p.shown))
		}
	case page.Command:
		out = p.command(in, s)
	}
	p.settle(s)
	return out
}

// take shows an answer: one record on its own page, nothing as a message, and the rest here.
func (p *Page) take(a page.Answer, s page.Snapshot) []page.Effect {
	b := newBody(a, s)
	if a.Stay {
		b = b.kept(a, s)
	}
	switch {
	case !b.single().IsZero():
		p.ask.end()
		return []page.Effect{page.Open{Ref: b.single()}}
	case b.isEmpty():
		return []page.Effect{page.Status{Text: nothing(a)}}
	}
	same := p.ran && p.answer.Action == a.Action && fmt.Sprint(p.answer.Values) == fmt.Sprint(a.Values)
	was, _ := p.current()
	switch {
	case !a.Shown || p.ask.visits():
		p.past = nil
	case p.ran && !same:
		p.past = append(p.past, visit{answer: p.answer, at: was.ref()})
	}
	p.ask.end()
	p.answer, p.body, p.ran = a, b, true
	p.view, p.scroll = viewList, 0
	if b.size() == 0 {
		p.view = viewText
	}
	if !same {
		p.rows.Reset()
		p.search.Do(page.Search{Op: "clear"})
		p.choice = newChoice()
		p.strip.reset()
	}
	p.sift(s)
	if same && was.isRecord() {
		p.goTo(was.ref())
	}
	if a.Shown {
		return nil
	}
	return []page.Effect{page.GoTo{Page: domain.ResultPage}}
}

// nothing says that an action found nothing, with what else its message says.
func nothing(a page.Answer) string {
	text := a.Title + ": there are none"
	switch count, rest, more := strings.Cut(a.Message, " · "); {
	case a.Message == "":
	case !strings.HasPrefix(count, "0 "):
		text = a.Message
	case more:
		text += " · " + rest
	}
	return text
}

// sift keeps the rows that the search finds.
func (p *Page) sift(s page.Snapshot) {
	p.shown = p.shown[:0]
	match := p.search.Matcher(s, p.body.kind())
	p.siftedBy = match.Spec().ID
	for i, r := range p.body.all() {
		if match.IsEmpty() || r.found(match) {
			p.shown = append(p.shown, i)
		}
	}
	p.columns = p.fitColumns(s)
}

// findText goes to the first line of a text that has the search in it. Rows take the search
// themselves.
func (p *Page) findText(s page.Snapshot) {
	if p.body.size() > 0 {
		p.view = viewList
		return
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "").Narrowing(), p.search.Text())
	for i, line := range p.textLines(p.layout().w, render.DefaultPalette()) {
		if _, ok := match.MatchText(line.Text); ok && !match.IsEmpty() {
			p.scroll = i
			return
		}
	}
}

func (p *Page) goTo(ref domain.Ref) {
	for i, at := range p.shown {
		if p.body.at(at).ref() == ref {
			p.rows.Select(i, len(p.shown))
			return
		}
	}
}

func (p *Page) open() []page.Effect {
	r, ok := p.current()
	switch {
	case !ok || p.reading():
		return nil
	case r.isRecord() && r.isGone():
		return []page.Effect{page.Status{Text: r.name(), IsErr: true}}
	case r.isRecord():
		return []page.Effect{page.Follow{Record: r.record()}}
	}
	p.view, p.scroll = viewRow, 0
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.open()
	case "select", "select-all", "select-none":
		return p.pick(in.Name)
	case "strip":
		p.strip.setFocus(!p.strip.hasFocus() && p.stripShown())
	case "strip-step":
		p.strip.step(in.N)
	case "act":
		if in.Arg != "" {
			return p.act(in.Arg)
		}
		return p.act(p.strip.current())
	case "back":
		switch {
		case p.choice.running() && !p.choice.stopping():
			return []page.Effect{page.StopEach{}}
		case p.acting():
			p.strip.setFocus(false)
		case p.reading() && p.body.size() > 0:
			p.view = viewList
		case p.choice.size() > 0:
			p.choice.clear()
		case p.search.Text() != "":
			p.search.Do(page.Search{Op: "clear"})
			p.sift(s)
		case len(p.past) > 0:
			p.earlier(s)
		default:
			return []page.Effect{page.Back{}}
		}
	case "again":
		if p.answer.Stay {
			return p.again()
		}
		if p.ran && p.answer.Action != "" {
			return []page.Effect{page.Run{Action: p.answer.Action, Args: p.answer.Args}}
		}
	case "home":
		if id, _ := p.home(s); id != "" {
			return []page.Effect{page.GoTo{Page: id}}
		}
		return []page.Effect{page.Status{Text: "No page of Bright lists these"}}
	case "values":
		return p.again()
	case "text":
		if p.body.size() > 0 {
			if p.scroll = 0; p.view == viewText {
				p.view = viewList
			} else {
				p.view = viewText
			}
		}
	case "copy":
		return []page.Effect{page.Copy{Text: p.words(), What: p.answer.Title}}
	case "scroll":
		p.scroll += in.N
	case "page":
		p.scroll += in.N * max(1, p.layout().rows/2)
	case "end":
		p.scroll = 1 << 30
	}
	return nil
}

// home is the page where the nouns of this list are worked on.
func (p *Page) home(s page.Snapshot) (id, name string) {
	kind := p.body.kind()
	if homes, ok := s.(page.NounHomes); ok && kind != "" {
		return homes.HomePage(kind)
	}
	return "", ""
}

// words is the text that is shown, as it can be copied.
func (p *Page) words() string {
	if p.view == viewRow {
		if r, ok := p.current(); ok {
			return r.words()
		}
	}
	return p.body.words()
}

// settle brings the cursor and the scroll position back into range, and reads the rows on
// the screen again when records have changed.
func (p *Page) settle(s page.Snapshot) {
	p.offer(s)
	lay := p.layout()
	if !lay.ok {
		return
	}
	if p.reading() {
		p.scroll = max(0, min(p.scroll, len(p.textLines(lay.w, render.DefaultPalette()))-lay.rows))
		return
	}
	p.rows.Settle(len(p.shown), lay.rows)
	p.refresh(s, lay.rows)
}

// refresh reads the rows on the screen again when records have changed since.
func (p *Page) refresh(s page.Snapshot, visible int) {
	for i := p.rows.Top(); i < min(p.rows.Top()+visible, len(p.shown)); i++ {
		p.body.refresh(p.shown[i], s)
	}
}

// visit is an answer that another one replaced, and the row that was open.
type visit struct {
	answer page.Answer
	at     domain.Ref
}

// earlier goes back to the answer before this one.
func (p *Page) earlier(s page.Snapshot) {
	last := p.past[len(p.past)-1]
	rest := p.past[:len(p.past)-1]
	p.past = nil
	p.take(last.answer, s)
	p.past = rest
	p.goTo(last.at)
}
