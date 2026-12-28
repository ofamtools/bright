package modal

import (
	"cmp"
	"unicode"
	"unicode/utf8"
)

// Key is one key press. Name is "a", "G", "enter", "esc", "space" or "ctrl+r", and Rune the
// character that it types, if it types one.
type Key struct {
	Name string
	Rune rune
}

func (k Key) char() rune {
	switch {
	case k.Rune != 0:
		return k.Rune
	case k.Name == "space", k.Name == "shift+space":
		return ' '
	case k.Name == "tab":
		return '\t'
	case utf8.RuneCountInString(k.Name) == 1:
		r, _ := utf8.DecodeRuneInString(k.Name)
		return r
	}
	return 0
}

// Mode is what keys mean now.
type Mode string

const (
	Normal      Mode = "normal"
	Insert      Mode = "insert"
	Visual      Mode = "visual"
	VisualLines Mode = "visual lines"
)

// EventKind says what an Event is about.
type EventKind string

const (
	Yanked  EventKind = "yanked"  // Text was copied, to Register
	Message EventKind = "message" // Text is for the user; Failed says that it is an error
	Write   EventKind = "write"   // :w, to the file Text if it is not empty
	Quit    EventKind = "quit"    // :q, and :wq after a Write. Force is the ! of :q!
	Reload  EventKind = "reload"  // :e, or :e! with Force
	Unknown EventKind = "unknown" // Text is a command line that the editor does not know
)

// Event is something for the host to do.
type Event struct {
	Kind     EventKind
	Text     string
	Register rune
	Failed   bool
	Force    bool
}

// Outcome is what came of a call. Unused are the keys that mean nothing here, in order.
type Outcome struct {
	Events []Event
	Unused []Key
}

// Options are the choices of a host. The zero value is a plain Vim.
type Options struct {
	Bindings   []Binding // added to DefaultBindings; the same keys replace a row
	Indent     string    // what tab and > put in, "\t" if empty
	KeepIndent bool      // a new line starts below the one before it
	KeepLists  bool      // a new line goes on with a Markdown list
}

// input is something that was typed, to do it again.
type input struct {
	key  Key
	text string
	back int // characters before the cursor that text replaces
	op   string
}

// Editor is one text with one cursor.
type Editor struct {
	doc    *document
	keys   *keyTable
	clips  *clipboard
	opts   Options
	mode   Mode
	cursor Pos
	aim    int // the column that j and k go for
	anchor Pos // the other end of the selection
	before struct {
		mode           Mode
		anchor, cursor Pos
	}
	marks map[rune]Pos

	typed      prefix
	heard      []input // since the editor was idle
	again      []input // the last change
	replaying  bool
	notARepeat bool // undo is not what . does again
	wasAt      int  // the revision when the editor was idle

	found  findAsk
	search *search
	top    int
	height int
	out    Outcome
}

// New makes an Editor with the cursor on the first character.
func New(text string, opts Options) *Editor {
	opts.Indent = cmp.Or(opts.Indent, "\t")
	return &Editor{
		doc: newDocument(text), keys: newKeyTable(opts.Bindings), clips: newClipboard(), opts: opts,
		mode: Normal, marks: map[rune]Pos{}, search: &search{}, height: 24,
	}
}

// Bind changes the keys: those of DefaultBindings with these on top.
func (e *Editor) Bind(extra []Binding) { e.keys = newKeyTable(extra) }

func (e *Editor) Text() string       { return e.doc.string() }
func (e *Editor) Mode() Mode         { return e.mode }
func (e *Editor) Cursor() Pos        { return e.cursor }
func (e *Editor) Lines() int         { return e.doc.count() }
func (e *Editor) Line(i int) string  { return string(e.doc.line(i)) }
func (e *Editor) LineLen(i int) int  { return e.doc.size(i) }
func (e *Editor) Offset(p Pos) int   { return e.doc.offset(p) }
func (e *Editor) At(offset int) Pos  { return e.doc.pos(offset) }
func (e *Editor) Selecting() bool    { return e.mode == Visual || e.mode == VisualLines }
func (e *Editor) Clip(r rune) string { return e.clips.get(r).text }

// Revision names the content. Undo brings back the number that the content had, so a host can
// keep the number of what it saved and compare.
func (e *Editor) Revision() int { return e.doc.rev() }

// Typed is the unfinished command, such as 2d.
func (e *Editor) Typed() string {
	return e.typed.String()
}

// Selection is the selected text, up to but without its end.
func (e *Editor) Selection() (from, to Pos, ok bool) {
	if !e.Selecting() {
		return Pos{}, Pos{}, false
	}
	s := e.selected()
	return s.from, s.to, true
}

