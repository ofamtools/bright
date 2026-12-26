package pipeline

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// The rule for a value beside a program that runs code, such as sh or python3: it may stand only where
// it is certain that the program reads it as an argument. That is after a script, after -- or after
// the code of a -c. Everywhere else it is refused, also when it would maybe have been harmless.

// codeReader is a kind of program that runs code from its arguments or its input.
type codeReader struct {
	names    *regexp.Regexp
	code     *regexp.Regexp // an option with code in the next word
	inside   *regexp.Regexp // the beginning of a word that has code in it
	takes    *regexp.Regexp // an option with another word after it
	harmless *regexp.Regexp // an option that has no word after it
	input    *regexp.Regexp // an option for: the code comes in
	codeEnds bool           // after the code come only arguments, and no more options
	instead  string
}

var codeReaders = []codeReader{
	{
		names:    regexp.MustCompile(`^(sh|bash|dash|zsh|ksh|fish)$`),
		code:     regexp.MustCompile(`^([-+][A-Za-z]*c[A-Za-z]*|-C|--command|--init-command)$`),
		inside:   regexp.MustCompile(`^([-+][A-Za-z]*c|-C|--command=|--init-command=)`),
		takes:    regexp.MustCompile(`^([-+][A-Za-z]*[oO]|--rcfile|--init-file)$`),
		harmless: regexp.MustCompile(`^[-+][abefhiklmnprtuvxBEHPT]+$`),
		input:    regexp.MustCompile(`^-[A-Za-z]*s[A-Za-z]*$`),
		codeEnds: true,
		instead:  `write NAME -c 'code that reads "$1"' - {{value}}, or NAME script {{value}}`,
	},
	{
		names:    regexp.MustCompile(`^python[0-9.]*$`),
		code:     regexp.MustCompile(`^-[A-Za-z]*c$`),
		inside:   regexp.MustCompile(`^-[A-Za-z]*c`),
		takes:    regexp.MustCompile(`^-[WX]$`),
		harmless: regexp.MustCompile(`^-[uBEIsSObqvi]+$`),
		codeEnds: true,
		instead:  `write NAME -c 'code that reads sys.argv[1]' {{value}}, or NAME script {{value}}`,
	},
	{
		names:    regexp.MustCompile(`^(perl|ruby|node|osascript)$`),
		code:     regexp.MustCompile(`^(-[A-Za-z0-9]*[eEp]|--eval|--print)$`),
		inside:   regexp.MustCompile(`^(-[A-Za-z0-9]*[eEp]|--eval=|--print=)`),
		takes:    regexp.MustCompile(`^-[IMrl]$`),
		harmless: regexp.MustCompile(`^-w$`),
		instead:  `write NAME -e 'code that reads its arguments' -- {{value}}, or NAME script {{value}}`,
	},
}

// inputFile is a file name for what comes in.
var inputFile = regexp.MustCompile(`^/dev/(stdin|fd/.*)$`)

const (
	needsCode   = iota // the next word is code
	needsScript        // the next word can be an option, or the script
	atArguments
)

// after says what stands after these words of the program, and whether it runs what comes in.
func (r codeReader) after(words []string) (next int, readsInput bool) {
	next, readsInput = needsScript, true
	sure := true // that a word which is no option does not belong to an option before it
	for i := 0; i < len(words); i++ {
		word := words[i]
		option := len(word) > 1 && strings.ContainsRune("-+", rune(word[0]))
		switch {
		case word == "--" && next == needsCode:
		case word == "--":
			return atArguments, readsInput && !slices.ContainsFunc(words[i+1:], func(w string) bool { return !inputFile.MatchString(w) })
		case option && r.code.MatchString(word):
			next, sure, readsInput = needsCode, true, false
		case option && r.takes.MatchString(word):
			i++
		case option:
			if r.input != nil && r.input.MatchString(word) && next == needsScript {
				return needsScript, true
			}
			sure = sure && r.harmless.MatchString(word)
		case word == "-", inputFile.MatchString(word):
		case !sure:
		case next == needsScript, r.codeEnds:
			return atArguments, false
		default:
			next = needsScript // after the code; more options can come
		}
	}
	return next, readsInput
}

// begins reports whether a word that has begun so has code in it.
func (r codeReader) begins(word string) bool { return r.inside.MatchString(word) }

// advice is what to write instead, for the program with this name.
func (r codeReader) advice(name string) string { return strings.ReplaceAll(r.instead, "NAME", name) }

func readerOf(word string) (codeReader, bool) {
	name := path.Base(word)
	i := slices.IndexFunc(codeReaders, func(r codeReader) bool { return r.names.MatchString(name) })
	if i < 0 {
		return codeReader{}, false
	}
	return codeReaders[i], true
}

// refusal is why a value cannot stand somewhere, and what to write instead.
type refusal struct{ where, instead string }

func (r refusal) is() bool { return r.where != "" }

func (r refusal) Error() string {
	instead := r.instead
	if instead == "" {
		instead = `put the command into a script file and give the value as its argument, or put the value into a variable first, as in x={{value}}, and use "$x"`
	}
	return "a value cannot stand " + r.where + ": a shell or another program would read it as code there. Instead, " + instead
}

// besideCode is for a value that comes after these words, in a word that has begun so far.
func besideCode(words []string, begun string) refusal {
	for i, word := range words {
		r, ok := readerOf(word)
		if !ok {
			continue
		}
		name := path.Base(word)
		instead := r.advice(name)
		switch next, _ := r.after(words[i+1:]); {
		case next == atArguments:
		case next == needsCode, r.begins(begun):
			return refusal{"in the code for " + name, instead}
		case begun == "" || begun == "-" || begun == "+":
			return refusal{"directly after " + name + ", because one that begins with - can be code", "put -- before it: " + name + " -- {{value}}. After code, " + instead}
		}
	}
	return refusal{}
}

// takesInput reports a command that runs what comes in.
func takesInput(words []string) (name string, ok bool) {
	for i, word := range words {
		if r, is := readerOf(word); is {
			if _, reads := r.after(words[i+1:]); reads {
				return path.Base(word), true
			}
		}
	}
	return "", false
}
