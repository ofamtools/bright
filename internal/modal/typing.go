package modal

import (
	"strconv"
	"strings"
)

func nextNumber(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	return strconv.Itoa(n + 1)
}

// typeCommands are the line editing operations, for keys in insert.
func (*Editor) typeCommands() map[string]command {
	out := map[string]command{}
	for op, about := range map[string]string{
		"start": "To the start of the line", "end": "To the end of the line",
		"left": "Left", "right": "Right", "word-left": "Back a word", "word-right": "On a word",
		"backspace": "Delete the character before", "delete": "Delete the character",
		"kill-word": "Cut the word before", "kill-next": "Cut the next word",
		"kill-start": "Cut to the start of the line", "kill-end": "Cut to the end of the line",
		"yank": "Put what was cut", "transpose": "Swap the two characters before", "undo": "Take the last change back",
		"newline": "New line", "tab": "Indent", "previous": "Up", "next": "Down",
	} {
		out["type."+op] = command{about: about, run: func(e *Editor, _ ask) { e.readline(op) }}
	}
	return out
}

func (e *Editor) readline(op string) {
	d, p := e.doc, e.cursor
	size := d.size(p.Line)
	kill := func(a, b Pos) {
		if text := d.slice(a, b); text != "" {
			e.clips.set('-', clip{text: text})
			d.replace(a, b, "")
			e.cursor = a
		}
	}
	keepAim := false
	switch op {
	case "start":
		e.cursor.Col = 0
	case "end":
		e.cursor.Col = size
	case "left":
		if q, ok := d.walk(p, -1); ok {
			e.cursor = q
		}
	case "right":
		if q, ok := d.walk(p, 1); ok {
			e.cursor = q
		}
	case "word-left":
		e.cursor = d.wordBefore(p)
	case "word-right":
		e.cursor = d.wordAfter(p)
	case "backspace":
		if q, ok := d.walk(p, -1); ok {
			d.replace(q, p, "")
			e.cursor = q
		}
	case "delete":
		if q, ok := d.walk(p, 1); ok {
			d.replace(p, q, "")
		}
	case "kill-word":
		kill(d.wordBefore(p), p)
	case "kill-next":
		kill(p, d.wordAfter(p))
	case "kill-start":
		kill(Pos{p.Line, 0}, p)
	case "kill-end":
		end := Pos{p.Line, size}
		if p.Col >= size {
			end, _ = d.walk(p, 1)
		}
		kill(p, end)
	case "yank":
		e.cursor = d.replace(p, p, e.clips.get('-').text)
	case "transpose":
		if size >= 2 && p.Col > 0 {
			at := Pos{p.Line, min(p.Col, size-1) - 1}
			two := d.line(p.Line)[at.Col : at.Col+2]
			e.cursor = d.replace(at, Pos{p.Line, at.Col + 2}, string([]rune{two[1], two[0]}))
		}
	case "undo":
		e.Undo()
		d.begin(e.cursor)
	case "newline":
		e.newline()
	case "tab":
		e.cursor = d.replace(p, p, e.opts.Indent)
	case "previous", "next":
		step := 1
		if op == "previous" {
			step = -1
		}
		if line := p.Line + step; line >= 0 && line < d.count() {
			e.cursor = Pos{line, min(e.aim, d.size(line))}
		}
		keepAim = true
	default:
		e.say("There is no operation "+op, true)
	}
	if !keepAim {
		e.aim = e.cursor.Col
	}
}

func (e *Editor) newline() {
	p, text := e.cursor, ""
	if e.opts.KeepIndent {
		text = string([]rune(e.doc.indentOf(p.Line))[:min(p.Col, len([]rune(e.doc.indentOf(p.Line))))])
	}
	if p.Col > 0 {
		mark := e.listMark(p.Line, "")
		line := string(e.doc.line(p.Line))
		if mark != "" && listItem.FindString(line+" ") == line+" " || mark != "" && strings.TrimSpace(line) == strings.TrimSpace(listItem.FindString(line)) {
			e.cursor = e.doc.replace(Pos{p.Line, 0}, Pos{p.Line, e.doc.size(p.Line)}, "") // enter on an empty item ends the list
			return
		}
		if mark != "" {
			text = mark
		}
	}
	e.cursor = e.doc.replace(p, p, "\n"+text)
}

// wordBefore and wordAfter go by words as a shell does, and over the line end.
func (d *document) wordBefore(p Pos) Pos {
	if p.Col == 0 {
		q, _ := d.walk(p, -1)
		return q
	}
	for p.Col > 0 && class(d.at(Pos{p.Line, p.Col - 1}), false) != 2 {
		p.Col--
	}
	for p.Col > 0 && class(d.at(Pos{p.Line, p.Col - 1}), false) == 2 {
		p.Col--
	}
	return p
}

func (d *document) wordAfter(p Pos) Pos {
	size := d.size(p.Line)
	if p.Col >= size {
		q, _ := d.walk(p, 1)
		return q
	}
	for p.Col < size && class(d.at(p), false) != 2 {
		p.Col++
	}
	for p.Col < size && class(d.at(p), false) == 2 {
		p.Col++
	}
	return p
}
