package pipeline

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
)

// shellText builds a command for sh and knows, for each place in it, how a shell reads that place:
// inside which quotes, and after which words. A value is put there as the name of a variable. Where
// a shell would read the text of the variable as code after all, it is refused.
//
// If it reads a command otherwise than the shell does, the value can come out as several words or
// with quotes around it, but not as a command: its text is only in the environment.
type shellText struct {
	out     strings.Builder
	places  []shellPlace
	last    byte // the character before, 0 after a value and when it was escaped
	escaped bool // after a backslash
	comment bool
	lesses  int // how many < stand here in a row
	here    hereText
}

// hereText is the text after a line with <<END, up to the line END.
type hereText struct {
	named bool     // << was read, and the word that ends the text comes now
	tabs  bool     // <<- : tabs before the END do not count
	ends  []string // of the texts that begin with the next line
	in    bool
	line  []byte
}

// shellPlace is something that is open: quotes, or a list of commands with the words of the
// command that is being written.
type shellPlace struct {
	kind  byte
	words []string
	word  []byte
	begun bool // word has begun, maybe with empty quotes
	test  bool // between [[ and ]]
}

const (
	placeCommands   = '('  // also the whole text
	placeBackquotes = '`'  //
	placeDouble     = '"'  //
	placeSingle     = '\'' //
	placeCStyle     = 'c'  // $'…'
	placeBraces     = '{'  // ${…}
	placeNumbers    = '+'  // ((…)), $((…))
	placeOldNumbers = '['  // $[…]
)

func newShellText() *shellText { return &shellText{places: []shellPlace{{kind: placeCommands}}} }

func (s *shellText) text() string { return s.out.String() }

func (s *shellText) top() *shellPlace { return &s.places[len(s.places)-1] }

// commands is the innermost list of commands.
func (s *shellText) commands() *shellPlace {
	for i := len(s.places) - 1; ; i-- {
		if s.places[i].hasWords() {
			return &s.places[i]
		}
	}
}

func (p *shellPlace) hasWords() bool { return p.kind == placeCommands || p.kind == placeBackquotes }

func (p *shellPlace) add(c byte) {
	p.word = append(p.word, c)
	p.begun = true
}

func (p *shellPlace) endWord() {
	if !p.begun {
		return
	}
	word := string(p.word)
	p.words = append(p.words, word)
	p.word = nil
	p.begun = false
	p.test = word != "]]" && (p.test || p.firstWord() == "[[")
}

// takeWord takes the word away that is being written.
func (p *shellPlace) takeWord() (word string, ok bool) {
	word, ok = string(p.word), p.begun
	p.word, p.begun = nil, false
	return word, ok
}

func (p *shellPlace) hasBegun() bool { return p.begun }

func (p *shellPlace) begin() { p.begun = true }

func (p *shellPlace) what() byte { return p.kind }

// becomesNumbers turns a ( that opened a list of commands into the first one of ((, if nothing
// stands after it yet.
func (p *shellPlace) becomesNumbers() bool {
	if p.begun || len(p.words) > 0 {
		return false
	}
	p.kind = placeNumbers
	return true
}

func (p *shellPlace) endCommand() {
	p.endWord()
	if !p.test {
		p.words = nil
	}
}

func (s *shellText) open(kind byte) { s.places = append(s.places, shellPlace{kind: kind}) }

func (s *shellText) close() {
	if len(s.places) > 1 {
		s.places = s.places[:len(s.places)-1]
	}
}

// write adds text of the command itself.
func (s *shellText) write(text string) {
	for i := range len(text) {
		plain := !s.escaped
		s.read(text[i])
		s.last = 0
		if plain {
			s.last = text[i]
		}
	}
	s.out.WriteString(text)
}

func (h *hereText) read(c byte) {
	if c != '\n' {
		h.line = append(h.line, c)
		return
	}
	line := string(h.line)
	h.line = nil
	if h.tabs {
		line = strings.TrimLeft(line, "\t")
	}
	if line == h.ends[0] {
		h.ends = h.ends[1:]
		h.in = len(h.ends) > 0
	}
}

// arrow says that << was read.
func (h *hereText) arrow() { h.named = true }

