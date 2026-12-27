package asks

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
)

const (
	viewOpen      = "open"
	viewAnswered  = "answered"
	viewAll       = "all"
	viewOffScreen = "off_screen"

	stopText   = "text"
	stopNotes  = "notes"
	stopSend   = "send"
	stopOption = "option:" // and its index

	answerAction = "question.answer_batch"
	submitAction = "question.submit_batch"
)

// views are the filters in the order that f goes through them.
var views = []struct{ id, label string }{
	{viewOpen, "Open"}, {viewAnswered, "Answered"}, {viewAll, "All"}, {viewOffScreen, "Read off the screen"},
}

// draft is an answer that was not sent yet. It is replaced, never changed.
type draft struct {
	picked []string
	notes  string
}

func isEmpty(d draft) bool { return len(d.picked) == 0 && strings.TrimSpace(d.notes) == "" }

// Decisions is the Decisions page.
type Decisions struct {
	side    side
	view    string
	stop    string
	drafts  map[string]draft
	editing bool
	noted   domain.Record // the decision that the typed note is for
	editor  *textedit.Buffer
	sent    []string // the decisions in the running send
	next    string   // where to go after it: what is still open in the group
}

func decisionKeys() []page.Key {
	keys := append(sharedKeys(),
		key("enter", "side==list", page.Command{Name: "text"}),
		key("enter", "side==text", page.Command{Name: "act"}),
		key("space", "side==text", page.Command{Name: "act"}),
		key("a", "", page.Command{Name: "notes"}),
		key("i", "", page.Command{Name: "notes"}),
		key("c", "drafted", page.Command{Name: "clear"}),
		key("tab", "", page.Command{Name: "next", N: 1}),
		key("backtab", "", page.Command{Name: "next", N: -1}),
		key("ctrl+s", "", page.Command{Name: "send"}),
		key("N", "", page.Command{Name: "new"}),
		page.Key{Name: "esc", Mode: "insert", Intent: page.Command{Name: "leave"}},
		page.Key{Name: "tab", Mode: "insert", Intent: page.Command{Name: "leave"}},
		page.Key{Name: "enter", Mode: "insert", When: "!pasting", Intent: page.Command{Name: "leave"}},
		page.Key{Name: "enter", Mode: "insert", When: "pasting", Intent: page.Command{Name: "newline"}},
		page.Key{Name: "shift+enter", Mode: "insert", Intent: page.Command{Name: "newline"}},
		page.Key{Name: "alt+enter", Mode: "insert", Intent: page.Command{Name: "newline"}},
		page.Key{Name: "ctrl+s", Mode: "insert", Intent: page.Command{Name: "send"}},
	)
	for n := 1; n <= 9; n++ {
		d := strconv.Itoa(n)
		keys = append(keys, page.Key{Name: d, Mode: "normal", When: "side==text && !counting && choice" + d, Intent: page.Command{Name: "pick", N: n - 1}})
	}
	return keys
}

// load lists the decisions of a view, those asked together under one heading.
func (p *Decisions) load(s page.Snapshot) []entry {
	var out []entry
	newest := map[string]time.Time{}
	for rec := range page.Asks(s) {
		if !p.inView(rec) || !matches(rec, s.Search()) {
			continue
		}
		e := entry{rec: rec, at: rec.CreatedAt}
		e.group = cmp.Or(rec.StringProp("batchId"), rec.StringProp("groupId"), "pane:"+rec.StringProp("paneId"))
		e.head = paneName(rec, s)
		if name := oneLine(cmp.Or(rec.StringProp("batchTitle"), rec.StringProp("groupTitle"))); name != "" {
			e.head = name + "  ·  " + e.head
		}
		if e.at.After(newest[e.group]) {
			newest[e.group] = e.at
		}
		out = append(out, e)
	}
	order := func(e entry) int { return cmp.Or(e.rec.IntProp("batchIndex"), e.rec.IntProp("groupOrder")) }
	slices.SortStableFunc(out, func(a, b entry) int {
		if a.group != b.group {
			return cmp.Or(newest[b.group].Compare(newest[a.group]), strings.Compare(a.group, b.group))
		}
		return cmp.Or(cmp.Compare(order(a), order(b)), b.at.Compare(a.at), strings.Compare(a.rec.ID, b.rec.ID))
	})
	return out
}

