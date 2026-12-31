package asks

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

const (
	viewOpen, viewAnswered, viewAll, viewOffScreen = "open", "answered", "all", "off_screen"
	stopText, stopNotes, stopSend, stopOption      = "text", "notes", "send", "option:"
	answerAction, submitAction                     = "question.answer_batch", "question.submit_batch"
)

var views = []struct{ id, label string }{
	{viewOpen, "Open"}, {viewAnswered, "Answered"}, {viewAll, "All"}, {viewOffScreen, "Read off the screen"},
}

type draft struct {
	picked []string
	notes  string
}

func isEmpty(d draft) bool { return len(d.picked) == 0 && strings.TrimSpace(d.notes) == "" }

// Decisions is the Decisions page.
type Decisions struct {
	side     side
	view     string
	stop     string
	drafts   map[string]draft
	editing  bool
	noted    domain.Record
	editor   *textedit.Buffer
	sent     []string
	next     string
	stateSeq int
}

func openDecisions() *Decisions {
	p := &Decisions{view: viewOpen, drafts: map[string]draft{}, editor: newEditor()}
	p.side.init("questions", "Decisions needs more room", p.load, p.lookOf, p.pageFields, p.extraStamp, p.do, p.paintDetail)
	return p
}

func (p *Decisions) extraStamp(_ page.Snapshot) string {
	editText, editCur := "", 0
	if p.editing && p.editor != nil {
		editText, editCur = p.editor.String(), p.editor.Cursor()
	}
	return fmt.Sprintf("%d|%s|%s|%t|%d|%d|%s|%q|%d",
		p.stateSeq, p.view, p.stop, p.editing, len(p.drafts), len(p.sent), p.next, editText, editCur)
}

// decisionKeys keeps keys claimed by minor.decision/minor.question (a), digits consumed as vim
// counts before keymap lookup (1..9), and esc in insert mode. All other normal and insert keys
// live in minor.page.questions and mode:insert/paste in bindings.json.
func decisionKeys() []page.Key {
	keys := []page.Key{
		{Name: "a", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "notes"}},
		{Name: "esc", Mode: "insert", Intent: page.Command{Name: "leave"}},
	}
	for n := 1; n <= 9; n++ {
		d := strconv.Itoa(n)
		keys = append(keys, page.Key{Name: d, Mode: "normal", When: "side==text && !counting && choice" + d, Intent: page.Command{Name: "pick", N: n - 1}})
	}
	return keys
}

