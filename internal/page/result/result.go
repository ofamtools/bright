// Package result is the Result page: what an action answered, as a list, a tree or a text,
// under a header that says what was run. How it looks is in view.json.
package result

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	tuival "ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	viewList, viewText, viewRow             = "list", "text", "row"
	wheelStep, margin, columnGap, columnMax = 3, 2, 2, 24
	titleMin, markWidth, resultMax, sampled = 24, 2, 28, 200
	ageColumn, partCol, nounCol             = "\x00age", "\x00part", "\x00noun"
)

// column is one property or field beside the title.
type column struct {
	name, label string
	w           int
}

// Page keeps the last answer, and where the owner is in it.
type Page struct {
	host, stripHost *declarative.Host
	answer          page.Answer
	body            body
	ran             bool

	view     string
	shown    []int // the rows that the search lets through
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

// Spec registers the page. Keys that a focused noun or a chord prefix also claims stay here; the
// others are in minor.page.result.
func Spec() page.Spec {
	var keys []page.Key
	for _, k := range [][3]string{
		{"space", "reading == false", "select"},
		{"N", "", "again"}, {"O", "", "home"}, {"J", "", "text"},
		{"y", "reading == true", "copy"},
	} {
		keys = append(keys, page.Key{Name: k[0], Mode: "normal", When: k[1], EndsCount: true, Intent: page.Command{Name: k[2]}})
	}
	return page.Spec{New: func() page.Page { return newPage() }, Keys: keys}
}

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("result view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{view: viewList, search: searchbox.New(), choice: newChoice()}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: 6, Margin: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"text": p.paintText, "rowTitle": p.paintRowTitle,
			"strip": func(at declarative.Place) {
				p.stripHost.Draw(page.Canvas{Screen: at.Canvas.Screen, Area: at.Rect, Palette: at.Canvas.Palette, Live: at.Canvas.Live}, at.Snapshot)
			},
		},
	})
	p.stripHost = declarative.New(declarative.Spec{View: parts["strip"], Arrange: presenter.NewList, Read: p.readStrip, Do: noop})
	return p
}

func (p *Page) reading() bool { return p.view != viewList }

