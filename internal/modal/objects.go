package modal

import "strings"

// span is a part of the text up to but without To. Lines means whole lines.
type span struct {
	from, to Pos
	lines    bool
}

func (d *document) wordObject(p Pos, big, around bool) (span, bool) {
	size := d.size(p.Line)
	if size == 0 {
		return span{}, false
	}
	p.Col = min(p.Col, size-1)
	is := func(col int) int { return class(d.at(Pos{p.Line, col}), big) }
	run := func(col int) (int, int) {
		a, b, c := col, col+1, is(col)
		for a > 0 && is(a-1) == c {
			a--
		}
		for b < size && is(b) == c {
			b++
		}
		return a, b
	}
	a, b := run(p.Col)
	if around {
		switch {
		case b < size && (is(b) == 0) != (is(a) == 0):
			_, b = run(b)
		case a > 0 && is(a-1) == 0:
			a, _ = run(a - 1)
		}
	}
	return span{from: Pos{p.Line, a}, to: Pos{p.Line, b}}, true
}

func (d *document) quoteObject(p Pos, quote rune, around bool) (span, bool) {
	line := d.line(p.Line)
	open := -1
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' {
			i++
			continue
		}
		if line[i] != quote {
			continue
		}
		if open < 0 {
			open = i
			continue
		}
		if p.Col <= i {
			if around {
				return span{from: Pos{p.Line, open}, to: Pos{p.Line, i + 1}}, true
			}
			return span{from: Pos{p.Line, open + 1}, to: Pos{p.Line, i}}, true
		}
		open = -1
	}
	return span{}, false
}

func (d *document) bracketObject(p Pos, opener, closer rune, around bool) (span, bool) {
	start, depth := p, 0
	for d.at(start) != opener || depth > 0 {
		switch d.at(start) {
		case opener:
			depth--
		case closer:
			if start != p { // on the closing bracket itself means its own pair
				depth++
			}
		}
		next, ok := d.walk(start, -1)
		if !ok {
			return span{}, false
		}
		start = next
	}
	end, ok := d.balance(start, opener, closer, 1)
	if !ok {
		return span{}, false
	}
	if around {
		return span{from: start, to: Pos{end.Line, end.Col + 1}}, true
	}
	return span{from: Pos{start.Line, start.Col + 1}, to: end}, true
}

func (d *document) paragraphObject(p Pos, around bool) (span, bool) {
	a, b, blank := p.Line, p.Line, d.blank(p.Line)
	for a > 0 && d.blank(a-1) == blank {
		a--
	}
	for b+1 < d.count() && d.blank(b+1) == blank {
		b++
	}
	if around {
		for b+1 < d.count() && d.blank(b+1) != blank {
			b++
		}
	}
	return span{from: Pos{a, 0}, to: Pos{b, d.size(b)}, lines: true}, true
}

// object finds a text object by its letter, as in the w of "ciw".
func (d *document) object(p Pos, name string, around bool) (span, bool) {
	switch name {
	case "word", "WORD":
		return d.wordObject(p, name == "WORD", around)
	case "paragraph":
		return d.paragraphObject(p, around)
	case `"`, "'", "`":
		return d.quoteObject(p, rune(name[0]), around)
	}
	if i := strings.Index(openers, name); i >= 0 && len(name) == 1 {
		return d.bracketObject(p, rune(openers[i]), rune(closers[i]), around)
	}
	return span{}, false
}