func (p *Decisions) load(s page.Snapshot) []entry {
	var out []entry
	newest := map[string]time.Time{}
	for rec := range page.Asks(s) {
		if !p.inView(rec) || !matches(rec, s) {
			continue
		}
		e := entry{
			rec: rec, at: rec.CreatedAt,
			group: cmp.Or(rec.StringProp("batchId"), rec.StringProp("groupId"), "pane:"+rec.StringProp("paneId")),
			head:  paneName(rec, s),
		}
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
	return p.view == viewAll || isOpen(rec) == (p.view == viewOpen)
}

func isOpen(rec domain.Record) bool { return strings.EqualFold(rec.StringProp("status"), "open") }

func options(rec domain.Record) []string {
	if list := domain.Strings(rec.Props["choices"]); len(list) != 1 || list[0] != "[]" {
		return list
	}
	return nil
}

func (p *Decisions) answerOf(rec domain.Record) draft {
	if d, ok := p.drafts[rec.ID]; ok {
		return d
	}
	d := draft{picked: domain.Strings(rec.Props[domain.PickedProp]), notes: rec.StringProp("notes")}
	answer := strings.TrimSpace(rec.StringProp("answer"))
	if len(d.picked) == 0 && slices.Contains(options(rec), answer) {
		d.picked = []string{answer}
	}
	if len(d.picked) == 0 && d.notes == "" {
		d.notes = answer
	}
	return d
}

func stops(rec domain.Record) []string {
	out := []string{stopText}
	for i := range options(rec) {
		out = append(out, stopOption+strconv.Itoa(i))
	}
	return append(out, stopNotes, stopSend)
}

func optionAt(stop string) int {
	if digits, ok := strings.CutPrefix(stop, stopOption); ok {
		if n, err := strconv.Atoi(digits); err == nil {
			return n
		}
	}
	return -1
}

func (p *Decisions) Facts(s page.Snapshot) page.Facts {
	f := p.side.facts(s)
	f.NewKind = domain.AskDecision
	f.Editing, f.Caret, f.TextLen, f.EditText = p.editing, p.editor.Cursor(), p.editor.Len(), p.editor.String()
	if e, ok := p.side.current(); ok {
		f.Extra["stop"] = p.stop
		for i := range options(e.rec) {
			f.Extra["choice"+strconv.Itoa(i+1)] = "true"
		}
		if _, has := p.drafts[e.rec.ID]; has {
			f.Extra["drafted"], f.Guards["drafted"] = "true", "true"
		}
	}
	return f
}

func (p *Decisions) Draw(c page.Canvas, s page.Snapshot) { p.side.draw(c, s) }

func (p *Decisions) Do(in page.Intent, s page.Snapshot) []page.Effect {
	stopBefore, editBefore := p.stop, p.editing
	out := p.side.do(in, s)
	p.settle(s, p.stop != stopBefore || p.editing != editBefore || typed(in))
	return out
}

func (p *Decisions) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if _, isSettle := in.(page.Settle); !isSettle {
		p.stateSeq++
	}
	switch in := in.(type) {
	case page.Settle:
		p.side.resize(in)
		return nil, false
	case page.Select:
		return nil, false
	case page.Window:
		if !in.Vertical {
			p.side.readMode(in.Step > 0)
		}
	case page.Show:
		p.show(in.Record, s)
	case page.Reveal:
		p.show(in.Record, s)
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		p.side.wheel(in)
	case page.Type:
		p.editor.TypeRune(in.Rune)
	case page.Edit:
		p.editor.ApplyReadline(in.Op)
	case page.ReplaceText:
		p.editor.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Finished:
		p.finish(in)
	case page.Command:
		return p.command(in, s), true
	default:
		return nil, false
	}
	return nil, true
}

func typed(in page.Intent) bool {
	switch in.(type) {
	case page.Type, page.Edit, page.ReplaceText:
		return true
	}
	return false
}

func (p *Decisions) settle(s page.Snapshot, follow bool) {
	e, ok := p.side.current()
	if !ok {
		return
	}
	lines := p.text(e.rec, s, p.side.layout().W, render.DefaultPalette(), 0)
	p.side.fit(len(lines))
	if p.side.takeChanged() || !slices.Contains(stops(e.rec), p.stop) {
		p.stop = stops(e.rec)[1]
		if p.side.hidden() > 0 {
			p.stop = stopText
		}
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

func (p *Decisions) show(rec domain.Record, s page.Snapshot) {
	if !p.side.chooseRecord(rec, s) {
		was := p.view
		p.view = viewAll
		if domain.AskKind(rec) == domain.AskOffScreen {
			p.view = viewOffScreen
		}
		if !p.side.chooseRecord(rec, s) {
			p.view = was
			return
		}
	}
	p.side.readMode(true)
}

func (p *Decisions) click(in page.Click, s page.Snapshot) []page.Effect {
	var out []page.Effect
	if p.editing {
		out = p.saveNotes()
	}
	switch in.Kind {
	case "view":
		p.setView(in.ID)
		return out
	case "new":
		return append(out, p.nextNew(s)...)
	}
	stop := p.side.click(in)
	if stop == "" {
		return out
	}
	p.stop = stop
	e, ok := p.side.current()
	if !ok || stop == stopText || stop == stopSend && !in.Double {
		return out
	}
	return append(out, p.act(e.rec)...)
}

func (p *Decisions) setView(id string) { p.view = id; p.side.restart() }

func (p *Decisions) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "list", "esc":
		p.side.readMode(false)
	case "text":
		p.side.readMode(true)
	case "scroll":
		p.side.scrollPage(in.N)
	case "view":
		i := slices.IndexFunc(views, func(v struct{ id, label string }) bool { return v.id == p.view })
		step := 1
		if in.N < 0 {
			step = len(views) - 1
		}
		next := views[(i+step+len(views))%len(views)]
		p.setView(next.id)
		return status("Decisions: " + next.label)
	case "new":
		return p.nextNew(s)
	case "newline":
		p.editor.InsertText("\n")
	case "leave":
		return p.saveNotes()
	case "next":
		p.side.choose(p.side.at() + in.N)
	}
	e, ok := p.side.current()
	if !ok {
		return nil
	}
	switch in.Name {
	case "move":
		p.move(e.rec, in.N, s)
	case "act":
		return p.act(e.rec)
	case "pick":
		p.stop = stopOption + strconv.Itoa(in.N)
		p.pick(e.rec, in.N)
	case "notes":
		return p.edit(e.rec)
	case "clear":
		delete(p.drafts, e.rec.ID)
		return status("The answer that was not sent is gone")
	case "send":
		return append(p.saveNotes(), p.send(e)...)
	case "task":
		return openTask(e.rec)
	case "pane":
		return openPane(e.rec)
	}
	return nil
}