func (p *Decisions) inView(rec domain.Record) bool {
	kind := domain.AskKind(rec)
	if kind == domain.AskQuestion {
		return false
	}
	if p.view == viewOffScreen || kind == domain.AskOffScreen {
		return p.view == viewOffScreen && kind == domain.AskOffScreen
	}
	open := isOpen(rec)
	return p.view == viewAll || open == (p.view == viewOpen)
}

func isOpen(rec domain.Record) bool { return strings.EqualFold(rec.StringProp("status"), "open") }

func options(rec domain.Record) []string {
	list := domain.Strings(rec.Props["choices"])
	if len(list) == 1 && list[0] == "[]" {
		return nil
	}
	return list
}

// answerOf is what is picked and noted now: the draft, or else what was sent.
func (p *Decisions) answerOf(rec domain.Record) draft {
	if d, ok := p.drafts[rec.ID]; ok {
		return d
	}
	return sentAnswer(rec)
}

func sentAnswer(rec domain.Record) draft {
	d := draft{picked: domain.Strings(rec.Props[domain.PickedProp]), notes: rec.StringProp("notes")}
	answer := strings.TrimSpace(rec.StringProp("answer"))
	if len(d.picked) == 0 && slices.Contains(options(rec), answer) {
		d.picked = []string{answer}
	}
	if len(d.picked) == 0 && d.notes == "" {
		d.notes = answer // it was answered in words
	}
	return d
}

// stops are the things on the right that can have the focus, from the top.
func stops(rec domain.Record) []string {
	out := []string{stopText}
	for i := range options(rec) {
		out = append(out, stopOption+strconv.Itoa(i))
	}
	return append(out, stopNotes, stopSend)
}

func optionAt(stop string) int {
	digits, ok := strings.CutPrefix(stop, stopOption)
	if n, err := strconv.Atoi(digits); ok && err == nil {
		return n
	}
	return -1
}

func (p *Decisions) Facts(s page.Snapshot) page.Facts {
	rows := p.load(s)
	f := p.side.facts(rows)
	f.Editing, f.Caret, f.TextLen, f.EditText = p.editing, p.editor.Cursor(), p.editor.Len(), p.editor.String()
	if e, ok := p.side.current(rows); ok {
		f.Extra["stop"] = p.stop
		for i := range options(e.rec) {
			f.Extra["choice"+strconv.Itoa(i+1)] = "true"
		}
		if _, has := p.drafts[e.rec.ID]; has {
			f.Extra["drafted"] = "true"
		}
	}
	return f
}

func (p *Decisions) Do(in page.Intent, s page.Snapshot) []page.Effect {
	rows := p.load(s)
	var out []page.Effect
	stopBefore, editBefore := p.stop, p.editing
	switch in := in.(type) {
	case page.Settle:
		p.side.resize(in)
	case page.Select:
		p.side.choose(in.Index, rows)
	case page.Window:
		if !in.Vertical {
			p.side.read(in.Step > 0)
		}
	case page.Show:
		p.show(in.Record, s)
	case page.Reveal:
		p.show(in.Record, s)
	case page.Click:
		out = p.click(in, rows, s)
	case page.Wheel:
		p.side.wheel(in, rows)
	case page.Type:
		p.editor.TypeRune(in.Rune)
	case page.Edit:
		p.editor.ApplyReadline(in.Op)
	case page.ReplaceText:
		p.editor.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Finished:
		p.finish(in)
	case page.Command:
		out = p.command(in, rows, s)
	}
	p.settle(s, p.stop != stopBefore || p.editing != editBefore || typed(in))
	return out
}

func typed(in page.Intent) bool {
	switch in.(type) {
	case page.Type, page.Edit, page.ReplaceText:
		return true
	}
	return false
}

