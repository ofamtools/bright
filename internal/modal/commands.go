package modal

import (
	"strings"
	"unicode"
)

type motionFunc func(e *Editor, p Pos, a ask) (Pos, reach, bool)

// command is what a Binding names. It has one of motion, operator, object and run.
type command struct {
	about    string
	char     bool // it waits for one more character
	keepsAim bool // j and k still go for the same column after it
	motion   motionFunc
	operator func(e *Editor, s span, a ask)
	object   string
	around   bool
	run      func(e *Editor, a ask)
}

var commands map[string]command

func init() { // the dot runs commands, so the table can not be a plain value
	commands = map[string]command{}
	add := func(rows map[string]command) {
		for name, c := range rows {
			commands[name] = c
		}
	}
	var e *Editor // the tables are made without a text
	add(e.motionCommands())
	add(e.operatorCommands())
	add(e.editCommands())
	add(e.typeCommands())
	for object, about := range map[string]string{
		"word": "word", "WORD": "word up to the next space", "paragraph": "paragraph",
		`"`: `text in "quotes"`, "'": "text in 'quotes'", "`": "text in `quotes`",
		"(": "text in (brackets)", "[": "text in [brackets]", "{": "text in {brackets}",
	} {
		commands["object.in."+object] = command{about: "The " + about, object: object}
		commands["object.around."+object] = command{about: "The " + about + ", with what is around it", object: object, around: true}
	}
}

