package view

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// language says what has a colour in a kind of code. The rules are the same for all of them.
type language struct {
	comment    []string // begins a comment that ends with the line
	open, shut string   // a comment over several lines
	quotes     string   // begin and end a text in one line
	long       []string // begin and end a text over several lines
	words      map[string]bool
	key        *regexp.Regexp // what stands before a value, as in YAML
	tags       bool           // <tag attribute="…">
	diff       bool
}

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

var (
	yamlKey = regexp.MustCompile(`^(\s*(?:- )*)("[^"]*"|'[^']*'|[\w./$@-][^:#"']*?)(\s*:)(?:\s|$)`)
	iniKey  = regexp.MustCompile(`^(\s*(?:export )?)([\w."-]+)(\s*=)`)

	cWords = "break case char const continue default do double else enum extern float for goto if int long return short signed sizeof static struct switch typedef union unsigned void volatile while bool true false NULL include define ifdef ifndef endif"
	jWords = "async await break case catch class const continue default delete do else export extends false finally for from function get if import in instanceof let new null of return set static super switch this throw true try typeof undefined var void while yield"
)

var languages = map[string]language{
	"go": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, long: []string{"`"},
		words: words("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false iota any error string bool int int64 byte rune")},
	"javascript": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, long: []string{"`"}, words: words(jWords)},
	"typescript": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, long: []string{"`"},
		words: words(jWords + " abstract any as boolean declare enum implements interface keyof namespace never number private protected public readonly string type unknown")},
	"python": {comment: []string{"#"}, quotes: `"'`, long: []string{`"""`, "'''"},
		words: words("and as assert async await break class continue def del elif else except finally for from global if import in is lambda None nonlocal not or pass raise return True False try while with yield self match case")},
	"ruby": {comment: []string{"#"}, open: "=begin", shut: "=end", quotes: `"'`,
		words: words("alias and begin break case class def do else elsif end ensure false for if in module next nil not or redo require rescue retry return self super then true undef unless until when while yield attr_reader attr_accessor private")},
	"shell": {comment: []string{"#"}, quotes: `"'`,
		words: words("if then else elif fi for while until do done case esac function in return exit local export set unset source echo cd shift trap readonly declare FROM RUN COPY ADD CMD ENTRYPOINT ENV ARG WORKDIR EXPOSE USER VOLUME")},
	"rust": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"`,
		words: words("as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while Some None Ok Err")},
	"c": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, words: words(cWords)},
	"cpp": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`,
		words: words(cWords + " auto class constexpr delete explicit friend inline namespace new nullptr operator override private protected public template this throw try catch typename using virtual")},
	"java": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, long: []string{`"""`},
		words: words("abstract boolean break byte case catch char class const continue default do double else enum extends false final finally float for if implements import instanceof int interface long new null package private protected public record return short static super switch synchronized this throw throws true try var void volatile while")},
	"kotlin": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"'`, long: []string{`"""`},
		words: words("as break class companion continue data do else enum false for fun if import in interface internal is lateinit null object open override package private protected public return sealed super suspend this throw true try typealias val var when while")},
	"swift": {comment: []string{"//"}, open: "/*", shut: "*/", quotes: `"`, long: []string{`"""`},
		words: words("as associatedtype async await break case catch class continue default defer do else enum extension false fileprivate for func guard if import in init inout internal is let nil open override private protocol public return self Self static struct subscript super switch throw throws true try typealias var where while")},
	"elixir": {comment: []string{"#"}, quotes: `"'`, long: []string{`"""`},
		words: words("after alias and case catch cond def defmodule defp defstruct do else end false fn for if import in nil not or quote raise receive require rescue true try unless use when with")},
	"lua": {comment: []string{"--"}, open: "--[[", shut: "]]", quotes: `"'`,
		words: words("and break do else elseif end false for function goto if in local nil not or repeat return then true until while")},
	"sql": {comment: []string{"--"}, open: "/*", shut: "*/", quotes: `'"`,
		words: words("select from where and or not null insert into values update set delete create table index view drop alter add column primary key foreign references join left right inner outer on as order by group having limit offset union all distinct case when then else end default unique if exists begin commit rollback pragma with returning conflict do nothing " +
			"SELECT FROM WHERE AND OR NOT NULL INSERT INTO VALUES UPDATE SET DELETE CREATE TABLE INDEX VIEW DROP ALTER ADD COLUMN PRIMARY KEY FOREIGN REFERENCES JOIN LEFT RIGHT INNER OUTER ON AS ORDER BY GROUP HAVING LIMIT OFFSET UNION ALL DISTINCT CASE WHEN THEN ELSE END DEFAULT UNIQUE IF EXISTS BEGIN COMMIT ROLLBACK PRAGMA WITH RETURNING CONFLICT DO NOTHING")},
	"css":  {open: "/*", shut: "*/", quotes: `"'`, key: regexp.MustCompile(`^(\s+)([\w-]+)(\s*:)`)},
	"html": {open: "<!--", shut: "-->", quotes: `"`, tags: true},
	"xml":  {open: "<!--", shut: "-->", quotes: `"`, tags: true},
	"yaml": {comment: []string{"#"}, quotes: `"'`, words: words("true false null yes no"), key: yamlKey},
	"toml": {comment: []string{"#"}, quotes: `"'`, long: []string{`"""`, "'''"}, words: words("true false"), key: iniKey},
	"ini":  {comment: []string{"#", ";"}, quotes: `"'`, words: words("true false"), key: iniKey},
	"json": {quotes: `"`, words: words("true false null")},
	"diff": {diff: true},
}

