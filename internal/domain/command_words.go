package domain

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// CommandWords is one program of a command text with its arguments. Sets are the variables
// that are set only for it, as in MODEL=x program.
type CommandWords struct {
	Program string
	Args    []string
	Sets    []string
}

// ProgramsIn takes a command text apart as a shell would, and gives every program that stands
// where a program is started: first in a command, after ; && || | or a new line, inside $(…),
// behind a word such as env or nohup, and in the text of sh -c. A name anywhere else, such as
// in a path or a commit message, is only a word. sure is false when the text cannot be taken
// apart for certain; then there are no programs.
func ProgramsIn(text string) (programs []CommandWords, sure bool) { return programsIn(text, 0) }

const commandDepth = 5 // sh -c inside sh -c, and so on

func programsIn(text string, depth int) ([]CommandWords, bool) {
	if depth > commandDepth {
		return nil, false
	}
	r := &commandReader{text: []rune(text), depth: depth}
	return r.programs()
}

// ProgramsOf is ProgramsIn for a program that is started without a shell: itself, or what the
// text of its sh -c starts.
func ProgramsOf(program string, args []string) (programs []CommandWords, sure bool) {
	return startedBy(append([]string{program}, args...), nil, 0)
}

type commandReader struct {
	text  []rune
	at    int
	depth int

	words    []string
	word     strings.Builder
	inWord   bool
	quoted   bool // the word has a quoted part, so it is no keyword or assignment
	skipWord bool // the word is the file of a redirection
	heredocs []string
	found    []CommandWords
}

func (r *commandReader) programs() ([]CommandWords, bool) {
	if !r.read() {
		return nil, false
	}
	return r.found, true
}

func (r *commandReader) more() bool { return r.at < len(r.text) }

func (r *commandReader) next(s string) bool {
	return strings.HasPrefix(string(r.text[r.at:min(len(r.text), r.at+len(s))]), s)
}

func (r *commandReader) put(c rune) { r.word.WriteRune(c); r.inWord = true }

func (r *commandReader) read() bool {
	for r.more() {
		c := r.text[r.at]
		switch {
		case c == '\\':
			r.at++
			if r.more() && r.text[r.at] != '\n' {
				r.put(r.text[r.at])
			}
		case c == '\'':
			end := slices.Index(r.text[r.at+1:], '\'')
			if end < 0 {
				return false
			}
			r.word.WriteString(string(r.text[r.at+1 : r.at+1+end]))
			r.inWord, r.quoted = true, true
			r.at += end + 1
		case c == '"':
			if !r.readQuoted() {
				return false
			}
		case c == '`' || r.next("$("):
			if !r.readInner() {
				return false
			}
		case c == '#' && !r.inWord:
			for r.more() && r.text[r.at] != '\n' {
				r.at++
			}
			continue
		case c == '\n':
			if !r.endCommand() {
				return false
			}
			r.at++
			if !r.skipHeredocs() {
				return false
			}
			continue
		case c == '<' || c == '>' || r.next("&>"):
			if !r.redirect() {
				return false
			}
			continue
		case c == '(' && r.inWord && len(r.words) == 0:
			return false // a function gets its body here
		case strings.ContainsRune(";&|()", c):
			if !r.endCommand() {
				return false
			}
		case unicode.IsSpace(c):
			r.endWord()
		default:
			r.put(c)
		}
		r.at++
	}
	return r.endCommand() && len(r.heredocs) == 0
}

// readQuoted reads up to the closing double quote. A $(…) in it is a command.
func (r *commandReader) readQuoted() bool {
	r.inWord, r.quoted = true, true
	for r.at++; r.more(); r.at++ {
		switch c := r.text[r.at]; {
		case c == '"':
			return true
		case c == '\\' && r.at+1 < len(r.text):
			r.at++
			r.put(r.text[r.at])
		case c == '`' || r.next("$("):
			if !r.readInner() {
				return false
			}
		default:
			r.put(c)
		}
	}
	return false
}

// readInner takes the commands of `…` or $(…). In the word that holds it stays a $: nobody
// knows what comes out.
func (r *commandReader) readInner() bool {
	start, end := r.at+1, -1
	if r.text[r.at] == '`' {
		if n := slices.Index(r.text[start:], '`'); n >= 0 {
			end = start + n
		}
	} else {
		start++
		depth, quote := 1, rune(0)
		for i := start; i < len(r.text) && end < 0; i++ {
			switch c := r.text[i]; {
			case c == '\\':
				i++
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '\'' || c == '"':
				quote = c
			case c == '(':
				depth++
			case c == ')':
				if depth--; depth == 0 {
					end = i
				}
			}
		}
	}
	if end < 0 {
		return false
	}
	inner := string(r.text[start:end])
	if !strings.HasPrefix(inner, "(") { // $((…)) is a sum
		found, sure := programsIn(inner, r.depth+1)
		if !sure {
			return false
		}
		r.found = append(r.found, found...)
	}
	r.at = end
	r.put('$')
	return true
}

