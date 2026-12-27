package modal

import (
	"strings"
	"unicode"
)

// reach is how an operator uses a motion: up to its end, with the character at its end, or
// with all the lines from start to end.
type reach int

const (
	upTo reach = iota
	including
	wholeLines
)

// atEnd is the column that j and k aim for after $.
const atEnd = 1 << 30

type ask struct {
	count    int // 1 without one
	hasCount bool
	char     rune
	pending  bool // an operator waits for this motion
}

// class sorts characters into words. With big, everything between spaces is one word.
func class(r rune, big bool) int {
	switch {
	case r == 0 || unicode.IsSpace(r):
		return 0
	case big || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 2
	default:
		return 1
	}
}

func (d *document) nextWord(p Pos, big bool) Pos {
	if c := class(d.at(p), big); c != 0 {
		for p.Col < d.size(p.Line) && class(d.at(p), big) == c {
			p.Col++
		}
	}
	for {
		if p.Col >= d.size(p.Line) {
			if p.Line == d.count()-1 {
				return p
			}
			p = Pos{p.Line + 1, 0}
			if d.size(p.Line) == 0 {
				return p
			}
			continue
		}
		if class(d.at(p), big) != 0 {
			return p
		}
		p.Col++
	}
}

func (d *document) wordEnd(p Pos, big bool) Pos {
	p.Col++
	for class(d.at(p), big) == 0 {
		if p.Col < d.size(p.Line) {
			p.Col++
			continue
		}
		if p.Line == d.count()-1 {
			return Pos{p.Line, max(0, d.size(p.Line)-1)}
		}
		p = Pos{p.Line + 1, 0}
	}
	c := class(d.at(p), big)
	for p.Col+1 < d.size(p.Line) && class(d.at(Pos{p.Line, p.Col + 1}), big) == c {
		p.Col++
	}
	return p
}

func (d *document) wordBack(p Pos, big bool) Pos {
	for {
		if p.Col == 0 {
			if p.Line == 0 {
				return p
			}
			p = Pos{p.Line - 1, d.size(p.Line - 1)}
			if p.Col == 0 {
				return p
			}
			continue
		}
		p.Col--
		if class(d.at(p), big) != 0 {
			break
		}
	}
	c := class(d.at(p), big)
	for p.Col > 0 && class(d.at(Pos{p.Line, p.Col - 1}), big) == c {
		p.Col--
	}
	return p
}

func (d *document) firstInk(line int) int {
	for i, r := range d.line(line) {
		if !unicode.IsSpace(r) {
			return i
		}
	}
	return max(0, d.size(line)-1)
}

func (d *document) indentOf(line int) string {
	text := string(d.line(line))
	return text[:len(text)-len(strings.TrimLeft(text, " \t"))]
}

func (d *document) blank(line int) bool {
	return strings.TrimSpace(string(d.line(line))) == ""
}

func (d *document) paragraph(line, step int) int {
	for line+step >= 0 && line+step < d.count() && d.blank(line) {
		line += step
	}
	for line+step >= 0 && line+step < d.count() {
		line += step
		if d.blank(line) {
			break
		}
	}
	return line
}

// find looks in the line for char, the count-th from p. With till it stops before it, and
// again makes it leave the one it stopped before last time.
func (d *document) find(p Pos, char rune, step, count int, till, again bool) (Pos, bool) {
	line, at := d.line(p.Line), p.Col
	if till && again {
		at += step
	}
	for i := at + step; i >= 0 && i < len(line); i += step {
		if line[i] != char {
			continue
		}
		if count--; count == 0 {
			if till {
				i -= step
			}
			return Pos{p.Line, i}, true
		}
	}
	return p, false
}

const openers, closers = "([{", ")]}"

// partner finds the bracket that belongs to the first one at or after p in its line.
func (d *document) partner(p Pos) (Pos, bool) {
	for ; p.Col < d.size(p.Line); p.Col++ {
		if i := strings.IndexRune(openers, d.at(p)); i >= 0 {
			return d.balance(p, rune(openers[i]), rune(closers[i]), 1)
		}
		if i := strings.IndexRune(closers, d.at(p)); i >= 0 {
			return d.balance(p, rune(closers[i]), rune(openers[i]), -1)
		}
	}
	return p, false
}

// balance walks from the bracket at p to the one that closes it.
func (d *document) balance(p Pos, own, other rune, step int) (Pos, bool) {
	depth := 0
	for {
		switch d.at(p) {
		case own:
			depth++
		case other:
			if depth--; depth == 0 {
				return p, true
			}
		}
		next, ok := d.walk(p, step)
		if !ok {
			return p, false
		}
		p = next
	}
}

// walk is the next or previous place, from line to line.
func (d *document) walk(p Pos, step int) (Pos, bool) {
	p.Col += step
	switch {
	case p.Col < 0:
		if p.Line == 0 {
			return p, false
		}
		return Pos{p.Line - 1, d.size(p.Line - 1)}, true
	case p.Col > d.size(p.Line):
		if p.Line == d.count()-1 {
			return p, false
		}
		return Pos{p.Line + 1, 0}, true
	}
	return p, true
}