func (e *Editor) selected() span {
	a, b := e.anchor, e.cursor
	if b.Before(a) {
		a, b = b, a
	}
	if e.mode == VisualLines {
		return span{from: Pos{a.Line, 0}, to: Pos{b.Line, e.doc.size(b.Line)}, lines: true}
	}
	return span{from: a, to: e.doc.clamp(Pos{b.Line, b.Col + 1})}
}

// Go moves the cursor.
func (e *Editor) Go(p Pos) {
	e.cursor = e.doc.clamp(p)
	e.aim = e.cursor.Col
	e.stand()
}

// Put keeps a text in a register, where p and P find it.
func (e *Editor) Put(register rune, text string) {
	e.clips.set(register, clip{text: text})
}

// Edit changes the text at several places at once, as one undo step. The edits count from the
// text as it is now and must not overlap. The cursor stays on the text it was on.
func (e *Editor) Edit(edits ...Edit) {
	if len(edits) == 0 {
		return
	}
	at := e.doc.offset(e.cursor)
	alone := e.doc.begin(e.cursor)
	for _, ed := range byStart(edits) { // the last one first, so that the others keep their place
		ed = e.doc.fit(ed)
		from, to := e.doc.pos(ed.Start), e.doc.pos(ed.End)
		e.doc.replace(from, to, ed.Text)
		switch {
		case at >= ed.End:
			at += len(ed.Text) - (ed.End - ed.Start)
		case at > ed.Start:
			at = ed.Start
		}
	}
	e.cursor = e.doc.pos(at)
	if alone {
		e.doc.commit(e.cursor)
		e.wasAt = e.doc.rev()
	}
	e.aim = e.cursor.Col
	e.stand()
}

// Undo and Redo are u and ctrl+r for a host that has other ways to say it.
func (e *Editor) Undo() bool { return e.travel(e.doc.undo) }
func (e *Editor) Redo() bool { return e.travel(e.doc.redo) }

func (e *Editor) travel(step func() (Pos, bool)) bool {
	e.doc.commit(e.cursor)
	p, ok := step()
	if ok {
		e.cursor = e.doc.clamp(p)
		e.aim = e.cursor.Col
	}
	e.notARepeat = true
	e.stand()
	return ok
}

// Press is one key.
func (e *Editor) Press(k Key) Outcome { return e.take(input{key: k}) }

// Type is text that goes in as it is, such as a paste. Outside of insert it goes in before the
// cursor.
func (e *Editor) Type(text string) Outcome { return e.take(input{text: text}) }

// Replace puts text in place of the back characters before the cursor, on its line. It belongs
// to the change that is being typed, so one undo takes back all of it.
func (e *Editor) Replace(back int, text string) Outcome { return e.take(input{back: back, text: text}) }

// Readline does a line editing operation by its name: start, end, left, right, word-left,
// word-right, backspace, delete, kill-word, kill-next, kill-start, kill-end, yank, transpose,
// undo, newline, tab, previous or next.
func (e *Editor) Readline(op string) Outcome { return e.take(input{op: op}) }

func (e *Editor) take(in input) Outcome {
	e.out = Outcome{}
	e.doc.begin(e.cursor)
	if !e.replaying {
		e.heard = append(e.heard, in)
	}
	e.feed(in)
	if e.idle() {
		e.rest()
	}
	e.stand()
	return e.out
}

func (e *Editor) feed(in input) {
	switch {
	case in.op != "":
		e.readline(in.op)
	case in.text != "" || in.back > 0:
		from := Pos{e.cursor.Line, max(0, e.cursor.Col-in.back)}
		e.cursor = e.doc.replace(from, e.cursor, in.text)
		e.aim = e.cursor.Col
	case e.mode == Insert:
		e.insertKey(in.key)
	default:
		e.commandKey(in.key)
	}
}

func (e *Editor) idle() bool { return e.mode == Normal && e.typed.empty() }

// rest closes the undo step, and remembers the command for the dot if it changed something.
func (e *Editor) rest() {
	e.doc.commit(e.cursor)
	if e.replaying {
		return
	}
	if e.doc.rev() != e.wasAt && !e.notARepeat {
		e.again = e.heard
	}
	e.heard, e.notARepeat, e.wasAt = nil, false, e.doc.rev()
}

// stand puts the cursor where the mode lets it be.
func (e *Editor) stand() {
	e.cursor = e.doc.clamp(e.cursor)
	if e.mode == Normal {
		e.cursor.Col = max(0, min(e.cursor.Col, e.doc.size(e.cursor.Line)-1))
	}
	if e.Selecting() {
		e.anchor = e.doc.clamp(e.anchor)
	}
}