// The colours of the parts of code.
const (
	lookWord    = "violet"
	lookText    = "emerald"
	lookNumber  = "amber"
	lookComment = "muted"
	lookKey     = "cyan"
)

// readCode numbers the lines of a text and colours them. A long line goes on under itself.
func readCode(text string, lang language, w int) []textLine {
	raw := strings.Split(strings.TrimRight(text, "\n"), "\n")
	gutter := max(3, len(fmt.Sprint(len(raw))))
	var out []textLine
	until := "" // what ends the comment or text that is open
	look := ""
	for i, line := range raw {
		line = strings.ReplaceAll(strings.TrimRight(line, " \t"), "\t", "    ")
		var spans []inlineSpan
		spans, until, look = lang.colour(line, until, look)
		for part, row := range wrapSpans(spans, w-gutter-2) {
			num := strings.Repeat(" ", gutter+2)
			if part == 0 {
				num = fmt.Sprintf("%*d  ", gutter, i+1)
			}
			out = append(out, lineOf(append([]inlineSpan{{text: num, look: "muted"}}, row...)...))
		}
	}
	return out
}

func (l language) colour(line, until, look string) ([]inlineSpan, string, string) {
	if l.diff {
		return []inlineSpan{{text: line, look: diffLook(line)}}, "", ""
	}
	var out []inlineSpan
	add := func(text, look string) {
		if text == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].look == look {
			out[n-1].text += text
			return
		}
		out = append(out, inlineSpan{text: text, look: look})
	}
	rest := line
	if until != "" {
		at := strings.Index(rest, until)
		if at < 0 {
			add(rest, look)
			return out, until, look
		}
		add(rest[:at+len(until)], look)
		rest = rest[at+len(until):]
	} else if l.key != nil {
		if m := l.key.FindStringSubmatchIndex(rest); m != nil {
			add(rest[:m[4]], "")
			add(rest[m[4]:m[5]], lookKey)
			add(rest[m[5]:m[7]], "")
			rest = rest[m[7]:]
		}
	}
	inTag := false
	for rest != "" {
		before := line[:len(line)-len(rest)]
		if l.open != "" && strings.HasPrefix(rest, l.open) {
			at := strings.Index(rest[len(l.open):], l.shut)
			if at < 0 {
				add(rest, lookComment)
				return out, l.shut, lookComment
			}
			end := len(l.open) + at + len(l.shut)
			add(rest[:end], lookComment)
			rest = rest[end:]
			continue
		}
		if l.commentAt(rest, before) {
			add(rest, lookComment)
			return out, "", ""
		}
		if mark := l.longAt(rest); mark != "" {
			at := strings.Index(rest[len(mark):], mark)
			if at < 0 {
				add(rest, lookText)
				return out, mark, lookText
			}
			end := 2*len(mark) + at
			add(rest[:end], lookText)
			rest = rest[end:]
			continue
		}
		first := rune(rest[0])
		switch {
		case strings.ContainsRune(l.quotes, first) && (!l.tags || inTag):
			end := quoteEnd(rest)
			if end == 0 { // an apostrophe, not the begin of a text
				add(rest[:1], "")
				rest = rest[1:]
				continue
			}
			add(rest[:end], lookText)
			rest = rest[end:]
		case l.tags && first == '<':
			end := 1 + strings.IndexFunc(rest[1:]+" ", func(r rune) bool { return !strings.ContainsRune("/!?:-", r) && !isWord(r) })
			add(rest[:end], lookWord)
			rest, inTag = rest[end:], true
		case l.tags && first == '>':
			add(">", lookWord)
			rest, inTag = rest[1:], false
		case l.tags && !inTag:
			end := strings.IndexByte(rest, '<')
			if end < 0 {
				end = len(rest)
			}
			add(rest[:end], "")
			rest = rest[end:]
		default:
			end := strings.IndexFunc(rest, func(r rune) bool { return !isWord(r) })
			if end < 0 {
				end = len(rest)
			}
			if end == 0 {
				end = len(string([]rune(rest)[:1]))
				add(rest[:end], "")
				rest = rest[end:]
				continue
			}
			word := rest[:end]
			switch {
			case l.words == nil && l.key == nil && !l.tags:
				add(word, "")
			case l.words[word]:
				add(word, lookWord)
			case unicode.IsDigit(first):
				add(word, lookNumber)
			case l.tags:
				add(word, lookKey)
			default:
				add(word, "")
			}
			rest = rest[end:]
		}
	}
	return out, "", ""
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func (l language) commentAt(rest, before string) bool {
	for _, mark := range l.comment {
		if !strings.HasPrefix(rest, mark) {
			continue
		}
		if mark == "//" || before == "" || strings.HasSuffix(before, " ") {
			return true // a # inside a word, as in $# or a#b, is none
		}
	}
	return false
}

func (l language) longAt(rest string) string {
	for _, mark := range l.long {
		if strings.HasPrefix(rest, mark) {
			return mark
		}
	}
	return ""
}

// quoteEnd is where a quoted text at the begin of s ends, or 0 when the line has no end of it.
func quoteEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			return i + 1
		}
	}
	return 0
}

func diffLook(line string) string {
	switch {
	case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "diff "), strings.HasPrefix(line, "index "):
		return "muted"
	case strings.HasPrefix(line, "@@"):
		return "cyan"
	case strings.HasPrefix(line, "+"):
		return "emerald"
	case strings.HasPrefix(line, "-"):
		return "rose"
	}
	return ""
}
