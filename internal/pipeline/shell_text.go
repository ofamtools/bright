package pipeline

import (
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
	refused refusal // found only after the value was put there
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

	target  bool     // the next word is where < or > leads
	isInput bool     // and after <<< it is the input itself
	valued  bool     // there is a value in these commands with | between them
	fed     bool     // a value can come in to this command
	allFed  bool     // and to all that follow
	before  []string // the words before an &, until it is clear that it is no &>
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
	p.word = nil
	p.begun = false
	if p.target {
		p.target, p.isInput = false, false
		return
	}
	p.words = append(p.words, word)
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

// leads is for a < or >. The number of a file before it is no word.
func (p *shellPlace) leads(lesses int) {
	if p.begun && strings.Trim(string(p.word), "0123456789") == "" {
		p.takeWord()
	}
	p.endWord()
	p.target, p.isInput = lesses != 2, lesses == 3 // after << comes the end of a text
}

// both is for the > of &>: what stood before the & goes on.
func (p *shellPlace) both() { p.words = p.before }

// takesValue notes that a value stands here, or in something that is open here.
func (p *shellPlace) takesValue() {
	p.valued = true
	p.fed = p.fed || p.isInput || strings.HasPrefix(string(p.word), processFile)
}

func (p *shellPlace) goesInto()    { p.fed = p.valued } // for a |
func (p *shellPlace) starts()      { p.fed, p.valued = p.allFed, p.allFed }
func (p *shellPlace) isFed() bool  { return p.fed }
func (p *shellPlace) getsInput()   { p.fed, p.valued, p.allFed = true, true, true }
func (p *shellPlace) empty() bool  { return !p.begun && len(p.words) == 0 }
func (p *shellPlace) keepsBefore() { p.before = p.words }

// processFile is the word that a shell makes of <( ).
const processFile = "/dev/fd/"

// process is for the ( of <( and >(.
func (p *shellPlace) process() {
	p.target, p.isInput = false, false
	p.word, p.begun = append(p.word, processFile...), true
}

// runsInput says why a value must not come in to this command.
func (p *shellPlace) runsInput() refusal {
	if !p.fed {
		return refusal{}
	}
	if len(p.words) > 0 && slices.Contains(blocks, p.words[0]) {
		p.getsInput() // where it ends is not looked for
	}
	const instead = "give the value as an argument of a script, or let the program read it as data with code of its own"
	if name, ok := takesInput(p.words); ok {
		return refusal{"in what comes in to " + name, instead}
	}
	if first := p.firstWord(); first == "source" || first == "." {
		return refusal{"in what comes in to " + first, instead}
	}
	return refusal{}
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
	case c == '(' && (s.last == '<' || s.last == '>'):
		p.process()
		s.open(placeCommands)
	case c == '(':
		p.endCommand()
		fed := p.isFed()
		s.open(placeCommands)
		if fed {
			s.top().getsInput()
		}
	case c == ')':
		s.ends(p)
		if len(s.places) > 1 && p.what() == placeCommands {
			s.close()
			s.commands().begin()
			return
		}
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
	case c == ' ', c == '\t':
		s.here.ending(p)
		p.endWord()
	case (c == '&' || c == '|') && (s.last == '>' || s.last == '<'): // 2>&1, >|
	case c == '<', c == '>':
		s.here.ending(p)
		if c == '>' && s.last == '&' {
			p.both()
		}
		p.leads(s.lesses)
	case c == '&' && s.last == '|': // |&
	case c == '|':
		s.here.ending(p)
		s.runs(p)
		if s.last == '|' { // ||
			p.starts()
		} else {
			p.goesInto()
		}
	case c == '\n' && p.empty() && s.last != ';': // after a | the command goes on
		s.here.lineEnds()
	case c == '\n', c == ';', c == '&':
		s.here.ending(p)
		s.ends(p)
		if c == '\n' {
			s.here.lineEnds()
		}
	default:
		p.add(c)
	}
}

