package structdoc

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Kind is what a JSON value is.
type Kind string

const (
	Object Kind = "object"
	Array  Kind = "array"
	String Kind = "string"
	Number Kind = "number"
	Bool   Kind = "bool"
	Null   Kind = "null"
)

const maxDepth = 500

// Node is one value of a JSON text, with the key or the place that it has in its parent.
type Node struct {
	kind     Kind
	key      string
	index    int
	parent   *Node
	children []*Node
	keySpan  Span
	span     Span
}

func (n *Node) Kind() Kind        { return n.kind }
func (n *Node) Key() string       { return n.key }
func (n *Node) Index() int        { return n.index }
func (n *Node) Parent() *Node     { return n.parent }
func (n *Node) Children() []*Node { return n.children }
func (n *Node) Span() Span        { return n.span }
func (n *Node) Holds() bool       { return n.kind == Object || n.kind == Array }
func (n *Node) Keyed() bool       { return n.parent != nil && n.parent.kind == Object }

// name is where the key stands, with its quotes.
func (n *Node) name() Span { return n.keySpan }

// adopt puts a value at the end of those in n.
func (n *Node) adopt(c *Node, key string, keySpan Span) {
	c.parent, c.index, c.key, c.keySpan = n, len(n.children), key, keySpan
	n.children = append(n.children, c)
}

func (n *Node) endAt(at int) { n.span.End = at }

// entry is the value with its key.
func (n *Node) entry() Span {
	if n.Keyed() {
		return Span{n.keySpan.Start, n.span.End}
	}
	return n.span
}

// Child is the value of a key, or nil. Of two with the same key it is the last one, as for
// other programs.
func (n *Node) Child(key string) *Node {
	for i := len(n.children) - 1; i >= 0; i-- {
		if n.Keyed() || n.kind == Object {
			if n.children[i].key == key {
				return n.children[i]
			}
		}
	}
	return nil
}

// JSON is a JSON text with its structure. In JSON Lines each line is a value, and the root is
// an array of them that is not in the text itself.
type JSON struct {
	text  string
	root  *Node
	lines bool
}

// ParseJSON reads a JSON text, or JSON Lines. The error is a *SyntaxError.
func ParseJSON(text string, lines bool) (*JSON, error) {
	p := &jsonParser{text: text}
	start := p.mark()
	doc := &JSON{text: text, lines: lines}
	if lines {
		doc.root = &Node{kind: Array, span: Span{start, len(text)}}
		for p.more() {
			if err := p.child(doc.root, 0, "", Span{}); err != nil {
				return nil, err
			}
			if err := p.lineEnds(); err != nil {
				return nil, err
			}
		}
		return doc, nil
	}
	root, err := p.whole()
	if err != nil {
		return nil, err
	}
	doc.root = root
	return doc, nil
}

func (j *JSON) Root() *Node { return j.root }
func (j *JSON) Lines() bool { return j.lines }

// Raw is a value as it stands in the text.
func (j *JSON) Raw(n *Node) string { return n.Span().Of(j.text) }

// Value is a value for people: a string without its quotes, and anything else as it stands.
func (j *JSON) Value(n *Node) string {
	if n.Kind() != String {
		return j.Raw(n)
	}
	var s string
	_ = json.Unmarshal([]byte(j.Raw(n)), &s) // the parser has read it already
	return s
}

// At is the innermost value at a byte of the text.
func (j *JSON) At(offset int) *Node {
	n := j.root
	for {
		var in *Node
		for _, c := range n.Children() {
			if e := c.entry(); offset >= e.Start && offset < e.End {
				in = c
				break
			}
		}
		if in == nil {
			return n
		}
		n = in
	}
}

type jsonParser struct {
	text string
	at   int
}

// mark goes over the byte order mark that some programs begin a file with.
func (p *jsonParser) mark() int {
	p.at = len(p.text) - len(strings.TrimPrefix(p.text, "\ufeff"))
	return p.at
}

func (p *jsonParser) space() {
	for p.at < len(p.text) && strings.IndexByte(" \t\r\n", p.text[p.at]) >= 0 {
		p.at++
	}
}

func (p *jsonParser) more() bool {
	p.space()
	return p.at < len(p.text)
}

func (p *jsonParser) lineEnds() error {
	if rest, _, _ := strings.Cut(p.text[p.at:], "\n"); strings.TrimSpace(rest) != "" {
		return broken(p.at, "one value on each line")
	}
	return nil
}

func (p *jsonParser) peek() byte {
	if p.at < len(p.text) {
		return p.text[p.at]
	}
	return 0
}

// whole reads a text that is one value.
func (p *jsonParser) whole() (*Node, error) {
	p.space()
	n, err := p.value(0)
	if err == nil && p.more() {
		return nil, broken(p.at, "there is more after the end")
	}
	return n, err
}