func (p *Decisions) move(rec domain.Record, step int, s page.Snapshot) {
	list := stops(rec)
	end := slices.IndexFunc(p.text(rec, s, p.side.layout().W, render.DefaultPalette(), 0), func(l line) bool { return l.stop != stopText }) - 1
	if p.stop == stopText && (step < 0 || p.side.below(end)) {
		p.side.scrollBy(step * scrollStep)
		return
	}
	if next := slices.Index(list, p.stop) + step; next >= 0 && next < len(list) {
		p.stop = list[next]
	}
}

func (p *Decisions) act(rec domain.Record) []page.Effect {
	switch p.stop {
	case stopNotes:
		return p.edit(rec)
	case stopSend:
		if e, ok := p.side.current(); ok {
			return p.send(e)
		}
	case stopText:
		p.stop = stops(rec)[1]
	default:
		p.pick(rec, optionAt(p.stop))
	}
	return nil
}

func (p *Decisions) pick(rec domain.Record, i int) {
	opts := options(rec)
	if i < 0 || i >= len(opts) {
		return
	}
	now := p.answerOf(rec)
	next, had := draft{notes: now.notes}, slices.Contains(now.picked, opts[i])
	for _, opt := range opts {
		if opt == opts[i] && !had || opt != opts[i] && rec.BoolProp(domain.SeveralProp) && slices.Contains(now.picked, opt) {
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
	p.side.readMode(true)
	p.stop, p.editing, p.noted = stopNotes, true, rec
	p.editor.Set(p.answerOf(rec).notes)
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Decisions) saveNotes() []page.Effect {
	if !p.editing {
		return nil
	}
	p.editing = false
	d := p.answerOf(p.noted)
	if txt := strings.TrimSpace(p.editor.String()); txt != strings.TrimSpace(d.notes) {
		p.store(p.noted.ID, draft{picked: d.picked, notes: txt})
	}
	return []page.Effect{page.Mode{}}
}

func (p *Decisions) send(e entry) []page.Effect {
	var answers []any
	p.sent, p.next = nil, ""
	for _, other := range p.side.listed() {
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
		answers, p.sent = append(answers, one), append(p.sent, other.rec.ID)
	}
	if len(answers) == 0 {
		return []page.Effect{page.Status{Text: "Nothing to send yet: pick an option, or write a note with a", IsErr: true}}
	}
	if batch := e.rec.StringProp("batchId"); batch != "" {
		return []page.Effect{page.Run{Action: submitAction, Args: map[string]any{"batchId": batch, "answers": answers}}}
	}
	return []page.Effect{page.Run{Action: answerAction, Args: map[string]any{"answers": answers}}}
}

func (p *Decisions) finish(f page.Finished) {
	if f.Action != answerAction && f.Action != submitAction {
		return
	}
	if f.Err == nil {
		for _, id := range p.sent {
			delete(p.drafts, id)
		}
		if p.next != "" {
			p.side.chooseKey(p.next)
		}
	}
	p.sent, p.next = nil, ""
}

func (p *Decisions) draftsIn(group string) (n int) {
	for _, e := range p.side.listed() {
		if _, ok := p.drafts[e.rec.ID]; ok && e.group == group {
			n++
		}
	}
	return n
}

func (p *Decisions) nextNew(s page.Snapshot) []page.Effect {
	rows := p.side.listed()
	isNew := func(e entry) bool { return page.NewHere(e.rec, s) }
	if !slices.ContainsFunc(rows, isNew) && p.view != viewOpen {
		p.setView(viewOpen)
		p.side.refresh(s)
		rows = p.side.listed()
	}
	at := p.side.at()
	for i := range rows {
		if next := (at + 1 + i) % len(rows); isNew(rows[next]) {
			p.side.choose(next)
			return nil
		}
	}
	return status("No new decision here")
}

func (p *Decisions) InSight(s page.Snapshot) []domain.Record {
	e, ok := p.side.current()
	if !ok || !p.side.layout().OK {
		return nil
	}
	out := []domain.Record{e.rec}
	if p.side.layout().Single && p.side.reading() {
		return out
	}
	for _, other := range p.side.inView(s) {
		if other.rec.ID != e.rec.ID {
			out = append(out, other.rec)
		}
	}
	return out
}

func (p *Decisions) pageFields(s page.Snapshot) []value.Field {
	chip := func(id, label string) string {
		if id == p.view {
			return fmt.Sprintf(" %s (%d) ", label, len(p.side.listed()))
		}
		return " " + label + " "
	}
	newN, newLabel := 0, ""
	for rec := range page.Asks(s) {
		if page.NewHere(rec, s) {
			newN++
		}
	}
	if newN > 0 {
		newLabel = fmt.Sprintf("◆ %d new", newN)
	}
	empty, footer := strings.TrimSpace(p.nothing(s)+" "+p.collecting(s)), page.Hint("next view", page.CommandKey(s, "questions", "view", 0, "f"))
	if e, ok := p.side.current(); ok {
		empty, footer = "", p.hint(e.rec, s)
		if note := p.collecting(s); note != "" {
			footer = page.JoinHints(note, footer)
		}
	}
	return []value.Field{
		flag("isDecisions", true), text("view", p.view), text("newLabel", newLabel),
		text("lblOpen", chip(viewOpen, "Open")), text("lblAnswered", chip(viewAnswered, "Answered")),
		text("lblAll", chip(viewAll, "All")), text("lblOff", chip(viewOffScreen, "Read off the screen")),
		text("emptyText", empty), text("footer", footer),
	}
}

func (p *Decisions) paintDetail(at declarative.Place) {
	if e, ok := p.side.current(); ok {
		p.side.drawText(at, p.text(e.rec, at.Snapshot, at.Rect.W, at.Canvas.Palette, p.draftsIn(e.group)), p.stop)
	}
}

func (p *Decisions) text(rec domain.Record, s page.Snapshot, w int, pal render.Palette, ready int) []line {
	heading := func(t string) []line { return []line{{}, {text: t, fg: pal.Cyan, attr: vt.AttrBold}} }
	answer := p.answerOf(rec)
	about := append(append(wrapped(title(rec), w, pal.Text, vt.AttrBold), line{}), source(rec, s, w, pal)...)
	about = append(about, line{})
	switch details := strings.TrimSpace(rec.StringProp("details")); {
	case domain.AskKind(rec) == domain.AskOffScreen:
		about = append(about, wrapped("This line was read off the terminal. It only looked like a question.", w, pal.Muted, 0)...)
	case details != "":
		about = append(about, written(s, details, w, pal)...)
	default:
		about = append(about, line{text: "The agent gave no explanation.", fg: pal.Muted})
	}
	out := inStop(stopText, about)
	opts, suggested := options(rec), strings.TrimSpace(rec.StringProp("recommended"))
	if len(opts) > 0 {
		head := "PICK ONE"
		if rec.BoolProp(domain.SeveralProp) {
			head = "PICK ONE OR MORE"
		}
		out = append(out, heading(head)...)
	}
	for i, opt := range opts {
		out = append(out, inStop(stopOption+strconv.Itoa(i), optionLines(rec, i, slices.Contains(answer.picked, opt), opt == suggested, w, pal))...)
	}
	if suggested != "" && !slices.Contains(opts, suggested) {
		out = append(append(out, line{}), wrapped("Suggested: "+suggested, w, pal.Emerald, 0)...)
	}
	out = append(out, heading("YOUR NOTES")...)
	out = append(out, inStop(stopNotes, p.noteLines(rec, answer.notes, len(opts) > 0, w, pal))...)
	return append(out, line{}, p.sendLine(rec, ready, s, pal))
}

func optionLines(rec domain.Record, i int, picked, suggested bool, w int, pal render.Palette) []line {
	marks := [2]string{"( )", "(•)"}
	if rec.BoolProp(domain.SeveralProp) {
		marks = [2]string{"[ ]", "[x]"}
	}
	mark, fg, attr := marks[0], pal.Text, vt.Attr(0)
	if picked {
		mark, fg, attr = marks[1], pal.Focus, vt.AttrBold
	}
	head := fmt.Sprintf("%s %d  ", mark, i+1)
	const tail = "suggested"
	out := wrapped(options(rec)[i], w-len(head), fg, attr)
	for n := range out {
		prefix := head
		if n > 0 {
			prefix = strings.Repeat(" ", len(head))
		}
		out[n].text = prefix + out[n].text
	}
	if !suggested {
		return out
	}
	if last := &out[len(out)-1]; runewidth.StringWidth(last.text)+2+len(tail) <= w {
		last.tail, last.tailFG = tail, pal.Emerald
	} else {
		out = append(out, line{text: strings.Repeat(" ", len(head)) + tail, fg: pal.Emerald, attr: vt.AttrBold})
	}
	return out
}

func (p *Decisions) noteLines(rec domain.Record, notes string, hasOptions bool, w int, pal render.Palette) []line {
	if p.editing && p.noted.ID == rec.ID {
		lines, row, col := render.WrapInput(p.editor.String(), p.editor.Cursor(), max(1, w-1))
		out := make([]line, len(lines))
		for i, t := range lines {
			out[i] = line{text: t, fg: pal.Text, box: true}
			if i == row {
				out[i].caret = col + 1
			}
		}
		return out
	}
	if strings.TrimSpace(notes) == "" {
		hint := "a to answer in your own words"
		if hasOptions {
			hint = "a to add a note, or to answer in your own words"
		}
		return []line{{text: hint, fg: pal.Muted, box: true}}
	}
	out := wrapped(notes, w, pal.Text, 0)
	for i := range out {
		out[i].box = true
	}
	return out
}

func (p *Decisions) sendLine(rec domain.Record, ready int, s page.Snapshot, pal render.Palette) line {
	l := line{stop: stopSend, text: "[ Send ]", fg: pal.Muted}
	switch _, mine := p.drafts[rec.ID]; {
	case ready > 1:
		l.text, l.fg, l.attr = fmt.Sprintf("[ Send %d answers ]", ready), pal.Emerald, vt.AttrBold
	case ready == 1 && mine:
		l.fg, l.attr = pal.Emerald, vt.AttrBold
	case ready == 1:
		l.text, l.fg, l.attr = "[ Send 1 answer ]", pal.Emerald, vt.AttrBold
	case !isOpen(rec):
		age := domain.AgeSince(rec.UpdatedAt, s.Now())
		if age != "" && age != "now" {
			age += " ago"
		}
		l.tail, l.tailFG = rec.StringProp("status")+" "+age, pal.TextDim
	}
	if ready > 0 {
		l.tail, l.tailFG = page.CommandKey(s, "questions", "send", 0, defaultSendKey), pal.TextDim
	}
	return l
}

func (p *Decisions) collecting(s page.Snapshot) string {
	if p.view != viewOffScreen {
		return ""
	}
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}); ok && rec.BoolProp("value") {
		return ""
	}
	return "Collecting is off (setting: Collect Questions From the Screen)."
}