func (own *Editor) motionCommands() map[string]command {
	flat := func(about string, to func(e *Editor, p Pos, n int) Pos) command {
		return command{about: about, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) { return to(e, p, a.count), upTo, true }}
	}
	lines := func(about string, to func(e *Editor, p Pos, n int) int) command {
		return command{about: about, keepsAim: true, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			line := to(e, p, a.count)
			if a.pending && (line < 0 || line >= e.doc.count()) {
				return p, wholeLines, false
			}
			line = max(0, min(line, e.doc.count()-1))
			return Pos{line, min(e.aim, e.doc.size(line))}, wholeLines, true
		}}
	}
	toLine := func(about string, to func(e *Editor, a ask) int) command {
		return command{about: about, motion: func(e *Editor, _ Pos, a ask) (Pos, reach, bool) {
			line := max(0, min(to(e, a), e.doc.count()-1))
			return Pos{line, e.doc.firstInk(line)}, wholeLines, true
		}}
	}
	word := func(about string, big bool) command {
		return command{about: about, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			for i := range a.count {
				next := e.doc.nextWord(p, big)
				if a.pending && i == a.count-1 && next.Line > p.Line { // dw stays in its line
					next = Pos{p.Line, e.doc.size(p.Line)}
				}
				p = next
			}
			return p, upTo, true
		}}
	}
	each := func(about string, how reach, step func(d *document, p Pos) Pos) command {
		return command{about: about, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			for range min(a.count, 10000) {
				p = step(e.doc, p)
			}
			return p, how, true
		}}
	}
	find := func(about string, step int, till bool) command {
		return command{about: about, char: true, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			e.found = findAsk{char: a.char, step: step, till: till}
			return e.found.from(e.doc, p, a, 1, false)
		}}
	}
	again := func(about string, turn int) command {
		return command{about: about, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) { return e.found.from(e.doc, p, a, turn, true) }}
	}
	match := func(about string, step int, word bool) command {
		return command{about: about, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			if word && !e.searchWord() {
				return p, upTo, false
			}
			to, ok := e.nextMatch(p, step*a.count)
			return to, upTo, ok
		}}
	}
	return map[string]command{
		"move.left":  flat("Left", func(_ *Editor, p Pos, n int) Pos { return Pos{p.Line, max(0, p.Col-n)} }),
		"move.right": flat("Right", func(e *Editor, p Pos, n int) Pos { return Pos{p.Line, min(e.doc.size(p.Line), p.Col+n)} }),
		"move.down":  lines("Down", func(_ *Editor, p Pos, n int) int { return p.Line + n }),
		"move.up":    lines("Up", func(_ *Editor, p Pos, n int) int { return p.Line - n }),

		"move.line_down": toLine("To the first character of the next line", func(e *Editor, a ask) int { return e.cursor.Line + a.count }),
		"move.line_up":   toLine("To the first character of the line before", func(e *Editor, a ask) int { return e.cursor.Line - a.count }),

		"move.line_start": flat("To the start of the line", func(_ *Editor, p Pos, _ int) Pos { return Pos{p.Line, 0} }),
		"move.line_ink":   flat("To the first character of the line that is no space", func(e *Editor, p Pos, _ int) Pos { return Pos{p.Line, e.doc.firstInk(p.Line)} }),
		"move.line_end": {about: "To the end of the line", keepsAim: true, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
			line := min(p.Line+a.count-1, e.doc.count()-1)
			if !a.pending {
				e.aim = atEnd
			}
			return Pos{line, e.doc.size(line)}, upTo, true
		}},

		"move.word":      word("To the next word", false),
		"move.WORD":      word("To the next word after a space", true),
		"move.word_end":  each("To the end of the word", including, func(d *document, p Pos) Pos { return d.wordEnd(p, false) }),
		"move.WORD_end":  each("To the last character before a space", including, func(d *document, p Pos) Pos { return d.wordEnd(p, true) }),
		"move.word_back": each("Back to the start of a word", upTo, func(d *document, p Pos) Pos { return d.wordBack(p, false) }),
		"move.WORD_back": each("Back to a word after a space", upTo, func(d *document, p Pos) Pos { return d.wordBack(p, true) }),

		"move.first_line": toLine("To the first line, or to the line of the count", func(_ *Editor, a ask) int { return a.count - 1 }),
		"move.last_line": toLine("To the last line, or to the line of the count", func(e *Editor, a ask) int {
			if a.hasCount {
				return a.count - 1
			}
			return e.doc.count() - 1
		}),
		"move.paragraph":      each("To the next empty line", upTo, func(d *document, p Pos) Pos { return d.toBlank(p, 1) }),
		"move.paragraph_back": each("Back to an empty line", upTo, func(d *document, p Pos) Pos { return d.toBlank(p, -1) }),
		"move.partner": {about: "To the other bracket of the pair", motion: func(e *Editor, p Pos, _ ask) (Pos, reach, bool) {
			to, ok := e.doc.partner(p)
			return to, including, ok
		}},

		"move.find":         find("To the next place of a character in the line", 1, false),
		"move.find_back":    find("Back to a character in the line", -1, false),
		"move.till":         find("Up to a character in the line", 1, true),
		"move.till_back":    find("Back up to a character in the line", -1, true),
		"move.find_again":   again("Find the same character again", 1),
		"move.find_reverse": again("Find the same character again, the other way", -1),

		"move.match":           match("To the next match of the search", 1, false),
		"move.match_back":      match("Back to a match of the search", -1, false),
		"move.word_match":      match("Search the word under the cursor", 1, true),
		"move.word_match_back": match("Search the word under the cursor backwards", -1, true),

		"move.view_top":    toLine("To the top line of the view", func(e *Editor, _ ask) int { return e.top }),
		"move.view_middle": toLine("To the middle line of the view", func(e *Editor, _ ask) int { return e.top + (e.shown()-1)/2 }),
		"move.view_bottom": toLine("To the bottom line of the view", func(e *Editor, _ ask) int { return e.top + e.shown() - 1 }),
		"move.half_down":   own.scroll("Half a page down", 1, 2),
		"move.half_up":     own.scroll("Half a page up", -1, 2),
		"move.page_down":   own.scroll("A page down", 1, 1),
		"move.page_up":     own.scroll("A page up", -1, 1),
	}
}

// scroll moves the view along with the cursor, by a part of the page.
func (*Editor) scroll(about string, step, part int) command {
	return command{about: about, keepsAim: true, motion: func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
		by := step * a.count * max(1, e.height/part)
		line := max(0, min(p.Line+by, e.doc.count()-1))
		e.top = max(0, min(e.top+by, max(0, e.doc.count()-e.height)))
		return Pos{line, min(e.aim, e.doc.size(line))}, wholeLines, true
	}}
}

func (d *document) toBlank(p Pos, step int) Pos {
	line := d.paragraph(p.Line, step)
	if step > 0 && line == d.count()-1 && !d.blank(line) {
		return Pos{line, d.size(line)}
	}
	return Pos{line, 0}
}

// findAsk is the last f, F, t or T.
type findAsk struct {
	char rune
	step int
	till bool
}

