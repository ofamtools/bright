package structdoc

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Path is where a value is, as in orders[0].memo or ["odd key"]. The whole text is $.
func (n *Node) Path() string {
	if n.Parent() == nil {
		return "$"
	}
	var parts []string
	for ; n.Parent() != nil; n = n.Parent() {
		switch {
		case !n.Keyed():
			parts = append(parts, "["+strconv.Itoa(n.Index())+"]")
		case plainKey.MatchString(n.Key()):
			parts = append(parts, "."+n.Key())
		default:
			parts = append(parts, "["+Quote(n.Key())+"]")
		}
	}
	var b strings.Builder
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
	}
	return strings.TrimPrefix(b.String(), ".")
}

// step is one part of a query.
type step struct {
	key   string
	index *int
	all   bool // [] and *
	deep  bool // ..key, at any level
	test  string
	value string
}

// Query finds values. It takes the paths that Path writes and more:
//
//	orders[].id           the id of each order; * is any value
//	orders[-1]            the last one
//	..id                  each id at any level
//	orders[state=open]    the orders whose state is open; also != > < and ~ for contains
func (j *JSON) Query(query string) ([]*Node, error) {
	steps, err := readQuery(query)
	if err != nil {
		return nil, err
	}
	found := []*Node{j.root}
	for _, s := range steps {
		var next []*Node
		seen := map[*Node]bool{}
		for _, n := range found {
			j.follow(n, s, func(n *Node) {
				if !seen[n] {
					seen[n] = true
					next = append(next, n)
				}
			})
		}
		found = next
	}
	return found, nil
}

func (j *JSON) follow(n *Node, s step, found func(*Node)) {
	switch {
	case s.deep:
		for _, c := range n.Children() {
			if c.Keyed() && (c.Key() == s.key || s.key == "*") {
				found(c)
			}
			j.follow(c, s, found)
		}
	case s.test != "":
		for _, c := range n.Children() {
			if v := c.Child(s.key); v != nil && holds(j.Value(v), s.test, s.value) {
				found(c)
			}
		}
	case s.all:
		for _, c := range n.Children() {
			found(c)
		}
	case s.index != nil:
		at := *s.index
		if at < 0 {
			at += len(n.Children())
		}
		if n.Kind() == Array && at >= 0 && at < len(n.Children()) {
			found(n.Children()[at])
		}
	case n.Kind() == Object:
		if c := n.Child(s.key); c != nil {
			found(c)
		}
	}
}

func holds(value, test, want string) bool {
	switch test {
	case "=":
		return value == want
	case "!=":
		return value != want
	case ">":
		return Compare(value, want) > 0
	case "<":
		return Compare(value, want) < 0
	}
	return strings.Contains(strings.ToLower(value), strings.ToLower(want))
}

func readQuery(q string) ([]step, error) {
	q = strings.TrimSpace(q)
	q = strings.TrimPrefix(q, "$")
	var out []step
	for q != "" {
		if q[0] == '[' {
			s, rest, err := readBracket(q)
			if err != nil {
				return nil, err
			}
			out, q = append(out, s), rest
			continue
		}
		s := step{}
		if strings.HasPrefix(q, "..") {
			s.deep, q = true, q[2:]
		} else {
			q = strings.TrimPrefix(q, ".")
		}
		if q == "" { // the dot is there and the key is still to come
			break
		}
		end := strings.IndexAny(q, ".[")
		if end < 0 {
			end = len(q)
		}
		if end == 0 {
			if s.deep || q[0] == '.' {
				return nil, fmt.Errorf("a key is missing before %q", q)
			}
			continue
		}
		s.key, q = q[:end], q[end:]
		s.all = s.key == "*" && !s.deep
		out = append(out, s)
	}
	return out, nil
}

func readBracket(q string) (step, string, error) {
	if strings.HasPrefix(q, `["`) {
		dec := json.NewDecoder(strings.NewReader(q[1:]))
		var key string
		if err := dec.Decode(&key); err != nil {
			return step{}, "", fmt.Errorf("the key in %s has no end", q)
		}
		rest := q[1+int(dec.InputOffset()):]
		if !strings.HasPrefix(rest, "]") {
			return step{}, "", fmt.Errorf("a ] is missing")
		}
		return step{key: key}, rest[1:], nil
	}
	end := strings.IndexByte(q, ']')
	if end < 0 {
		return step{}, "", fmt.Errorf("a ] is missing")
	}
	inner, rest := strings.TrimSpace(q[1:end]), q[end+1:]
	if inner == "" || inner == "*" {
		return step{all: true}, rest, nil
	}
	if n, err := strconv.Atoi(inner); err == nil {
		return step{index: &n}, rest, nil
	}
	for i := range inner {
		for _, test := range []string{"!=", "=", ">", "<", "~"} {
			if strings.HasPrefix(inner[i:], test) {
				value := strings.TrimSpace(inner[i+len(test):])
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				}
				return step{key: strings.TrimSpace(inner[:i]), test: test, value: value}, rest, nil
			}
		}
	}
	return step{}, "", fmt.Errorf("%q is no number and no test such as state=open", inner)
}