func (p *Page) current() (row, bool) {
	if i, ok := p.host.Current(); ok && i < len(p.shown) {
		return p.body.at(p.shown[i]), true
	}
	return row{}, false
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "≡ Result", Color: "cyan"}
	reading, acting := fmt.Sprint(p.reading()), fmt.Sprint(p.acting())
	f.Extra = map[string]string{"reading": reading, "acting": acting, "nestedNav": "true"}
	f.Guards = map[string]string{"resultActive": "true", "resultReading": reading, "resultActing": acting}
	f.Search, f.ModeFor, f.MarksMatches = p.search.Facts(), "*", true
	if p.body.size() > 0 {
		f.ModeFor = cmp.Or(p.body.kind(), "*")
	}
	if p.reading() {
		f.Cursor, f.Focused, f.HasFocused = page.Cursor{}, domain.Record{}, false
		f.About = p.aboutReader(s)
		return f
	}
	f.NewKind = p.body.kind()
	if i, ok := p.host.Current(); ok && i < len(p.shown) {
		p.body.refresh(p.shown[i], s)
		if r := p.body.at(p.shown[i]); !r.isGone() {
			if r.isRecord() {
				f.Focused, f.HasFocused = r.record(), true
			} else if rec, ok := r.inspectRecord(p.shown[i], p.body.kind()); ok {
				f.Focused, f.HasFocused = rec, true
			} else {
				f.Focused, f.HasFocused = domain.Record{}, false
				f.About = p.aboutRow(r, s)
			}
		} else {
			f.Focused, f.HasFocused = domain.Record{}, false
			f.About = p.aboutRow(r, s)
		}
	} else {
		f.Focused, f.HasFocused = domain.Record{}, false
		f.About = p.aboutEmpty(s)
	}
	return f
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.strip.resize(c.Area.W - 2*margin)
	p.host.Draw(c, s)
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	out := p.host.Do(in, s)
	p.settle(s)
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Answered:
		if a := in.Answer; !a.Stay || p.ask.waitsFor(a.Action) {
			return p.take(a, s), true
		}
		return nil, true
	case page.Asking:
		p.ask.start(in)
		if !in.Answer.Shown {
			return []page.Effect{page.GoTo{Page: domain.ResultPage}}, true
		}
		return nil, true
	case page.Outcome:
		p.choice.took(in)
		p.columns = p.fitColumns(s)
		return nil, true
	case page.Settle:
		if p.siftedBy != searchbox.Mode(s, p.body.kind()).ID {
			p.sift(s)
		}
		wider := p.lastW != in.W
		p.lastW, p.lastH = in.W, in.H
		p.strip.resize(in.W - 2*margin)
		if wider {
			p.columns = p.fitColumns(s)
		}
		return p.endAsk(s), false
	case page.Search:
		if p.search.Do(in) {
			p.host.Reset()
		}
		p.sift(s)
		p.findText(s)
		return nil, true
	case page.Show:
		p.goTo(in.Record.Ref())
		return nil, true
	case page.Reveal:
		p.goTo(in.Record.Ref())
		return nil, true
	case page.Click:
		if in.Kind == "row" {
			p.strip.setFocus(false)
			return nil, false
		}
		if in.Kind == "act" {
			if idx, err := strconv.Atoi(in.ID); err == nil {
				p.strip.goTo(idx)
			} else {
				p.strip.goTo(in.Index)
			}
			return p.act(p.strip.current()), true
		}
		return nil, true
	case page.Wheel:
		if p.reading() {
			p.scroll += in.Delta * wheelStep
			return nil, true
		}
		return nil, false
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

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
	p.answer, p.body, p.ran, p.view, p.scroll = a, b, true, viewList, 0
	if b.size() == 0 {
		p.view = viewText
	}
	if !same {
		p.host.Reset()
		p.search.Do(page.Search{Op: "clear"})
		p.choice = newChoice()
		p.strip.reset()
	}
	p.sift(s)
	p.host.Refresh(s)
	if same && was.isRecord() {
		p.goTo(was.ref())
	}
	if a.Shown {
		return nil
	}
	return []page.Effect{page.GoTo{Page: domain.ResultPage}}
}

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

func (p *Page) findText(s page.Snapshot) {
	if p.body.size() > 0 {
		p.view = viewList
		return
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "").Narrowing(), p.search.Text())
	for i, line := range p.textLines(max(1, p.lastW-2*margin), render.DefaultPalette(), s) {
		if _, ok := match.MatchText(line.Text); ok && !match.IsEmpty() {
			p.scroll = i
			return
		}
	}
}

