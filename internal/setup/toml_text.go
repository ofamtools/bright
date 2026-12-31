package setup

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// tomlPart is a table header or a key with its value, with its place in the text. As with JSON,
// a file is edited as text, so that comments, order and style stay.
type tomlPart struct {
	start, end int // whole lines, with the end of the last one
	header     bool
	list       bool     // [[a header like this]]
	key        []string // as it stands there
	path       []string // with the header above it
	value      string
}

func (p tomlPart) isHeader() bool  { return p.header }
func (p tomlPart) isList() bool    { return p.list }
func (p tomlPart) begins() int     { return p.start }
func (p tomlPart) ends() int       { return p.end }
func (p tomlPart) names() []string { return p.key }

// is reports whether the part is about exactly this key.
func (p tomlPart) is(path ...string) bool {
	return len(p.path) == len(path) && p.under(path...)
}

func (p tomlPart) under(path ...string) bool {
	if len(p.path) < len(path) {
		return false
	}
	for i := range path {
		if p.path[i] != path[i] {
			return false
		}
	}
	return true
}

func (p tomlPart) text() (string, bool) {
	at := 0
	s, ok := tomlString([]byte(p.value), &at)
	return s, ok && at == len(p.value)
}

var (
	bareTOMLKey   = regexp.MustCompile(`^[A-Za-z0-9_-]+`)
	bareTOMLValue = regexp.MustCompile(`^(?:true|false|[+-]?(?:inf|nan)|[+-]?[0-9][0-9A-Za-z_.:+-]*(?: [0-9][0-9:.Zz+-]*)?)$`)
)

// parseTOML splits a text into its headers and keys. ok is false when it is not clear where one
// ends, so that nothing is written into a text that Mabuchii reads wrongly.
func parseTOML(src []byte) (parts []tomlPart, ok bool) {
	if !utf8.Valid(src) {
		return nil, false
	}
	var above []string
	for at := 0; at < len(src); {
		next := skipBlank(src, at)
		if endOfTOMLLine(src, &next) {
			at = next
			continue
		}
		p, ok := tomlPart{}.read(src, &at, above)
		if !ok {
			return nil, false
		}
		if p.isHeader() {
			above = p.names()
		}
		parts = append(parts, p)
	}
	return parts, true
}

// read is the part that begins on the line at a position. It moves the position behind it.
func (p tomlPart) read(src []byte, at *int, above []string) (_ tomlPart, ok bool) {
	p.start = *at
	*at = skipBlank(src, *at)
	if p.header = src[*at] == '['; p.header {
		closing := "]"
		if *at++; *at < len(src) && src[*at] == '[' {
			*at++
			p.list, closing = true, "]]"
		}
		if p.key, ok = tomlKey(src, at); !ok || !bytes.HasPrefix(src[*at:], []byte(closing)) {
			return p, false
		}
		*at += len(closing)
		p.path = p.key
	} else {
		if p.key, ok = tomlKey(src, at); !ok || *at >= len(src) || src[*at] != '=' {
			return p, false
		}
		*at = skipBlank(src, *at+1)
		from := *at
		if !skipTOMLValue(src, at) {
			return p, false
		}
		p.value = string(src[from:*at])
		p.path = append(append([]string(nil), above...), p.key...)
	}
	*at = skipBlank(src, *at)
	ok = endOfTOMLLine(src, at)
	p.end = *at
	return p, ok
}

func skipBlank(src []byte, at int) int {
	for at < len(src) && (src[at] == ' ' || src[at] == '\t') {
		at++
	}
	return at
}

// endOfTOMLLine moves behind a comment and the end of the line, if nothing else is left on it.
func endOfTOMLLine(src []byte, at *int) bool {
	i := *at
	if i < len(src) && src[i] == '#' {
		for i < len(src) && src[i] != '\n' {
			i++
		}
	}
	if i+1 < len(src) && src[i] == '\r' && src[i+1] == '\n' {
		i++
	}
	if i < len(src) && src[i] != '\n' {
		return false
	}
	*at = min(i+1, len(src))
	return true
}

func tomlKey(src []byte, at *int) (key []string, ok bool) {
	for {
		*at = skipBlank(src, *at)
		if *at >= len(src) {
			return nil, false
		}
		if src[*at] == '"' || src[*at] == '\'' {
			name, ok := tomlString(src, at)
			if !ok {
				return nil, false
			}
			key = append(key, name)
		} else {
			name := bareTOMLKey.Find(src[*at:])
			if name == nil {
				return nil, false
			}
			key = append(key, string(name))
			*at += len(name)
		}
		if *at = skipBlank(src, *at); *at >= len(src) || src[*at] != '.' {
			return key, true
		}
		*at++
	}
}

// tomlString reads a string on one line.
func tomlString(src []byte, at *int) (string, bool) {
	if *at >= len(src) || src[*at] != '"' && src[*at] != '\'' {
		return "", false
	}
	quote, from := src[*at], *at
	for i := from + 1; i < len(src) && src[i] != '\n'; i++ {
		switch {
		case src[i] == '\\' && quote == '"':
			i++
		case src[i] == quote:
			*at = i + 1
			if quote == '\'' {
				return string(src[from+1 : i]), true
			}
			var s string
			err := json.Unmarshal(bytes.ReplaceAll(src[from:i+1], []byte("\t"), []byte(`\t`)), &s)
			return s, err == nil
		}
	}
	return "", false
}

// skipTOMLString moves behind a string of any kind. What is in it does not matter.
func skipTOMLString(src []byte, at *int) bool {
	quote := src[*at : *at+1]
	long := bytes.Repeat(quote, 3)
	if !bytes.HasPrefix(src[*at:], long) {
		for i := *at + 1; i < len(src) && src[i] != '\n'; i++ {
			if src[i] == '\\' && quote[0] == '"' {
				i++
			} else if src[i] == quote[0] {
				*at = i + 1
				return true
			}
		}
		return false
	}
	for i := *at + 3; i < len(src); i++ {
		if src[i] == '\\' && quote[0] == '"' {
			i++
		} else if bytes.HasPrefix(src[i:], long) {
			i += 3
			for n := 0; n < 2 && i < len(src) && src[i] == quote[0]; n++ { // up to two belong to the text
				i++
			}
			*at = i
			return true
		}
	}
	return false
}

func skipTOMLValue(src []byte, at *int) bool {
	if *at >= len(src) {
		return false
	}
	switch src[*at] {
	case '"', '\'':
		return skipTOMLString(src, at)
	case '[', '{':
		var open []byte
		for *at < len(src) {
			switch c := src[*at]; c {
			case '"', '\'':
				if !skipTOMLString(src, at) {
					return false
				}
				continue
			case '#':
				for *at < len(src) && src[*at] != '\n' {
					*at++
				}
				continue
			case '[', '{':
				open = append(open, c+2) // in ASCII the closing one is two further
			case ']', '}':
				if open[len(open)-1] != c {
					return false
				}
				if open = open[:len(open)-1]; len(open) == 0 {
					*at++
					return true
				}
			}
			*at++
		}
		return false
	}
	from := *at
	for *at < len(src) && !strings.ContainsRune("#\r\n", rune(src[*at])) {
		*at++
	}
	*at = from + len(bytes.TrimRight(src[from:*at], " \t"))
	return bareTOMLValue.Match(src[from:*at])
}