func (p *Decisions) lookOf(e entry, s page.Snapshot) look {
	if _, drafted := p.drafts[e.rec.ID]; drafted {
		return look{mark: "●", tone: "focus"}
	}
	switch strings.ToLower(e.rec.StringProp("status")) {
	case "answered":
		return look{mark: "✓", tone: "emerald", dim: true}
	case "dismissed":
		return look{mark: "×", tone: "muted", dim: true}
	}
	if page.NewHere(e.rec, s) {
		return look{mark: "◆", tone: "magenta", strong: true}
	}
	return look{mark: "?", tone: "orange"}
}

func (p *Decisions) nothing(s page.Snapshot) string {
	switch {
	case s.Search() != "":
		return "No decision in this view has these words."
	case p.view == viewOpen:
		return "Nothing waits for you."
	case p.view == viewOffScreen:
		return "No line was read off a terminal."
	}
	return "Nothing here yet."
}

func (p *Decisions) hint(rec domain.Record, s page.Snapshot) string {
	cmdKey := func(cmd string, step int, fb string) string {
		return page.CommandKey(s, "questions", cmd, step, fb)
	}
	send := page.Hint("send", cmdKey("send", 0, defaultSendKey))
	if p.editing {
		return page.JoinHints(page.Hint("keep the note", "enter"), page.Hint("new line", "shift+enter"), send)
	}
	rest := page.JoinHints(
		page.Hint("pane", cmdKey("pane", 0, "v")),
		page.Hint("task", cmdKey("task", 0, "t k")),
		page.Hint("view", cmdKey("view", 0, "f")),
	)
	note := cmdKey("notes", 0, "a")
	next := page.Hint("next", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab"))
	esc := page.Hint("list", "esc")
	if !p.side.reading() {
		return page.JoinHints(
			page.Hint("decision", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("answer it", cmdKey("text", 0, "enter")),
			page.Hint("note", note),
			rest,
		)
	}
	down, up := cmdKey("move", 1, "j"), cmdKey("move", -1, "k")
	act := cmdKey("act", 0, "enter")
	if p.stop == stopText {
		scrollKeys := page.JoinKeys(" ", page.JoinKeys("/", down, up), cmdKey("scroll", 1, defaultScrollDown), cmdKey("scroll", -1, defaultScrollUp))
		return page.JoinHints(page.Hint("scroll", scrollKeys), page.Hint("options", act), esc, rest)
	}
	if n := len(options(rec)); n > 0 {
		pickKeys := page.JoinKeys(" or ", act, fmt.Sprintf("1-%d", min(9, n)))
		return page.JoinHints(page.Hint("move", down, up), page.Hint("pick", pickKeys), page.Hint("note", note), send, next, esc, rest)
	}
	return page.JoinHints(page.Hint("answer", note), send, next, esc, rest)
}

func (p *Decisions) Keep(s page.Snapshot) any {
	var drafts []value.Field
	addDraft := func(id string, picked []string, notes string) {
		list := make([]value.FieldValue, len(picked))
		for i, s := range picked {
			list[i] = value.TextOf(s)
		}
		drafts = append(drafts, value.Field{Name: id, Value: value.ObjectOf(value.Field{Name: "picked", Value: value.ListOf(list...)}, text("notes", notes))})
	}
	for id, d := range p.drafts {
		if p.editing && id == p.noted.ID {
			continue // it follows below, with what is typed now
		}
		addDraft(id, d.picked, d.notes)
	}
	own := []value.Field{text("view", p.view), text("stop", p.stop)}
	if p.editing {
		addDraft(p.noted.ID, p.answerOf(p.noted).picked, p.editor.String())
		own = append(own, value.Field{Name: "note", Value: value.ObjectOf(text("text", p.editor.String()), value.Field{Name: "caret", Value: value.IntOf(p.editor.Cursor())})})
	}
	if len(drafts) > 0 {
		own = append(own, value.Field{Name: "drafts", Value: value.ObjectOf(drafts...)})
	}
	return p.side.keep(s, own...)
}

func (p *Decisions) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		View, Stop string
		Drafts     map[string]struct {
			Picked []string
			Notes  string
		}
		Note *struct {
			Text  string
			Caret int
		}
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	for id, d := range k.Drafts {
		p.store(id, draft{picked: d.Picked, notes: d.Notes})
	}
	if slices.ContainsFunc(views, func(v struct{ id, label string }) bool { return v.id == k.View }) {
		p.view = k.View
	}
	if !p.side.resume(raw, s) {
		return
	}
	p.stop = k.Stop
	if e, ok := p.side.current(); ok && k.Note != nil {
		p.edit(e.rec)
		p.editor.Set(k.Note.Text)
		p.editor.SetCursor(k.Note.Caret)
	}
}

func status(t string) []page.Effect { return []page.Effect{page.Status{Text: t}} }