// settle keeps the cursors on something that is there. follow scrolls to the focused thing.
func (p *Decisions) settle(s page.Snapshot, follow bool) {
	rows := p.load(s)
	p.side.settle(rows)
	e, ok := p.side.current(rows)
	if !ok {
		return
	}
	lines := p.lines(e.rec, s)
	p.side.fit(len(lines))
	if p.side.takeChanged() || !slices.Contains(stops(e.rec), p.stop) {
		p.stop = p.firstStop(e.rec)
		return
	}
	if !follow || p.stop == stopText {
		return
	}
	first := slices.IndexFunc(lines, func(l line) bool { return l.stop == p.stop })
	last := first
	for i := first; i >= 0 && i < len(lines) && lines[i].stop == p.stop; i++ {
		last = i
		if p.editing && lines[i].caret > 0 {
			first = i
			break
		}
	}
	if first >= 0 {
		p.side.reveal(first, last)
	}
}

// firstStop is the first option, or the notes, or the text when it has to be scrolled to read
// all of it.
func (p *Decisions) firstStop(rec domain.Record) string {
	if p.side.hidden() > 0 {
		return stopText
	}
	return stops(rec)[1]
}

func (p *Decisions) show(rec domain.Record, s page.Snapshot) {
	if !p.side.chooseRecord(rec, p.load(s)) {
		was := p.view
		p.view = viewAll
		if domain.AskKind(rec) == domain.AskOffScreen {
			p.view = viewOffScreen
		}
		if !p.side.chooseRecord(rec, p.load(s)) {
			p.view = was
			return
		}
	}
	p.side.read(true)
}

func (p *Decisions) click(in page.Click, rows []entry, s page.Snapshot) []page.Effect {
	var out []page.Effect
	if p.editing {
		out = p.saveNotes()
	}
	switch in.Kind {
	case "view":
		p.setView(in.ID)
		return out
	case "new":
		return append(out, p.nextNew(rows, s)...)
	}
	stop := p.side.click(in, rows)
	if stop == "" {
		return out
	}
	p.stop = stop
	e, ok := p.side.current(rows)
	if !ok || stop == stopText || stop == stopSend && !in.Double {
		return out
	}
	return append(out, p.act(e.rec, rows)...)
}

func (p *Decisions) setView(id string) {
	p.view = id
	p.side.restart()
}

func (p *Decisions) command(in page.Command, rows []entry, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "list":
		p.side.read(false)
	case "text":
		p.side.read(true)
	case "scroll":
		p.side.scrollPage(in.N)
	case "view":
		i := slices.IndexFunc(views, func(v struct{ id, label string }) bool { return v.id == p.view })
		next := views[(i+1)%len(views)]
		p.setView(next.id)
		return status("Decisions: " + next.label)
	case "new":
		return p.nextNew(rows, s)
	case "newline":
		p.editor.InsertText("\n")
	case "leave":
		return p.saveNotes()
	case "next":
		p.side.choose(p.side.at(rows)+in.N, rows)
	}
	e, ok := p.side.current(rows)
	if !ok {
		return nil
	}
	switch in.Name {
	case "move":
		p.move(e.rec, in.N, s)
	case "act":
		return p.act(e.rec, rows)
	case "pick":
		p.stop = stopOption + strconv.Itoa(in.N)
		p.pick(e.rec, in.N)
	case "notes":
		return p.edit(e.rec)
	case "clear":
		delete(p.drafts, e.rec.ID)
		return status("The answer that was not sent is gone")
	case "send":
		return append(p.saveNotes(), p.send(e, rows)...)
	case "task":
		return openTask(e.rec)
	case "pane":
		return openPane(e.rec)
	}
	return nil
}

// move goes to the next thing above or below. The text scrolls first, to its end or start.
func (p *Decisions) move(rec domain.Record, step int, s page.Snapshot) {
	list := stops(rec)
	end := slices.IndexFunc(p.lines(rec, s), func(l line) bool { return l.stop != stopText }) - 1
	if p.stop == stopText && (step < 0 || p.side.below(end)) {
		p.side.scrollBy(step * scrollStep)
		return
	}
	if next := slices.Index(list, p.stop) + step; next >= 0 && next < len(list) {
		p.stop = list[next]
	}
}

