package modal

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	rangePart  = regexp.MustCompile(`^(%|'<,'>|(\d+|\.|\$)(?:,(\d+|\.|\$))?)`)
	writeQuit  = regexp.MustCompile(`^(w|write|wq|x|q|quit|e|edit)(!)?(?:\s+(.+))?$`)
	groupInNew = regexp.MustCompile(`\\(\d)`)
)

// Execute runs a command line, without its colon: a line number, s/old/new/g, d, y, or one of w,
// wq, x, q and e, which come back as events for the host. All take a range where it means
// something: 3, 2,5, %, . and $.
func (e *Editor) Execute(line string) Outcome {
	e.out = Outcome{}
	line = strings.TrimSpace(line)
	if line == "" {
		return e.out
	}
	if m := writeQuit.FindStringSubmatch(line); m != nil {
		e.fileCommand(m[1], m[2] == "!", m[3])
		return e.out
	}
	from, to, given := e.cursor.Line, e.cursor.Line, false
	rest := line
	if m := rangePart.FindStringSubmatch(line); m != nil {
		given, rest = true, strings.TrimSpace(line[len(m[0]):])
		switch m[0] {
		case "%":
			from, to = 0, e.doc.count()-1
		case "'<,'>":
			from, to = min(e.before.anchor.Line, e.before.cursor.Line), max(e.before.anchor.Line, e.before.cursor.Line)
			if e.Selecting() {
				from, to = min(e.anchor.Line, e.cursor.Line), max(e.anchor.Line, e.cursor.Line)
			}
		default:
			from = e.lineNamed(m[2])
			if to = from; m[3] != "" {
				to = e.lineNamed(m[3])
			}
		}
		if to < from {
			from, to = to, from
		}
	}
	if e.Selecting() {
		e.remember()
		e.mode = Normal
	}
	alone := e.doc.begin(e.cursor)
	switch {
	case rest == "" && given:
		e.cursor = Pos{to, e.doc.firstInk(to)}
	case rest == "d":
		s := e.lineSpan(from, to)
		e.store(s, false)
		e.cut(s)
	case rest == "y":
		e.store(e.lineSpan(from, to), true)
	case rest == "noh" || rest == "nohlsearch":
		e.Search("")
	case len(rest) > 1 && rest[0] == 's' && !isWord(rest[1]):
		e.substitute(from, to, rest[1:])
	default:
		e.out.Events = append(e.out.Events, Event{Kind: Unknown, Text: line})
	}
	if alone {
		e.doc.commit(e.cursor)
		e.wasAt = e.doc.rev()
	}
	e.aim = e.cursor.Col
	e.stand()
	return e.out
}

func isWord(b byte) bool { return class(rune(b), false) != 1 }

func (e *Editor) lineNamed(name string) int {
	switch name {
	case ".":
		return e.cursor.Line
	case "$":
		return e.doc.count() - 1
	}
	n, _ := strconv.Atoi(name)
	return max(0, min(n-1, e.doc.count()-1))
}

func (e *Editor) fileCommand(name string, force bool, arg string) {
	add := func(kind EventKind, text string) {
		e.out.Events = append(e.out.Events, Event{Kind: kind, Text: text, Force: force})
	}
	switch name {
	case "w", "write":
		add(Write, arg)
	case "wq", "x":
		add(Write, arg)
		add(Quit, "")
	case "q", "quit":
		add(Quit, "")
	case "e", "edit":
		add(Reload, arg)
	}
}

// substitute reads /old/new/flags, with any character in place of the slashes.
func (e *Editor) substitute(from, to int, rest string) {
	parts := cutAt(rest[1:], rest[0])
	if parts[0] == "" {
		parts[0] = e.search.phrase()
	}
	flags := ""
	if len(parts) > 2 {
		flags = parts[2]
	}
	expr := parts[0]
	if strings.Contains(flags, "i") {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil || expr == "" {
		e.say("That is no pattern: "+parts[0], true)
		return
	}
	fresh := ""
	if len(parts) > 1 {
		fresh = groupInNew.ReplaceAllString(strings.ReplaceAll(parts[1], "$", "$$"), "$${$1}")
	}
	done, last := 0, -1
	for i := from; i <= to; i++ {
		line := string(e.doc.line(i))
		n := 1
		if strings.Contains(flags, "g") {
			n = -1
		}
		var out strings.Builder
		at := 0
		for _, m := range re.FindAllStringSubmatchIndex(line, n) {
			out.WriteString(line[at:m[0]])
			out.Write(re.ExpandString(nil, fresh, line, m))
			at = m[1]
			done++
			last = i
		}
		if at > 0 || last == i {
			e.doc.replace(Pos{i, 0}, Pos{i, e.doc.size(i)}, out.String()+line[at:])
		}
	}
	if done == 0 {
		e.say("Not found: "+parts[0], true)
		return
	}
	e.cursor = Pos{min(last, e.doc.count()-1), 0}
	if done == 1 {
		e.say("1 change", false)
	} else {
		e.say(strconv.Itoa(done)+" changes", false)
	}
}

// cutAt splits at a character that has no backslash before it.
func cutAt(s string, sep byte) []string {
	out := []string{""}
	for i := 0; i < len(s); i++ {
		last := &out[len(out)-1]
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == sep:
			*last += string(sep)
			i++
		case s[i] == '\\' && i+1 < len(s):
			*last += s[i : i+2]
			i++
		case s[i] == sep:
			out = append(out, "")
		default:
			*last += string(s[i])
		}
	}
	return out
}