func (e *Editor) insertKey(k Key) {
	if name, _ := e.keys.find([]string{"insert"}, k.Name); name != "" {
		commands[name].run(e, ask{count: 1})
		return
	}
	r := k.char()
	if r == 0 || !unicode.IsPrint(r) && r != '\t' {
		e.out.Unused = append(e.out.Unused, k)
		return
	}
	e.cursor = e.doc.replace(e.cursor, e.cursor, string(r))
	e.aim = e.cursor.Col
}

func (e *Editor) modes() []string {
	switch {
	case e.typed.waiting() != "":
		return []string{"object", "motion"}
	case e.Selecting():
		return []string{"visual", "object", "motion"}
	}
	return []string{"normal", "motion"}
}

func (e *Editor) commandKey(k Key) {
	if name := e.typed.waited(); name != "" {
		if r := k.char(); r != 0 {
			e.run(name, r)
		} else {
			e.forget()
		}
		return
	}
	if e.typed.digit(k.Name) {
		return
	}
	operator := e.typed.waiting()
	if k.Name == "esc" && (operator != "" || !e.Selecting() && !e.typed.fresh()) {
		e.forget()
		return
	}
	keys := e.typed.add(k)
	if e.typed.twice(keys) {
		e.operateLines()
		return
	}
	name, more := e.keys.find(e.modes(), keys)
	switch {
	case name != "" && commands[name].char:
		e.typed.waitFor(name)
	case name != "":
		e.run(name, 0)
	case !more:
		if operator == "" {
			e.out.Unused = append(e.out.Unused, e.typed.typed()...)
		}
		e.forget()
	}
}

func (e *Editor) forget() { e.typed.clear() }

func (e *Editor) run(name string, char rune) {
	c, ok := commands[name]
	if !ok {
		e.forget()
		e.say("There is no command "+name, true)
		return
	}
	a := e.typed.ask(char)
	switch {
	case c.motion != nil:
		e.move(name, c.motion, a)
	case c.object != "":
		e.choose(c)
	case c.operator != nil:
		if e.Selecting() {
			s := e.selected()
			e.remember()
			e.mode = Normal
			c.operator(e, s, a)
			break
		}
		e.typed.operate(name)
		return
	case name == "register.choose":
		e.typed.choose(char)
		return
	default:
		c.run(e, a)
	}
	e.forget()
}

func (e *Editor) move(name string, motion motionFunc, a ask) {
	op := e.typed.waiting()
	if op == "operator.change" && (name == "move.word" || name == "move.WORD") && class(e.doc.at(e.cursor), false) != 0 {
		motion = e.changeWord(name == "move.WORD") // cw leaves the space after the word
	}
	to, how, ok := motion(e, e.cursor, a)
	if !ok {
		return
	}
	if op == "" {
		e.cursor = e.doc.clamp(to)
		if !commands[name].keepsAim {
			e.aim = e.cursor.Col
		}
		return
	}
	commands[op].operator(e, e.between(e.cursor, to, how), a)
}

// between is what an operator works on when a motion goes from a to b.
func (e *Editor) between(a, b Pos, how reach) span {
	if b.Before(a) {
		a, b = b, a
	}
	switch {
	case how == wholeLines:
		return e.lineSpan(a.Line, b.Line)
	case how == including:
		b.Col++
	case b.Line > a.Line && b.Col == 0: // as Vim: up to the start of a line is up to the end before it
		b = Pos{b.Line - 1, e.doc.size(b.Line - 1)}
		if a.Col <= e.doc.firstInk(a.Line) {
			return e.lineSpan(a.Line, b.Line)
		}
	}
	return span{from: a, to: e.doc.clamp(b)}
}

func (e *Editor) lineSpan(a, b int) span {
	b = min(b, e.doc.count()-1)
	return span{from: Pos{a, 0}, to: Pos{b, e.doc.size(b)}, lines: true}
}

func (e *Editor) operateLines() {
	n := e.typed.ask(0).count
	commands[e.typed.waiting()].operator(e, e.lineSpan(e.cursor.Line, e.cursor.Line+n-1), ask{count: 1})
	e.forget()
}

func (e *Editor) choose(c command) {
	s, ok := e.doc.object(e.cursor, c.object, c.around)
	if !ok {
		return
	}
	if op := e.typed.waiting(); op != "" {
		commands[op].operator(e, s, ask{count: 1})
		return
	}
	e.anchor, e.cursor = s.from, Pos{s.to.Line, max(0, s.to.Col-1)}
	if s.lines {
		e.mode = VisualLines
	}
}

func (e *Editor) say(text string, failed bool) {
	e.out.Events = append(e.out.Events, Event{Kind: Message, Text: text, Failed: failed})
}

func (e *Editor) remember() {
	e.before.mode, e.before.anchor, e.before.cursor = e.mode, e.anchor, e.cursor
}
