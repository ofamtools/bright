package setup

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Settings files belong to the person and to other tools, so they are edited as text:
// everything that is not Mabuchii's keeps its bytes. A jsonNode is a value with its place in
// that text.
type jsonNode struct {
	start, end int
	open       byte     // '{' or '[' for a container, else 0
	keys       []string // of an object, one for each child
	children   []*jsonNode
	from       []int // where each child begins, with its key
}

// parseJSON reads valid JSON; ok is false for anything else, comments included.
func parseJSON(src []byte) (*jsonNode, bool) {
	if !json.Valid(src) {
		return nil, false
	}
	at := skipSpace(src, 0)
	root := &jsonNode{}
	root.scan(src, &at)
	return root, true
}

func skipSpace(src []byte, at int) int {
	for at < len(src) && strings.IndexByte(" \t\r\n", src[at]) >= 0 {
		at++
	}
	return at
}

// scan reads the value that begins at a position, and moves the position to its end.
func (n *jsonNode) scan(src []byte, at *int) {
	n.start = *at
	switch src[*at] {
	case '{', '[':
		n.open = src[*at]
		*at = skipSpace(src, *at+1)
		for src[*at] != '}' && src[*at] != ']' {
			n.from = append(n.from, *at)
			if n.open == '{' {
				key, name := &jsonNode{}, ""
				key.scan(src, at)
				key.decode(src, &name)
				n.keys = append(n.keys, name)
				*at = skipSpace(src, skipSpace(src, *at)+1) // the colon
			}
			child := &jsonNode{}
			child.scan(src, at)
			n.children = append(n.children, child)
			if *at = skipSpace(src, *at); src[*at] == ',' {
				*at = skipSpace(src, *at+1)
			}
		}
		*at++
	case '"':
		for *at++; src[*at] != '"'; *at++ {
			if src[*at] == '\\' {
				*at++
			}
		}
		*at++
	default:
		for *at < len(src) && strings.IndexByte(" \t\r\n,]}", src[*at]) < 0 {
			*at++
		}
	}
	n.end = *at
}

func (n *jsonNode) isObject() bool     { return n != nil && n.open == '{' }
func (n *jsonNode) isList() bool       { return n != nil && n.open == '[' }
func (n *jsonNode) items() []*jsonNode { return n.children }
func (n *jsonNode) names() []string    { return n.keys }

// holds reports whether other lies inside n.
func (n *jsonNode) holds(other *jsonNode) bool { return n.start <= other.start && other.end <= n.end }

// get is the value of a key of an object; the last one counts, as in every JSON reader.
func (n *jsonNode) get(key string) (child *jsonNode, index int) {
	if n != nil {
		for i := len(n.keys) - 1; i >= 0; i-- {
			if n.keys[i] == key {
				return n.children[i], i
			}
		}
	}
	return nil, -1
}

// decode reads the value at n into v.
func (n *jsonNode) decode(src []byte, v any) bool {
	return n != nil && json.Unmarshal(src[n.start:n.end], v) == nil
}

func splice(src []byte, start, end int, text string) []byte {
	return append(append(append(make([]byte, 0, len(src)+len(text)), src[:start]...), text...), src[end:]...)
}

// lineIndent is the white space at the start of the line that holds position at.
func lineIndent(src []byte, at int) string {
	line := src[bytes.LastIndexByte(src[:at], '\n')+1:]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// indentUnit is one step of indentation of the file whose root is n, or "" when it is all
// on one line.
func (n *jsonNode) indentUnit(src []byte) string {
	if len(n.children) == 0 {
		return "  "
	}
	gap := string(src[n.start+1 : n.from[0]])
	at := strings.LastIndexByte(gap, '\n')
	if at < 0 {
		return ""
	}
	if unit := gap[at+1:]; unit != "" {
		return unit
	}
	return "  "
}

// render writes a value in the style of the file, starting on a line with this indent.
func render(v any, indent, unit, newline string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if unit != "" {
		enc.SetIndent(indent, unit)
	}
	_ = enc.Encode(v)
	return strings.ReplaceAll(strings.TrimSuffix(b.String(), "\n"), "\n", newline)
}

func newlineOf(src []byte) string {
	if bytes.Contains(src, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

// replace puts another value in the place of n, in the style that n has. unit is the
// indentation of the file.
func (n *jsonNode) replace(src []byte, unit string, v any) []byte {
	if !bytes.Contains(src[n.start:n.end], []byte("\n")) {
		unit = ""
	}
	return splice(src, n.start, n.end, render(v, lineIndent(src, n.start), unit, newlineOf(src)))
}

// appendChild adds a value at the end of a container. key is empty for an array.
func (n *jsonNode) appendChild(src []byte, unit, key string, v any) []byte {
	newline := newlineOf(src)
	last := len(n.children) - 1
	if last >= 0 && !bytes.Contains(src[n.start:n.from[last]], []byte("\n")) {
		unit = "" // this container is on one line, so what is added stays on it
	}
	indent := lineIndent(src, n.start) + unit
	text := render(v, indent, unit, newline)
	if key != "" {
		colon := ": "
		if unit == "" {
			colon = ":"
		}
		text = render(key, "", "", "") + colon + text
	}
	if last < 0 {
		if unit != "" {
			text = newline + indent + text + newline + lineIndent(src, n.start)
		}
		return splice(src, n.start+1, n.end-1, text)
	}
	gap := ""
	if unit != "" {
		gap = newline + lineIndent(src, n.from[last])
	} else if last > 0 {
		gap = string(src[n.children[last-1].end+1 : n.from[last]])
	}
	return splice(src, n.children[last].end, n.children[last].end, ","+gap+text)
}

// removeChild takes a value out of a container, with its key and its comma. It undoes
// appendChild exactly.
func (n *jsonNode) removeChild(src []byte, i int) []byte {
	switch {
	case len(n.children) == 1:
		return splice(src, n.start+1, n.end-1, "")
	case i == len(n.children)-1:
		return splice(src, n.children[i-1].end, n.children[i].end, "")
	}
	return splice(src, n.from[i], n.from[i+1], "")
}