func (p *Page) goTo(ref domain.Ref) {
	for _, at := range p.shown {
		if p.body.at(at).ref() == ref {
			p.host.Focus(strconv.Itoa(at))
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
		return []page.Effect{page.Open{Ref: r.ref()}}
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
		return p.act(cmp.Or(in.Arg, p.strip.current()))
	case "back", "esc":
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
		return []page.Effect{page.Status{Text: "No page of Mabuchii lists these"}}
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
		p.scroll += in.N * max(1, p.textRows()/2)
	case "end":
		p.scroll = 1 << 30
	}
	return nil
}

func (p *Page) home(s page.Snapshot) (id, name string) {
	if homes, ok := s.(page.NounHomes); ok && p.body.kind() != "" {
		return homes.HomePage(p.body.kind())
	}
	return "", ""
}

func (p *Page) words() string {
	if p.view == viewRow {
		if r, ok := p.current(); ok {
			return r.words()
		}
	}
	return p.body.words()
}

func (p *Page) settle(s page.Snapshot) {
	p.offer(s)
	if p.lastW >= 30 && p.lastH >= 10 && p.reading() {
		p.scroll = max(0, min(p.scroll, len(p.textLines(p.lastW-2*margin, render.DefaultPalette(), s))-p.textRows()))
	}
}

type visit struct {
	answer page.Answer
	at     domain.Ref
}

func (p *Page) earlier(s page.Snapshot) {
	last, rest := p.past[len(p.past)-1], p.past[:len(p.past)-1]
	p.past = nil
	p.take(last.answer, s)
	p.past = rest
	p.goTo(last.at)
}

func (p *Page) header(w int) []string {
	about := p.answer
	if p.ask.alone() {
		about = p.ask.about()
	}
	out := render.Wrap(view.Unmarked(about.About), max(1, w))
	if len(out) > 2 {
		out = []string{out[0], runewidth.Truncate(out[1], max(1, w-1), "") + "…"}
	}
	if p.ask.alone() {
		return out
	}
	join := func(values []page.Value) string {
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = v.Label + ": " + v.Text
		}
		return strings.Join(parts, " · ")
	}
	if len(p.answer.Values) > 0 {
		out = append(out, "With "+join(p.answer.Values))
	}
	if p.body.size() > 0 && len(p.body.beside()) > 0 {
		out = append(out, join(p.body.beside()))
	}
	return out
}

func (p *Page) textRows() int {
	w, h := p.lastW-2*margin, p.lastH
	if w <= 0 || h < 10 {
		return 1
	}
	top := 3 + len(p.header(w))
	if p.ask.isOpen() {
		return max(1, (h-1-p.formHeight(h))-top)
	}
	return max(1, h-2-top)
}

func (p *Page) textLines(w int, pal render.Palette, s page.Snapshot) []view.MarkdownLine {
	if p.view == viewText && p.body.isPlain() {
		var out []view.MarkdownLine
		for _, line := range strings.Split(strings.TrimRight(p.body.words(), "\n"), "\n") {
			for _, part := range strings.Split(runewidth.Wrap(strings.ReplaceAll(line, "\t", "    "), max(1, w)), "\n") {
				out = append(out, view.MarkdownLine{Text: part, FG: pal.Text})
			}
		}
		return out
	}
	text := p.words()
	if p.view == viewText {
		for _, more := range append([]string{p.answer.Message}, p.answer.Warnings...) {
			if more != "" {
				text = more + "\n\n" + text
			}
		}
	}
	return view.Markdown(text, max(1, w), pal, pal.Text, view.ReadingStyle(s, false))
}

func rank(c column) int {
	switch {
	case strings.HasSuffix(strings.ToLower(c.name), "status"):
		return 0
	case c.name == "id":
		return 2
	}
	return 1
}

func (p *Page) fitColumns(s page.Snapshot) []column {
	room := p.lastW - 2*margin - titleMin - 6 - markWidth
	if p.lastW == 0 {
		room = 100
	}
	if p.choice.ran() {
		room -= p.resultWidth() + columnGap
	}
	var out []column
	for _, c := range p.body.columns(s) {
		for _, at := range p.shown[:min(sampled, len(p.shown))] {
			c.w = max(c.w, runewidth.StringWidth(p.body.at(at).cell(c.name, s)))
		}
		if c.w == 0 {
			continue
		}
		c.w = min(columnMax, max(c.w, runewidth.StringWidth(c.label)))
		if c.w+columnGap <= room {
			room -= c.w + columnGap
			out = append(out, c)
		}
	}
	return out
}

func (p *Page) resultWidth() int {
	if p.choice.failed() == 0 {
		return len("waiting")
	}
	return min(resultMax, p.lastW/4)
}