// runs looks at a command that is over, before its words are forgotten.
func (s *shellText) runs(p *shellPlace) {
	p.endWord()
	if why := p.runsInput(); why.is() && !s.refused.is() {
		s.refused = why
	}
	p.keepsBefore()
	p.endCommand()
}

// ends is for a command after which the next one gets nothing from it.
func (s *shellText) ends(p *shellPlace) {
	s.runs(p)
	p.starts()
}

// end is asked when all of the text was written.
func (s *shellText) end() error {
	for i := range s.places {
		s.runs(&s.places[i])
	}
	if s.refused.is() {
		return s.refused
	}
	return nil
}

// place puts the variable name where the text stands now.
func (s *shellText) place(name string) error {
	if why := s.codeHere(); why.is() {
		return why
	}
	for i := range s.places {
		s.places[i].takesValue()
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
	arrayPlace = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[[^\]]*$`)
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)

	// beforeCommand can stand before the word that says what runs.
	beforeCommand = []string{"if", "then", "else", "elif", "do", "while", "until", "!", "{", "time", "command", "builtin", "exec"}
	// blocks have several commands in them, which share what comes in.
	blocks = []string{"{", "if", "while", "until", "for", "case"}
	// readsNames are built into shells and read a word as a name, which can have $( ) in it, or as code.
	readsNames = []string{"eval", "let", "trap", "alias", "unset", "read", "declare", "typeset", "local", "getopts", "mapfile", "readarray", "[["}
)

// firstWord is the word that says what runs.
func (p *shellPlace) firstWord() string {
	words := p.words
	if i := slices.Index(words, "{"); i >= 0 { // f() {, function f {
		words = words[i+1:]
	}
	prefix := false
	for _, word := range words {
		switch {
		case slices.Contains(beforeCommand, word):
			prefix = true
		case word == "", assignment.MatchString(word), prefix && strings.HasPrefix(word, "-"): // time -p
		default:
			return word
		}
	}
	return ""
}

// codeHere says where the text stands, when a shell would read a variable there as code.
func (s *shellText) codeHere() refusal {
	switch {
	case s.here.open(), s.lesses == 2:
		return refusal{where: "in the text after <<"}
	case s.escaped:
		return refusal{where: "after a backslash"}
	case s.last == '$' && s.top().what() != placeSingle:
		return refusal{where: "directly after $"}
	case s.within(placeNumbers), s.within(placeOldNumbers):
		return refusal{where: "in a calculation"}
	case s.within(placeBraces):
		return refusal{where: "in ${ }"}
	case s.top().what() == placeCStyle:
		return refusal{where: "in $' '"}
	}
	for i := range s.places {
		if p := &s.places[i]; p.hasWords() {
			if why := p.codeHere(); why.is() {
				return why
			}
		}
	}
	return refusal{}
}

func (p *shellPlace) codeHere() refusal {
	first, word := p.firstWord(), string(p.word)
	switch {
	case arrayPlace.MatchString(word):
		return refusal{where: "in [ ] after a name"}
	case p.test:
		return refusal{where: "in [[ ]]"}
	case slices.Contains(readsNames, first):
		return refusal{where: "after " + first}
	case (first == "export" || first == "readonly") && !assignment.MatchString(word):
		return refusal{where: "in the name after " + first}
	case len(p.words) > 0 && p.words[len(p.words)-1] == "-v" && slices.Contains([]string{"[", "test", "printf"}, first):
		return refusal{where: "after " + first + " -v"}
	}
	makes := func(w string) bool { return slices.Contains([]string{"make", "gmake"}, path.Base(w)) }
	if slices.ContainsFunc(p.words, makes) && assignment.MatchString(word) {
		return refusal{"in a variable of make", "let the recipe read it from a file or call a script with it, because make runs a $(shell ...) in it"}
	}
	return besideCode(p.words, word)
}