// from goes to the character from p on. With again it does not stay on one that is beside p.
func (f findAsk) from(d *document, p Pos, a ask, turn int, again bool) (Pos, reach, bool) {
	if f.char == 0 {
		return p, upTo, false
	}
	to, ok := d.find(p, f.char, f.step*turn, a.count, f.till, again)
	if f.step*turn > 0 {
		return to, including, ok
	}
	return to, upTo, ok
}

func (*Editor) changeWord(big bool) motionFunc {
	return func(e *Editor, p Pos, a ask) (Pos, reach, bool) {
		for i := range a.count {
			if i == 0 && class(e.doc.at(Pos{p.Line, p.Col + 1}), big) != class(e.doc.at(p), big) {
				continue // the cursor is on the end of the word
			}
			p = e.doc.wordEnd(p, big)
		}
		return p, including, true
	}
}

func (*Editor) operatorCommands() map[string]command {
	onText := func(about string, change func(string) string) command {
		return command{about: about, operator: func(e *Editor, s span, _ ask) {
			e.doc.replace(s.from, s.to, change(e.doc.slice(s.from, s.to)))
			e.cursor = s.from
		}}
	}
	shift := func(about string, step int) command {
		return command{about: about, operator: func(e *Editor, s span, a ask) { e.shift(s.from.Line, s.to.Line, step*a.count) }}
	}
	return map[string]command{
		"operator.delete": {about: "Delete", operator: func(e *Editor, s span, _ ask) {
			e.store(s, false)
			e.cut(s)
		}},
		"operator.change": {about: "Delete and go on typing", operator: func(e *Editor, s span, _ ask) {
			e.store(s, false)
			if s.lines {
				s.from.Col = len([]rune(e.doc.indentOf(s.from.Line)))
			}
			e.doc.replace(s.from, s.to, "")
			e.cursor, e.mode = s.from, Insert
		}},
		"operator.yank": {about: "Copy", operator: func(e *Editor, s span, _ ask) {
			e.store(s, true)
			if !s.lines {
				e.cursor = s.from
			} else if s.from.Line < e.cursor.Line {
				e.cursor.Line = s.from.Line
			}
		}},
		"operator.indent":    shift("Move the lines to the right", 1),
		"operator.dedent":    shift("Move the lines to the left", -1),
		"operator.lower":     onText("Make small letters", strings.ToLower),
		"operator.upper":     onText("Make capital letters", strings.ToUpper),
		"operator.swap_case": onText("Swap small and capital letters", swapCase),
	}
}

func swapCase(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, s)
}

// cut takes a part out of the text. Whole lines go with their line end.
func (e *Editor) cut(s span) {
	if !s.lines {
		e.doc.replace(s.from, s.to, "")
		e.cursor = s.from
		e.aim = e.cursor.Col
		return
	}
	switch {
	case s.to.Line+1 < e.doc.count():
		e.doc.replace(s.from, Pos{s.to.Line + 1, 0}, "")
	case s.from.Line > 0:
		e.doc.replace(Pos{s.from.Line - 1, e.doc.size(s.from.Line - 1)}, s.to, "")
	default:
		e.doc.replace(s.from, s.to, "")
	}
	line := min(s.from.Line, e.doc.count()-1)
	e.cursor = Pos{line, e.doc.firstInk(line)}
	e.aim = e.cursor.Col
}

func (e *Editor) shift(from, to, steps int) {
	unit := e.opts.Indent
	width := 0
	for _, r := range unit {
		if r == '\t' {
			width += 4
		} else {
			width++
		}
	}
	for i := from; i <= to; i++ {
		if steps > 0 {
			if e.doc.size(i) > 0 {
				e.doc.replace(Pos{i, 0}, Pos{i, 0}, strings.Repeat(unit, steps))
			}
			continue
		}
		cols, drop := width*-steps, 0
		for _, r := range e.doc.line(i) {
			if cols <= 0 || r != ' ' && r != '\t' {
				break
			}
			if cols--; r == '\t' {
				cols -= 3
			}
			drop++
		}
		e.doc.replace(Pos{i, 0}, Pos{i, drop}, "")
	}
	e.cursor = Pos{from, e.doc.firstInk(from)}
	e.aim = e.cursor.Col
}