func (p *Decisions) act(rec domain.Record, rows []entry) []page.Effect {
	switch p.stop {
	case stopNotes:
		return p.edit(rec)
	case stopSend:
		if e, ok := p.side.current(rows); ok {
			return p.send(e, rows)
		}
	case stopText:
		p.stop = stops(rec)[1]
	default:
		p.pick(rec, optionAt(p.stop))
	}
	return nil
}

// pick chooses an option or takes it back. Only a decision that allows several keeps the others.
func (p *Decisions) pick(rec domain.Record, i int) {
	opts := options(rec)
	if i < 0 || i >= len(opts) {
		return
	}
	now := p.answerOf(rec)
	next := draft{notes: now.notes}
	had := slices.Contains(now.picked, opts[i])
	for _, opt := range opts {
		keep := rec.BoolProp(domain.SeveralProp) && slices.Contains(now.picked, opt)
		if opt == opts[i] && !had || opt != opts[i] && keep {
			next.picked = append(next.picked, opt)
		}
	}
	p.store(rec.ID, next)
}

func (p *Decisions) store(id string, d draft) {
	if isEmpty(d) {
		delete(p.drafts, id)
		return
	}
	p.drafts[id] = d
}

func (p *Decisions) edit(rec domain.Record) []page.Effect {
	p.side.read(true)
	p.stop, p.editing, p.noted = stopNotes, true, rec
	p.editor.Set(p.answerOf(rec).notes)
	return []page.Effect{page.Mode{Insert: true}}
}

// saveNotes ends the typing and keeps the text, unless nothing changed.
func (p *Decisions) saveNotes() []page.Effect {
	if !p.editing {
		return nil
	}
	p.editing = false
	d := p.answerOf(p.noted)
	if text := strings.TrimSpace(p.editor.String()); text != strings.TrimSpace(d.notes) {
		p.store(p.noted.ID, draft{picked: d.picked, notes: text})
	}
	return []page.Effect{page.Mode{}}
}

// send sends every answer that was drafted for the group of e.
func (p *Decisions) send(e entry, rows []entry) []page.Effect {
	var answers []any
	p.sent, p.next = nil, ""
	for _, other := range rows {
		if other.group != e.group {
			continue
		}
		d, ok := p.drafts[other.rec.ID]
		if !ok {
			if p.next == "" {
				p.next = entryID(other)
			}
			continue
		}
		one := map[string]any{"id": other.rec.ID, "notes": d.notes}
		if len(d.picked) > 0 {
			one[domain.PickedProp] = d.picked
		}
		answers = append(answers, one)
		p.sent = append(p.sent, other.rec.ID)
	}
	if len(answers) == 0 {
		return []page.Effect{page.Status{Text: "Nothing to send yet: pick an option, or write a note with a", IsErr: true}}
	}
	if batch := e.rec.StringProp("batchId"); batch != "" {
		return []page.Effect{page.Run{Action: submitAction, Args: map[string]any{"batchId": batch, "answers": answers}}}
	}
	return []page.Effect{page.Run{Action: answerAction, Args: map[string]any{"answers": answers}}}
}

// finish drops the drafts that were sent. After an error they stay for another try.
func (p *Decisions) finish(f page.Finished) {
	if f.Action != answerAction && f.Action != submitAction {
		return
	}
	if f.Err == nil {
		for _, id := range p.sent {
			delete(p.drafts, id)
		}
		if p.next != "" {
			p.side.chooseLater(p.next)
		}
	}
	p.sent, p.next = nil, ""
}

func (p *Decisions) draftsIn(group string, rows []entry) int {
	n := 0
	for _, e := range rows {
		if _, ok := p.drafts[e.rec.ID]; ok && e.group == group {
			n++
		}
	}
	return n
}

func status(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }
