package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/render"
)

// jsonNode is a JSON value with its fields in the order of the file.
type jsonNode struct {
	kind string // "object", "list", or how a single value looks
	text string // of a single value
	keys []string
	kids []jsonNode
}

// add puts a value into a list, or with a key into an object.
func (n *jsonNode) add(key string, kid jsonNode) {
	if n.kind == "object" {
		n.keys = append(n.keys, key)
	}
	n.kids = append(n.kids, kid)
}

const deepestJSON = 100

var errDeepJSON = errors.New("too deep to read")

func parseJSON(dec *json.Decoder, depth int) (jsonNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return jsonNode{}, err
	}
	if depth > deepestJSON {
		return jsonNode{}, errDeepJSON
	}
	switch t := tok.(type) {
	case json.Delim:
		n := jsonNode{kind: "object"}
		if t == '[' {
			n.kind = "list"
		}
		for dec.More() {
			key := ""
			if t == '{' {
				name, err := dec.Token()
				if err != nil {
					return n, err
				}
				key = oneLine(fmt.Sprint(name))
			}
			kid, err := parseJSON(dec, depth+1)
			if err != nil {
				return n, err
			}
			n.add(key, kid)
		}
		_, err := dec.Token() // the end of it
		return n, err
	case string:
		if sayQuoted(t) {
			return jsonNode{text: strconv.Quote(t)}, nil
		}
		return jsonNode{text: printable(strings.ReplaceAll(t, "\r\n", "\n"))}, nil
	case json.Number:
		return jsonNode{kind: lookNumber, text: t.String()}, nil
	case bool:
		return jsonNode{kind: lookWord, text: strconv.FormatBool(t)}, nil
	}
	return jsonNode{kind: "muted", text: "null"}, nil
}

// sayQuoted is true for a text that would look like something else without its quotes.
func sayQuoted(s string) bool {
	if s == "" || s == "true" || s == "false" || s == "null" || strings.TrimSpace(s) != s && !strings.Contains(s, "\n") {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func oneLine(s string) string {
	return printable(strings.NewReplacer("\n", "⏎", "\t", " ").Replace(s))
}

// readJSON is the text as an outline: a field in each line, and what is in it further in. It
// is false for a text that is no JSON.
func readJSON(text string, w int) ([]textLine, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	root, err := parseJSON(dec, 0)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return readJSONLines(text, w) // several values, one after the other
	}
	return root.outline(0, w), true
}

// readJSONLines reads a file with a JSON value in each line. Records with the same few fields
// are a table.
func readJSONLines(text string, w int) ([]textLine, bool) {
	all := jsonNode{kind: "list"}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		n, err := parseJSON(dec, 0)
		if err == nil {
			if _, end := dec.Token(); end != io.EOF {
				err = errors.New("more than one value")
			}
		}
		if err != nil {
			return nil, false
		}
		all.add("", n)
	}
	return all.outline(0, w), true
}

func (n jsonNode) single() bool { return n.kind != "object" && n.kind != "list" }

func (n jsonNode) outline(indent, w int) []textLine {
	switch {
	case n.single():
		return n.value("", indent, w)
	case len(n.kids) == 0:
		return []textLine{lineOf(inlineSpan{text: strings.Repeat(" ", indent)}, inlineSpan{text: "empty " + n.kind, look: "muted"})}
	case n.kind == "list":
		return n.list(indent, w)
	}
	keyW := 0
	for i, key := range n.keys {
		if n.kids[i].inOneLine(w) != nil {
			keyW = max(keyW, render.StringWidth(key))
		}
	}
	keyW = min(keyW, max(8, (w-indent)/3))
	var out []textLine
	for i, key := range n.keys {
		kid := n.kids[i]
		lead := inlineSpan{text: strings.Repeat(" ", indent)}
		if kid.single() || kid.inOneLine(w-indent-keyW-2) != nil {
			if render.StringWidth(key) <= keyW {
				out = append(out, kid.after([]inlineSpan{lead, {text: pad(key, keyW) + "  ", look: lookKey}}, indent+keyW+2, w)...)
				continue
			}
			out = append(out, wrapKey(lead, key, w-indent)...)
			out = append(out, kid.after([]inlineSpan{{text: strings.Repeat(" ", indent+keyW+2)}}, indent+keyW+2, w)...)
			continue
		}
		rows := wrapKey(lead, key, w-indent)
		if kid.kind == "list" {
			last := &rows[len(rows)-1]
			*last = lineOf(append(last.spans, inlineSpan{text: fmt.Sprintf("  %d", len(kid.kids)), look: "muted"})...)
		}
		out = append(out, rows...)
		out = append(out, kid.outline(deeper(indent, w), w)...)
	}
	return out
}