func (p *Page) count(s page.Snapshot) string {
	at, n := p.answer.At.Local().Format("15:04"), p.body.size()
	if n == 0 {
		return at
	}
	what := strings.ReplaceAll(cmp.Or(p.body.kind(), "row"), "_", " ")
	if n != 1 {
		if what += "s"; p.body.kind() != "" {
			if plural := schemaOf(p.body.kind(), s).Plural; plural != "" {
				what = strings.ToLower(plural)
			}
		}
	}
	text := fmt.Sprintf("%d %s · %s", n, what, at)
	if len(p.shown) != n {
		return fmt.Sprintf("%d of %s", len(p.shown), text)
	}
	return text
}

func (p *Page) hint(s page.Snapshot) string {
	cmdKey := func(command string, step int, fallback string) string {
		return page.CommandKey(s, "result", command, step, fallback)
	}
	home, run := "", ""
	if _, name := p.home(s); name != "" {
		home = page.Hint("all on "+name, cmdKey("home", 0, "O"))
	}
	if p.answer.Action != "" {
		run = page.Hint("run again", cmdKey("again", 0, "N"))
		if p.answer.Asks {
			run = page.JoinHints(run, page.Hint("other values", cmdKey("values", 0, "V")))
		}
	}
	scroll := page.Hint("scroll", cmdKey("scroll", 1, "j"), cmdKey("scroll", -1, "k"))
	find := page.Hint("find", page.ActionKey(s, "ui.search.open", "/"))
	copied := page.Hint("copy", cmdKey("copy", 0, "y"))
	switch {
	case p.ask.isOpen():
		return page.JoinHints("The form is for "+p.target, page.Hint("keeps the list", "esc"))
	case p.choice.running() && !p.choice.stopping():
		return "esc stops the rest · it goes on when you leave this page"
	case p.view == viewRow || p.reading() && p.body.size() > 0:
		return page.JoinHints(scroll, copied, page.Hint("back to the list", "esc"))
	case p.reading():
		return page.JoinHints(scroll, find, copied, run, page.Hint("back", "esc"))
	case p.acting():
		return page.JoinHints(
			page.Hint("choose", cmdKey("strip-step", -1, "h"), cmdKey("strip-step", 1, "l")),
			page.Hint("run", cmdKey("act", 0, "enter")),
			page.Hint("back to the rows", cmdKey("strip", 0, "tab")))
	}
	esc := page.Hint("back", "esc")
	if p.choice.size() > 0 {
		esc = page.Hint(fmt.Sprintf("clears the %d selected", p.choice.size()), "esc")
	} else if len(p.past) > 0 {
		esc = page.Hint("to "+p.past[len(p.past)-1].answer.Title, "esc")
	}
	return page.JoinHints(
		page.Hint("open", cmdKey("open", 0, "enter")),
		page.Hint("select", cmdKey("select", 0, "space")),
		page.Hint("actions", cmdKey("strip", 0, "tab")),
		find, run, page.Hint("as text", cmdKey("text", 0, "J")), home, esc)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	match, highlight := p.search.Matcher(s, p.body.kind()), p.search.HighlightEnabled(s)
	lines := make([]declarative.Line, len(p.shown))
	for i, at := range p.shown {
		idx, rowNum := at, i
		lines[i] = declarative.Line{
			Key: strconv.Itoa(idx), Record: p.body.at(idx).record(),
			Values: func() []tuival.Field { return p.rowFields(idx, rowNum, match, highlight, s) },
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []tuival.Field { return p.pageValues(s) }}
}

func (p *Page) pageValues(s page.Snapshot) []tuival.Field {
	head := p.header(max(1, p.lastW-2*margin))
	headAt := func(i int) string {
		if i < len(head) {
			return head[i]
		}
		return ""
	}
	var colHeads []declarative.Word
	if p.choice.ran() {
		colHeads = append(colHeads, declarative.Word{Text: padCell("RESULT", p.resultWidth()), Tone: "muted", Bold: true, Cut: true})
	}
	for _, col := range p.columns {
		if len(colHeads) > 0 {
			colHeads = append(colHeads, declarative.Word{Text: "  ", Tone: "muted", Cut: true})
		}
		colHeads = append(colHeads, declarative.Word{Text: padCell(strings.ToUpper(col.label), col.w), Tone: "muted", Bold: true, Cut: true})
	}
	formPad := ""
	if p.ask.isOpen() && !p.ask.alone() {
		formPad = strings.Repeat("\n", max(0, p.formHeight(p.lastH)-1))
	}
	return []tuival.Field{
		declarative.Flag("askAlone", p.ask.alone()), declarative.Flag("askOpen", p.ask.isOpen() && !p.ask.alone()),
		declarative.Flag("ran", p.ran), declarative.Flag("reading", p.reading()), declarative.Flag("showStrip", p.stripShown()),
		declarative.Flag("hasCols", p.choice.ran() || len(p.columns) > 0), declarative.Text("askTitle", p.ask.about().Title),
		declarative.Text("title", p.answer.Title), declarative.Text("count", p.count(s)),
		declarative.Text("head0", headAt(0)), declarative.Text("head1", headAt(1)), declarative.Text("head2", headAt(2)), declarative.Text("head3", headAt(3)),
		declarative.Words("colHeads", colHeads...), declarative.Text("formPad", formPad), declarative.Text("hint", p.hint(s)),
	}
}

func (p *Page) rowFields(idx, rowNum int, match domain.FilterMatcher, highlight bool, s page.Snapshot) []tuival.Field {
	p.body.refresh(idx, s)
	r := p.body.at(idx)
	cur, ok := p.host.Current()
	focused := ok && cur == rowNum
	mark, markTone, picked := "", "muted", false
	if r.isRecord() && p.choice.has(r.ref()) {
		mark, markTone, picked = "●", "cyan", true
	} else if r.isRecord() && p.choice.size() > 0 {
		mark = "○"
	}
	title := r.name()
	hasMatch := highlight && len(match.Spans(title)) > 0
	var titleWords []declarative.Word
	if !hasMatch {
		if p.body.isTree() && p.search.Text() == "" && r.branch() != "" {
			titleWords = append(titleWords, declarative.Word{Text: r.branch(), Tone: "muted", Cut: true})
		}
		if r.isRecord() {
			icon, color := s.Style(r.record().Kind)
			titleWords = append(titleWords, declarative.Word{Text: padCell(icon, 2), Tone: cmp.Or(color, "dim"), Cut: true})
		}
		tone := "text"
		if r.isGone() || r.record().BoolProp("archived") {
			tone = "muted"
		}
		titleWords = append(titleWords, declarative.Word{Text: title, Tone: tone, Bold: focused})
	}
	var cols []declarative.Word
	if p.choice.ran() {
		text, tone := "", "muted"
		if did, ok := p.choice.resultOf(r.ref()); ok {
			if text = did.Words(); did.Failed() {
				tone = "crimson"
			} else if did.Worked() {
				tone = "emerald"
			}
		}
		cols = append(cols, declarative.Word{Text: padCell(text, p.resultWidth()), Tone: tone, Cut: true})
	}
	for _, col := range p.columns {
		if len(cols) > 0 {
			cols = append(cols, declarative.Word{Text: "  ", Tone: "dim", Cut: true})
		}
		text, tone := r.cell(col.name, s), "dim"
		if rank(col) == 0 && text != "" {
			if spec, ok := domain.LookupStatusIndicator(text); ok {
				tone = spec.ColorToken
			} else {
				tone = text
			}
		}
		cols = append(cols, declarative.Word{Text: padCell(text, col.w), Tone: tone, Cut: true})
	}
	return []tuival.Field{
		declarative.Flag("starred", r.isRecord() && s.Starred(r.record())), declarative.Flag("picked", picked),
		declarative.Flag("hasMatch", hasMatch), declarative.Toned("mark", mark, markTone),
		declarative.Words("titleWords", titleWords...), declarative.Words("cols", cols...),
	}
}

func (p *Page) readStrip(page.Snapshot) declarative.Reading {
	labels := p.strip.labels()
	lines := make([]declarative.Line, len(labels))
	for i, label := range labels {
		idx, lbl, on := i, " "+label+" ", p.strip.isActive(i)
		lines[i] = declarative.Line{
			Key: strconv.Itoa(idx),
			Values: func() []tuival.Field {
				return []tuival.Field{declarative.Text("label", lbl), declarative.Flag("on", on)}
			},
		}
	}
	verdict, vTone := "", "emerald"
	if p.choice.ran() {
		verdict = p.choice.verdict()
		if p.choice.running() {
			vTone = "cyan"
		}
		if p.choice.failed() > 0 {
			vTone = "crimson"
			if r, ok := p.current(); ok {
				if did, _ := p.choice.resultOf(r.ref()); did.Failed() {
					verdict += " · this one: " + did.Err.Error()
				}
			}
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []tuival.Field {
			return []tuival.Field{
				declarative.Text("doWith", "DO WITH "+p.target+" "), declarative.Text("sentence", p.strip.sentence(p.target)),
				declarative.Flag("hasVerdict", verdict != ""), declarative.Toned("verdict", verdict, vTone),
			}
		},
	}
}

func (p *Page) paintText(at declarative.Place) {
	pal, lines := at.Canvas.Palette, p.textLines(at.Rect.W, at.Canvas.Palette, at.Snapshot)
	shown, match := min(at.Rect.H, len(lines)-p.scroll), p.search.Matcher(at.Snapshot, "")
	for i := range max(0, shown) {
		line, y := lines[p.scroll+i], at.Rect.Y+i
		if spans := match.Spans(line.Text); len(spans) > 0 || p.view == viewText && p.body.isPlain() {
			searchbox.DrawHighlighted(at.Canvas.Screen, at.Rect.X, y, at.Rect.W, line.Text, line.FG, pal.Bg, 0, spans, pal, p.search.HighlightEnabled(at.Snapshot))
		} else {
			line.Draw(at.Canvas.Screen, at.Rect.X, y, at.Rect.W, pal.Bg, pal)
		}
	}
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y-1, p.scroll, shown, len(lines), pal, pal.Bg)
}

func (p *Page) paintRowTitle(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.shown) {
		return
	}
	pal, r, tx, fg, attr := at.Canvas.Palette, p.body.at(p.shown[at.Line]), at.Rect.X, at.Canvas.Palette.Text, vt.Attr(0)
	if at.Focused {
		attr = vt.AttrBold
	}
	if p.body.isTree() && p.search.Text() == "" && r.branch() != "" {
		tx = at.Canvas.Screen.DrawTruncated(tx, at.Rect.Y, at.Rect.W/2, r.branch(), pal.Muted, at.Back, 0)
	}
	if r.isRecord() {
		icon, color := at.Snapshot.Style(r.record().Kind)
		at.Canvas.Screen.DrawTruncated(tx, at.Rect.Y, 2, icon, pal.SemanticColor(color), at.Back, 0)
		tx += 2
	}
	if r.isGone() || r.record().BoolProp("archived") {
		fg = pal.Muted
	}
	title := r.name()
	searchbox.DrawHighlighted(at.Canvas.Screen, tx, at.Rect.Y, at.Rect.X+at.Rect.W-tx, title, fg, at.Back, attr, p.search.Matcher(at.Snapshot, p.body.kind()).Spans(title), pal, p.search.HighlightEnabled(at.Snapshot))
}

func padCell(text string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(text) > w {
		text = runewidth.Truncate(text, w, "…")
	}
	if pad := w - runewidth.StringWidth(text); pad > 0 {
		return text + strings.Repeat(" ", pad)
	}
	return text
}
