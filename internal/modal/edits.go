package modal

import (
	"regexp"
	"strings"
	"unicode"
)

func (*Editor) editCommands() map[string]command {
	plain := func(about string, run func(e *Editor, a ask)) command { return command{about: about, run: run} }
	insert := func(about string, at func(e *Editor) Pos) command {
		return plain(about, func(e *Editor, _ ask) { e.cursor, e.mode = at(e), Insert })
	}
	// operate does what an operator does with a part of the line of the cursor.
	operate := func(about, operator string, part func(e *Editor, n int) span) command {
		return plain(about, func(e *Editor, a ask) { commands[operator].operator(e, part(e, a.count), ask{count: 1}) })
	}
	right := func(e *Editor, n int) span {
		return span{from: e.cursor, to: Pos{e.cursor.Line, min(e.cursor.Col+n, e.doc.size(e.cursor.Line))}}
	}
	rest := func(e *Editor, _ int) span {
		return span{from: e.cursor, to: Pos{e.cursor.Line, e.doc.size(e.cursor.Line)}}
	}
	lines := func(e *Editor, n int) span { return e.lineSpan(e.cursor.Line, e.cursor.Line+n-1) }
	visual := func(about string, mode Mode) command {
		return plain(about, func(e *Editor, _ ask) {
			switch {
			case e.mode == mode:
				e.remember()
				e.mode = Normal
			case e.Selecting():
				e.mode = mode
			default:
				e.mode, e.anchor = mode, e.cursor
			}
		})
	}
	view := func(about string, top func(e *Editor) int) command {
		return plain(about, func(e *Editor, _ ask) { e.top = max(0, top(e)) })
	}
	return map[string]command{
		"insert.here":       insert("Type before the cursor", func(e *Editor) Pos { return e.cursor }),
		"insert.after":      insert("Type after the cursor", func(e *Editor) Pos { return e.doc.clamp(Pos{e.cursor.Line, e.cursor.Col + 1}) }),
		"insert.line_ink":   insert("Type at the start of the line", func(e *Editor) Pos { return Pos{e.cursor.Line, len([]rune(e.doc.indentOf(e.cursor.Line)))} }),
		"insert.line_end":   insert("Type at the end of the line", func(e *Editor) Pos { return Pos{e.cursor.Line, e.doc.size(e.cursor.Line)} }),
		"insert.line_below": plain("Type in a new line below", func(e *Editor, _ ask) { e.openLine(1) }),
		"insert.line_above": plain("Type in a new line above", func(e *Editor, _ ask) { e.openLine(0) }),
		"insert.leave": plain("Back to normal", func(e *Editor, _ ask) {
			e.mode = Normal
			e.cursor.Col = max(0, e.cursor.Col-1)
			e.aim = e.cursor.Col
		}),

		"edit.delete_char": operate("Delete the character", "operator.delete", right),
		"edit.delete_char_back": operate("Delete the character before", "operator.delete", func(e *Editor, n int) span {
			return span{from: Pos{e.cursor.Line, max(0, e.cursor.Col-n)}, to: e.cursor}
		}),
		"edit.delete_to_end": operate("Delete to the end of the line", "operator.delete", rest),
		"edit.change_to_end": operate("Type in place of the rest of the line", "operator.change", rest),
		"edit.change_char":   operate("Type in place of the character", "operator.change", right),
		"edit.change_line":   operate("Type in place of the line", "operator.change", lines),
		"edit.yank_line":     operate("Copy the line", "operator.yank", lines),
		"edit.swap_case_char": plain("Swap a small and a capital letter", func(e *Editor, a ask) {
			s := right(e, a.count)
			e.cursor = e.doc.replace(s.from, s.to, swapCase(e.doc.slice(s.from, s.to)))
		}),
		"edit.replace_char": {about: "Put another character in its place", char: true, run: (*Editor).replaceChar},
		"edit.join":         plain("Join the next line to this one", (*Editor).join),
		"edit.put":          plain("Put what was copied after the cursor", func(e *Editor, a ask) { e.put(a.count, true) }),
		"edit.put_before":   plain("Put what was copied before the cursor", func(e *Editor, a ask) { e.put(a.count, false) }),
		"edit.undo":         plain("Take the last change back", func(e *Editor, a ask) { e.many(a.count, e.Undo, "Nothing to undo") }),
		"edit.redo":         plain("Do it after all", func(e *Editor, a ask) { e.many(a.count, e.Redo, "Nothing to redo") }),
		"edit.again":        plain("Do the last change again", (*Editor).repeat),

		"visual.chars": visual("Select characters", Visual),
		"visual.lines": visual("Select lines", VisualLines),
		"visual.leave": plain("Back to normal", func(e *Editor, _ ask) { e.remember(); e.mode = Normal }),
		"visual.other_end": plain("Go to the other end of the selection", func(e *Editor, _ ask) {
			e.anchor, e.cursor = e.cursor, e.anchor
		}),
		"visual.again": plain("Select the same as before", func(e *Editor, _ ask) {
			if e.before.mode != "" {
				e.mode, e.anchor, e.cursor = e.before.mode, e.doc.clamp(e.before.anchor), e.doc.clamp(e.before.cursor)
			}
		}),

		"view.center": view("Show the line of the cursor in the middle", func(e *Editor) int { return e.cursor.Line - e.height/2 }),
		"view.top":    view("Show the line of the cursor at the top", func(e *Editor) int { return e.cursor.Line }),
		"view.bottom": view("Show the line of the cursor at the bottom", func(e *Editor) int { return e.cursor.Line - e.height + 1 }),

		"register.choose": {about: "Use the register of the next letter", char: true},
		"mark.set":        {about: "Mark this place with a letter", char: true, run: func(e *Editor, a ask) { e.marks[a.char] = e.cursor }},
		"mark.go": {about: "Go to the line of a mark", char: true, run: func(e *Editor, a ask) {
			if p, ok := e.marks[a.char]; ok {
				e.Go(Pos{p.Line, e.doc.firstInk(min(p.Line, e.doc.count()-1))})
			} else {
				e.say("No mark "+string(a.char), true)
			}
		}},
	}
}