// lineEnds begins the text, when the line has a <<.
func (h *hereText) lineEnds() { h.in = len(h.ends) > 0 }

// open reports whether this is in the text or in the word that will end it.
func (h *hereText) open() bool { return h.named || h.in }

// takes reads c, if it belongs to the text.
func (h *hereText) takes(c byte) bool {
	if !h.in {
		return false
	}
	h.read(c)
	return true
}

// ending takes the word that ends the text after <<. It is not a word of the command.
func (h *hereText) ending(p *shellPlace) {
	if !h.named {
		return
	}
	word, ok := p.takeWord()
	if !ok {
		return
	}
	word, tabs := strings.CutPrefix(word, "-")
	h.tabs = h.tabs || tabs
	if word != "" { // <<- END has it after a space
		h.ends, h.named = append(h.ends, word), false
	}
}

func (s *shellText) read(c byte) {
	if s.here.takes(c) {
		return
	}
	if c == '<' && s.top().hasWords() && !s.escaped && !s.comment {
		s.lesses++
	} else {
		if s.lesses == 2 {
			s.here.arrow()
		}
		s.lesses = 0
	}
	if s.comment {
		if c != '\n' {
			return
		}
		s.comment = false
	}
	if s.escaped {
		s.escaped = false
		if c != '\n' {
			s.commands().add(c)
		}
		return
	}
	switch s.top().what() {
	case placeSingle:
		if c == '\'' {
			s.close()
			return
		}
	case placeCStyle:
		if c == '\\' {
			s.escaped = true
			return
		}
		if c == '\'' {
			s.close()
			return
		}
	case placeNumbers, placeOldNumbers:
		s.readNumbers(c)
		return
	case placeDouble, placeBraces:
		if s.readQuoted(c) {
			return
		}
	default:
		s.readCommands(c)
		return
	}
	s.commands().add(c)
}

func (s *shellText) readNumbers(c byte) {
	switch {
	case s.last == '$' && c == '(':
		s.open(placeCommands)
	case s.top().what() == placeOldNumbers && c == ']', c == ')':
		s.close()
	case c == '(':
		s.open(placeNumbers)
	}
}

// readQuoted is for "…" and ${…}. It is true when c is not part of the word.
func (s *shellText) readQuoted(c byte) bool {
	braces := s.top().what() == placeBraces
	switch {
	case c == '\\':
		s.escaped = true
	case c == '"' && !braces, c == '}' && braces:
		s.close()
	case c == '"':
		s.open(placeDouble)
	case c == '\'' && braces && !s.within(placeDouble):
		s.open(placeSingle)
	default:
		return s.substitutes(c)
	}
	return true
}

func (s *shellText) within(kind byte) bool {
	return slices.ContainsFunc(s.places, func(p shellPlace) bool { return p.what() == kind })
}

// substitutes opens what a shell fills in, in quotes and outside them.
func (s *shellText) substitutes(c byte) bool {
	in := s.commands()
	switch {
	case c == '`' && s.within(placeBackquotes):
		for s.top().what() != placeBackquotes {
			s.close()
		}
		s.close()
	case c == '`':
		in.begin()
		s.open(placeBackquotes)
	case s.last != '$':
		return false
	case c == '(':
		in.begin()
		s.open(placeCommands)
	case c == '{':
		in.begin()
		s.open(placeBraces)
	case c == '[':
		in.begin()
		s.open(placeOldNumbers)
	default:
		return false
	}
	return true
}

func (s *shellText) readCommands(c byte) {
	p := s.top()
	switch {
	case c == '(' && s.last == '(' && len(s.places) > 1 && p.becomesNumbers():
		s.open(placeNumbers)
	case s.substitutes(c):
	case c == '(':
		p.endCommand()
		s.open(placeCommands)
	case c == ')':
		if len(s.places) > 1 && p.what() == placeCommands {
			s.close()
			s.commands().begin()
			return
		}
		p.endCommand()
	case c == '\\':
		s.escaped = true
		p.begin()
	case c == '\'' && s.last == '$':
		p.begin()
		s.open(placeCStyle)
	case c == '\'', c == '"':
		p.begin()
		s.open(c)
	case c == '#' && !p.hasBegun():
		s.comment = true
	case c == ' ', c == '\t', c == '<', c == '>':
		s.here.ending(p)
		p.endWord()
	case c == '\n', c == ';', c == '&', c == '|':
		s.here.ending(p)
		p.endCommand()
		if c == '\n' {
			s.here.lineEnds()
		}
	default:
		p.add(c)
	}
}