// redirect passes the sign of a redirection. The word after it is a file, or the end mark of
// a text that follows.
func (r *commandReader) redirect() bool {
	if r.inWord && strings.Trim(r.word.String(), "0123456789") == "" { // the 2 of 2>
		r.word.Reset()
		r.inWord = false
	}
	r.endWord()
	if r.next("<<") && !r.next("<<<") {
		r.at += 2
		if r.next("-") {
			r.at++
		}
		for r.more() && (r.text[r.at] == ' ' || r.text[r.at] == '\t') {
			r.at++
		}
		start := r.at
		for r.more() && !unicode.IsSpace(r.text[r.at]) && !strings.ContainsRune(";&|()<>", r.text[r.at]) {
			r.at++
		}
		mark := strings.Trim(string(r.text[start:r.at]), `'"\`)
		r.heredocs = append(r.heredocs, mark)
		return mark != ""
	}
	if r.next("<(") || r.next(">(") {
		return false
	}
	for r.more() && strings.ContainsRune("<>&|", r.text[r.at]) {
		r.at++
	}
	r.skipWord = true
	return true
}

func (r *commandReader) skipHeredocs() bool {
	for _, mark := range r.heredocs {
		for {
			if !r.more() {
				return false
			}
			end := slices.Index(r.text[r.at:], '\n')
			if end < 0 {
				end = len(r.text) - r.at
			}
			line := string(r.text[r.at : r.at+end])
			r.at = min(len(r.text), r.at+end+1)
			if strings.TrimLeft(line, "\t") == mark {
				break
			}
		}
	}
	r.heredocs = nil
	return true
}

func (r *commandReader) endWord() {
	if !r.inWord {
		return
	}
	word := r.word.String()
	first := len(r.words) == 0
	switch {
	case r.skipWord:
	case first && !r.quoted && slices.Contains(shellKeywords, word):
	default:
		r.words = append(r.words, word)
	}
	r.word.Reset()
	r.inWord, r.quoted, r.skipWord = false, false, false
}

func (r *commandReader) endCommand() bool {
	r.endWord()
	words := r.words
	r.words = nil
	if len(words) == 0 {
		return true
	}
	found, sure := startedBy(words, nil, r.depth)
	r.found = append(r.found, found...)
	return sure
}

// The words after which a program can stand, and those that start something else.
var (
	shellKeywords = []string{"if", "then", "elif", "else", "while", "until", "do", "!", "{", "time", "coproc"}
	shellNames    = []string{"sh", "bash", "zsh", "dash", "ksh", "fish"}
	// starters start the program that follows them. The letters are their flags with a value.
	starters = map[string]string{
		"env": "uSCP", "exec": "a", "command": "", "builtin": "", "nohup": "", "setsid": "", "nice": "n", "ionice": "cn",
		"sudo": "ughpCrtTUDR", "doas": "uC", "caffeinate": "tw", "timeout": "ks", "gtimeout": "ks", "stdbuf": "ioe",
		"xargs": "InPLsEJRda", "npx": "pc", "bunx": "p", "pnpx": "pc", "arch": "", "time": "fo",
	}
	starterNames = []string{"--user", "--group", "--package", "--adjustment", "--signal", "--kill-after", "--unset", "--chdir", "--call"}
)

// startedBy finds the program that a command starts, past the words that only start another one.
func startedBy(words, sets []string, depth int) ([]CommandWords, bool) {
	for len(words) > 0 && isAssignment(words[0]) {
		sets, words = append(sets, words[0]), words[1:]
	}
	if len(words) == 0 {
		return nil, true
	}
	name := strings.ToLower(filepath.Base(words[0]))
	if name == "case" || name == "eval" {
		return nil, true // the word itself starts nothing that can be read here; the rest of the text still counts
	}
	if name == "function" {
		return nil, false
	}
	if name == "command" && len(words) > 1 && (words[1] == "-v" || words[1] == "-V") {
		return nil, true // it only says where a program is
	}
	if withValue, ok := starters[name]; ok {
		rest, sure := pastFlags(words[1:], withValue, strings.HasSuffix(name, "timeout"))
		if !sure {
			return nil, false
		}
		return startedBy(rest, sets, depth)
	}
	if slices.Contains(shellNames, name) {
		for i, arg := range words[1:] {
			if !strings.HasPrefix(arg, "-") {
				break
			}
			if !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c") {
				if i+2 >= len(words) {
					break
				}
				found, sure := programsIn(words[i+2], depth+1)
				for n := range found {
					found[n].Sets = append(slices.Clone(sets), found[n].Sets...)
				}
				return found, sure
			}
		}
	}
	return []CommandWords{{Program: words[0], Args: words[1:], Sets: sets}}, true
}

// pastFlags goes to the program after env, sudo and the like. number is true when a number
// comes first, as for timeout.
func pastFlags(words []string, withValue string, number bool) (rest []string, sure bool) {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		flag := words[0]
		words = words[1:]
		if flag == "--" {
			break
		}
		if flag == "-S" || flag == "--split-string" || flag == "-c" || flag == "--call" {
			return nil, false // a whole command in one word
		}
		value := slices.Contains(starterNames, flag)
		if !strings.HasPrefix(flag, "--") {
			value = strings.ContainsRune(withValue, rune(flag[len(flag)-1]))
		}
		if value && len(words) > 0 {
			words = words[1:]
		}
	}
	if number && len(words) > 0 {
		words = words[1:]
	}
	return words, true
}

func isAssignment(word string) bool {
	name, _, ok := strings.Cut(word, "=")
	return ok && name != "" && strings.IndexFunc(name, func(c rune) bool { return c != '_' && !unicode.IsLetter(c) && !unicode.IsDigit(c) }) < 0
}