func (e *Editor) many(n int, step func() bool, none string) {
	for i := range n {
		if !step() {
			if i == 0 {
				e.say(none, false)
			}
			return
		}
	}
}

func (e *Editor) replaceChar(a ask) {
	put := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return a.char
		}, s)
	}
	if e.Selecting() {
		s := e.selected()
		e.remember()
		e.mode = Normal
		e.doc.replace(s.from, s.to, put(e.doc.slice(s.from, s.to)))
		e.cursor = s.from
		return
	}
	to := Pos{e.cursor.Line, e.cursor.Col + a.count}
	if to.Col > e.doc.size(to.Line) {
		return
	}
	e.doc.replace(e.cursor, to, put(e.doc.slice(e.cursor, to)))
	e.cursor.Col = to.Col - 1
}

func (e *Editor) join(a ask) {
	from, n := e.cursor.Line, max(1, a.count-1)
	if e.Selecting() {
		s := e.selected()
		from, n = s.from.Line, max(1, s.to.Line-s.from.Line)
		e.remember()
		e.mode = Normal
	}
	for range n {
		if from+1 >= e.doc.count() {
			break
		}
		end := Pos{from, e.doc.size(from)}
		next := strings.TrimLeft(string(e.doc.line(from+1)), " \t")
		gap := " "
		if next == "" || end.Col == 0 || unicode.IsSpace(e.doc.at(Pos{from, end.Col - 1})) || strings.HasPrefix(next, ")") {
			gap = ""
		}
		e.doc.replace(end, Pos{from + 1, e.doc.size(from + 1)}, gap+next)
		e.cursor = end
	}
	e.aim = e.cursor.Col
}

func (e *Editor) put(count int, after bool) {
	v := e.clips.get(e.typed.into())
	if v.text == "" && !v.lines {
		e.say("Nothing was copied", false)
		return
	}
	if e.Selecting() {
		s := e.selected()
		e.remember()
		e.mode = Normal
		old := clip{text: e.doc.slice(s.from, s.to), lines: s.lines}
		text := strings.Repeat(v.text, count)
		if v.lines && !s.lines {
			text = "\n" + v.text + "\n"
		}
		e.doc.replace(s.from, s.to, text)
		e.clips.set(0, old)
		e.cursor = s.from
		return
	}
	if v.lines {
		text := strings.Repeat("\n"+v.text, count)
		line := e.cursor.Line
		if after {
			end := Pos{line, e.doc.size(line)}
			e.doc.replace(end, end, text)
			line++
		} else {
			e.doc.replace(Pos{line, 0}, Pos{line, 0}, text[1:]+"\n")
		}
		e.cursor = Pos{line, e.doc.firstInk(line)}
		e.aim = e.cursor.Col
		return
	}
	at := e.cursor
	if after {
		at = e.doc.clamp(Pos{at.Line, at.Col + 1})
	}
	end := e.doc.replace(at, at, strings.Repeat(v.text, count))
	if e.cursor = at; end.Line == at.Line {
		e.cursor.Col = max(0, end.Col-1)
	}
	e.aim = e.cursor.Col
}

func (e *Editor) repeat(a ask) {
	if len(e.again) == 0 || e.replaying {
		return
	}
	e.forget()
	e.replaying = true
	for range min(a.count, 1000) {
		for _, in := range e.again {
			e.feed(in)
			e.stand()
		}
	}
	e.replaying, e.notARepeat = false, true
}

func (e *Editor) openLine(below int) {
	line, text := e.cursor.Line, ""
	if e.opts.KeepIndent {
		text = e.doc.indentOf(line)
	}
	if below > 0 {
		text = e.listMark(line, text)
		end := Pos{line, e.doc.size(line)}
		e.doc.replace(end, end, "\n"+text)
	} else {
		e.doc.replace(Pos{line, 0}, Pos{line, 0}, text+"\n")
	}
	e.cursor, e.mode = Pos{line + below, len([]rune(text))}, Insert
	e.aim = e.cursor.Col
}

var listItem = regexp.MustCompile(`^(\s*)([-*+]|(\d+)([.)]))( \[[ xX]\])? +`)

// listMark is what the line after an item of a Markdown list starts with.
func (e *Editor) listMark(line int, otherwise string) string {
	if !e.opts.KeepLists {
		return otherwise
	}
	m := listItem.FindStringSubmatch(string(e.doc.line(line)))
	if m == nil {
		return otherwise
	}
	mark := m[2]
	if m[3] != "" {
		mark = nextNumber(m[3]) + m[4]
	}
	if m[5] != "" {
		mark += " [ ]"
	}
	return m[1] + mark + " "
}