// place puts the variable name where the text stands now.
func (s *shellText) place(name string) error {
	if why := s.codeHere(); why != "" {
		return errors.New("a value cannot stand " + why + ": a shell would read it as a command there. Put it into a variable or give it as a word of its own")
	}
	ref := "${" + name + "}"
	switch s.top().what() {
	case placeSingle:
		ref = `'"` + ref + `"'`
	case placeDouble:
	default:
		ref = `"` + ref + `"`
	}
	s.out.WriteString(ref)
	s.commands().add('?')
	s.last = 0
	return nil
}

var (
	arrayPlace  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[[^\]]*$`)
	assignment  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	codeOption  = regexp.MustCompile(`^(-[A-Za-z]*[ce]|--command|--eval|--execute)$`)
	codeAtOnce  = regexp.MustCompile(`^(-[^-]|--command=|--eval=)`)
	namedOption = regexp.MustCompile(`^[-+][A-Za-z]*[oO]$`) // it has a word after it

	// beforeCommand can stand before the word that says what runs.
	beforeCommand = []string{"if", "then", "else", "elif", "do", "while", "until", "!", "{", "time", "command", "builtin", "exec"}
	// readsNames are built into shells and read a word as a name, which can have $( ) in it, or as code.
	readsNames = []string{"eval", "let", "trap", "alias", "unset", "read", "declare", "typeset", "local", "getopts", "mapfile", "readarray", "[["}
	// readsCode are programs that take code after -c or -e.
	readsCode = regexp.MustCompile(`^(sh|bash|dash|zsh|ksh|fish|python[0-9.]*|perl|ruby|node|osascript)$`)
)

func (p *shellPlace) firstWord() string {
	for _, word := range p.words {
		if !slices.Contains(beforeCommand, word) && !assignment.MatchString(word) {
			return word
		}
	}
	return ""
}

// codeHere says where the text stands, when a shell would read a variable there as code.
func (s *shellText) codeHere() string {
	switch {
	case s.here.open(), s.lesses == 2:
		return "in the text after <<"
	case s.escaped:
		return "after a backslash"
	case s.last == '$' && s.top().what() != placeSingle:
		return "directly after $"
	case s.within(placeNumbers), s.within(placeOldNumbers):
		return "in a calculation"
	case s.within(placeBraces):
		return "in ${ }"
	case s.top().what() == placeCStyle:
		return "in $' '"
	}
	for i := range s.places {
		if p := &s.places[i]; p.hasWords() {
			if why := p.codeHere(); why != "" {
				return why
			}
		}
	}
	return ""
}

func (p *shellPlace) codeHere() string {
	first, word := p.firstWord(), string(p.word)
	switch {
	case arrayPlace.MatchString(word):
		return "in [ ] after a name"
	case p.test:
		return "in [[ ]]"
	case slices.Contains(readsNames, first):
		return "after " + first
	case (first == "export" || first == "readonly") && !assignment.MatchString(word):
		return "in the name after " + first
	case len(p.words) > 0 && p.words[len(p.words)-1] == "-v" && slices.Contains([]string{"[", "test", "printf"}, first):
		return "after " + first + " -v"
	}
	for i, program := range p.words {
		if !readsCode.MatchString(path.Base(program)) {
			continue
		}
		// Only options can stand between the program and its code.
		rest := p.words[i+1:]
		for len(rest) > 1 && strings.HasPrefix(rest[0], "-") && !codeOption.MatchString(rest[0]) {
			if namedOption.MatchString(rest[0]) {
				rest = rest[1:]
			}
			rest = rest[1:]
		}
		options := len(rest) == 0 || len(rest) == 1 && strings.HasPrefix(rest[0], "-")
		if options && (len(rest) == 1 && codeOption.MatchString(rest[0]) || codeAtOnce.MatchString(word)) {
			return "in the code for " + path.Base(program)
		}
	}
	return ""
}