func deeper(indent, w int) int { return min(indent+2, w/2) }

func wrapKey(lead inlineSpan, key string, w int) []textLine {
	var out []textLine
	for _, row := range wrapSpans([]inlineSpan{{text: key, look: lookKey}}, w) {
		out = append(out, lineOf(append([]inlineSpan{lead}, row...)...))
	}
	return out
}

// inOneLine is a short list of single values, or an empty value, in one line of at most w
// columns. It is nil for all others.
func (n jsonNode) inOneLine(w int) []inlineSpan {
	if n.single() {
		return []inlineSpan{{text: n.text, look: n.kind}}
	}
	if len(n.kids) == 0 {
		return []inlineSpan{{text: "empty " + n.kind, look: "muted"}}
	}
	if n.kind == "object" {
		return nil
	}
	var out []inlineSpan
	used := 0
	for i, kid := range n.kids {
		if !kid.single() || strings.ContainsAny(kid.text, "\n·") {
			return nil
		}
		if i > 0 {
			out, used = append(out, inlineSpan{text: " · ", look: "muted"}), used+3
		}
		out, used = append(out, inlineSpan{text: kid.text, look: kid.kind}), used+render.StringWidth(kid.text)
		if used > w {
			return nil
		}
	}
	return out
}

// after puts the value behind its field. The lines that it goes on in begin at column at.
func (n jsonNode) after(lead []inlineSpan, at, w int) []textLine {
	if !n.single() {
		return []textLine{lineOf(append(lead, n.inOneLine(w)...)...)}
	}
	out := n.value("", at, w)
	out[0] = lineOf(append(lead, out[0].spans[1:]...)...)
	return out
}

// value wraps a single value at the words. mark stands before it.
func (n jsonNode) value(mark string, indent, w int) []textLine {
	room := max(8, w-indent-render.StringWidth(mark))
	var rows []string
	for _, line := range strings.Split(strings.ReplaceAll(n.text, "\t", "    "), "\n") {
		wrapped, _, _ := render.WrapCells(line, 0, room)
		rows = append(rows, wrapped...)
	}
	var out []textLine
	for i, row := range rows {
		if i > 0 {
			mark = strings.Repeat(" ", render.StringWidth(mark))
		}
		out = append(out, lineOf(inlineSpan{text: strings.Repeat(" ", indent) + mark, look: "muted"}, inlineSpan{text: row, look: n.kind}))
	}
	return out
}

func (n jsonNode) list(indent, w int) []textLine {
	if head, rows, ok := n.asTable(); ok {
		if lines, fits := wholeTable(head, rows, w-indent); fits {
			for i, l := range lines {
				lines[i].text = strings.Repeat(" ", indent) + l.text
				lines[i].spans = append([]inlineSpan{{text: strings.Repeat(" ", indent)}}, l.spans...)
			}
			return lines
		}
	}
	numW := len(strconv.Itoa(len(n.kids)))
	var out []textLine
	for i, kid := range n.kids {
		if kid.single() {
			out = append(out, kid.value("· ", indent, w)...)
			continue
		}
		num := strings.Repeat(" ", indent) + padLeft(strconv.Itoa(i+1), numW) + "  "
		rows := kid.outline(min(len(num), w/2), w)
		if text := rows[0].text; strings.HasPrefix(text, strings.Repeat(" ", len(num))) { // the number stands in the first line
			first := []inlineSpan{{text: num, look: "muted"}}
			skip := len(num)
			for _, sp := range rows[0].spans {
				cut := min(skip, len(sp.text))
				skip -= cut
				if sp.text = sp.text[cut:]; sp.text != "" {
					first = append(first, sp)
				}
			}
			rows[0] = lineOf(first...)
		}
		out = append(out, rows...)
	}
	return out
}

// asTable is a list of records that have only single values, as the rows of a table.
func (n jsonNode) asTable() (head []string, rows [][]string, ok bool) {
	at := map[string]int{}
	for _, kid := range n.kids {
		if kid.kind != "object" || len(kid.keys) == 0 {
			return nil, nil, false
		}
		row := make([]string, len(head), len(head)+len(kid.keys))
		for i, key := range kid.keys {
			if !kid.kids[i].single() || strings.Contains(kid.kids[i].text, "\n") {
				return nil, nil, false
			}
			c, known := at[key]
			if !known {
				c = len(head)
				at[key], head, row = c, append(head, key), append(row, "")
			}
			row[c] = kid.kids[i].text
		}
		rows = append(rows, row)
	}
	return head, rows, len(rows) > 1
}