func (p *jsonParser) child(parent *Node, depth int, key string, keySpan Span) error {
	c, err := p.value(depth + 1)
	if err == nil {
		parent.adopt(c, key, keySpan)
	}
	return err
}

func (p *jsonParser) value(depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, broken(p.at, "too many levels")
	}
	start := p.at
	switch c := p.peek(); {
	case c == '{' || c == '[':
		kind := Object
		if c == '[' {
			kind = Array
		}
		n := &Node{kind: kind, span: Span{Start: start}}
		if err := p.inside(n, depth); err != nil {
			return nil, err
		}
		n.endAt(p.at)
		return n, nil
	case c == '"':
		if _, err := p.str(); err != nil {
			return nil, err
		}
		return &Node{kind: String, span: Span{start, p.at}}, nil
	case c == 0 && p.at >= len(p.text):
		return nil, broken(p.at, "a value is missing at the end")
	}
	for p.at < len(p.text) && strings.IndexByte(" \t\r\n,:]}[{\"", p.text[p.at]) < 0 {
		p.at++
	}
	word := p.text[start:p.at]
	var kind Kind
	switch {
	case word == "null":
		kind = Null
	case word == "true" || word == "false":
		kind = Bool
	case word != "" && (word[0] == '-' || word[0] >= '0' && word[0] <= '9') && json.Valid([]byte(word)):
		kind = Number
	case word == "":
		return nil, broken(start, "a value is missing before %q", string(rune(p.peek())))
	default:
		return nil, broken(start, "%q is no value", word)
	}
	return &Node{kind: kind, span: Span{start, p.at}}, nil
}

func (p *jsonParser) inside(n *Node, depth int) error {
	end := byte('}')
	if n.Kind() == Array {
		end = ']'
	}
	p.at++
	if p.space(); p.peek() == end {
		p.at++
		return nil
	}
	for {
		p.space()
		var keySpan Span
		var key string
		if n.Kind() == Object {
			keySpan.Start = p.at
			if p.peek() != '"' {
				return broken(p.at, "a key in quotes is missing")
			}
			var err error
			if key, err = p.str(); err != nil {
				return err
			}
			keySpan.End = p.at
			if p.space(); p.peek() != ':' {
				return broken(p.at, "a colon is missing after the key %q", key)
			}
			p.at++
			p.space()
		}
		if err := p.child(n, depth, key, keySpan); err != nil {
			return err
		}
		p.space()
		switch p.peek() {
		case ',':
			p.at++
		case end:
			p.at++
			return nil
		default:
			return broken(p.at, "a comma or %q is missing", string(rune(end)))
		}
	}
}

func (p *jsonParser) str() (string, error) {
	start := p.at
	for p.at++; p.at < len(p.text); p.at++ {
		switch p.text[p.at] {
		case '\\':
			p.at++
		case '\n':
			return "", broken(start, "the text in quotes has no end")
		case '"':
			p.at++
			var s string
			if json.Unmarshal([]byte(p.text[start:p.at]), &s) != nil {
				return "", broken(start, "the text in quotes is not valid")
			}
			return s, nil
		}
	}
	p.at = len(p.text)
	return "", broken(start, "the text in quotes has no end")
}

// Quote writes a text as a JSON string, with no more escapes than it needs.
func Quote(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(strings.ToValidUTF8(s, string(utf8.RuneError))) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// Literal reads what somebody typed as a value: JSON if it is JSON, or else a string.
func Literal(typed string) string {
	if t := strings.TrimSpace(typed); json.Valid([]byte(t)) {
		return t
	}
	return Quote(typed)
}

var plainKey = regexp.MustCompile(`^[\p{L}_$][\p{L}\p{N}_$-]*$`)

// Format writes a JSON value with an indent, or on one line without. Order and numbers stay as
// they are. Prefix is the indent that the lines after the first one have already.
func Format(raw, indent, prefix string) (string, error) {
	doc, err := ParseJSON(raw, false)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	doc.format(&b, doc.Root(), indent, "\n"+prefix)
	return b.String(), nil
}

func (j *JSON) format(b *strings.Builder, n *Node, indent, line string) {
	open, end := "{", "}"
	if n.Kind() == Array {
		open, end = "[", "]"
	}
	if !n.Holds() || len(n.Children()) == 0 {
		if n.Holds() {
			b.WriteString(open + end)
		} else {
			b.WriteString(j.Raw(n))
		}
		return
	}
	b.WriteString(open)
	for i, c := range n.Children() {
		if i > 0 {
			b.WriteByte(',')
		}
		if indent != "" {
			b.WriteString(line + indent)
		}
		if n.Kind() == Object {
			b.WriteString(c.name().Of(j.text) + ":")
			if indent != "" {
				b.WriteByte(' ')
			}
		}
		j.format(b, c, indent, line+indent)
	}
	if indent != "" {
		b.WriteString(line)
	}
	b.WriteString(end)
}
