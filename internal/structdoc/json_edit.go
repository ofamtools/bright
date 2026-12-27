package structdoc

import (
	"fmt"
	"slices"
	"strings"
)

// lead is the space before a value or its key, back to the comma or bracket before it.
func (j *JSON) lead(n *Node) string {
	end := n.entry().Start
	at := end
	for at > 0 && strings.IndexByte(" \t\r\n", j.text[at-1]) >= 0 {
		at--
	}
	return j.text[at:end]
}

// Indent is what the text uses for one level, or "" if all is on one line.
func (j *JSON) Indent() string {
	if j.lines {
		return ""
	}
	if len(j.root.Children()) > 0 {
		if lead := j.lead(j.root.Children()[0]); strings.Contains(lead, "\n") {
			return lead[strings.LastIndex(lead, "\n")+1:]
		}
		return ""
	}
	return "  "
}

// margin is the indent of the line that a value is on.
func (j *JSON) margin(n *Node) string {
	start := n.entry().Start
	line := j.text[strings.LastIndex(j.text[:start], "\n")+1 : start]
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// fit checks a value that was typed. One of several lines gets the indent of the text.
func (j *JSON) fit(raw, margin string) (string, error) {
	if !strings.Contains(raw, "\n") {
		_, err := ParseJSON(raw, false)
		return raw, err
	}
	return Format(raw, j.Indent(), margin)
}

// Set gives a value a new one, written as JSON.
func (j *JSON) Set(n *Node, raw string) ([]Splice, error) {
	if j.lines && n == j.root {
		return nil, fmt.Errorf("each line is a value of its own")
	}
	fresh, err := j.fit(raw, j.margin(n))
	if err != nil {
		return nil, err
	}
	return []Splice{{n.Span().Start, n.Span().End, fresh}}, nil
}

// Rename gives a value another key.
func (j *JSON) Rename(n *Node, key string) ([]Splice, error) {
	if !n.Keyed() {
		return nil, fmt.Errorf("only what is in an object has a key")
	}
	if other := n.Parent().Child(key); other != nil && other != n {
		return nil, fmt.Errorf("there is a key %q already", key)
	}
	return []Splice{{n.name().Start, n.name().End, Quote(key)}}, nil
}

// Remove takes values out: those from first to last, which have the same parent.
func (j *JSON) Remove(first, last *Node) ([]Splice, error) {
	if first.Parent() == nil || first.Parent() != last.Parent() {
		return nil, fmt.Errorf("the whole file can not be taken out")
	}
	if last.Index() < first.Index() {
		first, last = last, first
	}
	all := first.Parent().Children()
	switch {
	case last.Index()+1 < len(all):
		return []Splice{{Start: first.entry().Start, End: all[last.Index()+1].entry().Start}}, nil
	case first.Index() > 0:
		return []Splice{{Start: all[first.Index()-1].entry().End, End: last.entry().End}}, nil
	case j.lines:
		return []Splice{{Start: first.Span().Start, End: len(j.text)}}, nil
	}
	return []Splice{{Start: first.Parent().Span().Start + 1, End: first.Parent().Span().End - 1}}, nil
}

// Insert puts a value, written as JSON, into parent so that it is the one with that index. An
// object needs a key for it.
func (j *JSON) Insert(parent *Node, index int, key, raw string) ([]Splice, error) {
	if !parent.Holds() {
		return nil, fmt.Errorf("only an object or an array can hold more values")
	}
	name := ""
	if parent.Kind() == Object {
		if parent.Child(key) != nil {
			return nil, fmt.Errorf("there is a key %q already", key)
		}
		name = Quote(key) + ": "
	}
	index = max(0, min(index, len(parent.Children())))
	if len(parent.Children()) == 0 {
		return j.insertFirst(parent, name, raw)
	}
	near := parent.Children()[max(0, index-1)]
	fresh, err := j.fit(raw, j.margin(near))
	if err != nil {
		return nil, err
	}
	fresh = name + fresh
	lead, comma := j.lead(near), ","
	if near.Index() == 0 && !strings.Contains(lead, "\n") {
		lead = " "
	}
	if j.lines {
		lead, comma = "", "\n"
	}
	if index == 0 {
		at := near.entry().Start
		return []Splice{{at, at, fresh + comma + lead}}, nil
	}
	at := near.entry().End
	return []Splice{{at, at, comma + lead + fresh}}, nil
}

func (j *JSON) insertFirst(parent *Node, name, raw string) ([]Splice, error) {
	indent, margin := j.Indent(), j.margin(parent)
	fresh, err := j.fit(raw, margin+indent)
	if err != nil {
		return nil, err
	}
	if j.lines && parent == j.root {
		return []Splice{{parent.Span().Start, parent.Span().End, fresh + "\n"}}, nil
	}
	fresh = name + fresh
	if indent != "" {
		fresh = "\n" + margin + indent + fresh + "\n" + margin
	}
	return []Splice{{parent.Span().Start + 1, parent.Span().End - 1, fresh}}, nil
}

// Move changes places with the sibling that is step further, and says at which index the value
// is then.
func (j *JSON) Move(n *Node, step int) ([]Splice, int) {
	if n.Parent() == nil {
		return nil, 0
	}
	all := n.Parent().Children()
	to := max(0, min(n.Index()+step, len(all)-1))
	if to == n.Index() {
		return nil, to
	}
	order := slices.Clone(all)
	order = slices.Insert(slices.Delete(order, n.Index(), n.Index()+1), to, n)
	return j.arrange(n.Parent(), order), to
}

// Sort puts the keys of an object in order, or the values of an array. With a key it goes by
// that key of each value.
func (j *JSON) Sort(n *Node, key string, down bool) []Splice {
	order := slices.Clone(n.Children())
	of := func(c *Node) string {
		switch {
		case n.Kind() == Object:
			return c.Key()
		case key == "":
			return j.Value(c)
		}
		if v := c.Child(key); v != nil {
			return j.Value(v)
		}
		return ""
	}
	slices.SortStableFunc(order, func(a, b *Node) int {
		if down {
			a, b = b, a
		}
		return Compare(of(a), of(b))
	})
	return j.arrange(n, order)
}

// arrange writes the entries of a parent into the same places in another order, so that the
// commas and spaces between them stay.
func (j *JSON) arrange(parent *Node, order []*Node) []Splice {
	var out []Splice
	for i, c := range parent.Children() {
		if order[i] != c {
			at := c.entry()
			out = append(out, Splice{at.Start, at.End, order[i].entry().Of(j.text)})
		}
	}
	return out
}

// Reformat writes the whole text with an indent, or without one on as few lines as it can.
func (j *JSON) Reformat(indent string) []Splice {
	var b strings.Builder
	if j.lines {
		for _, c := range j.root.Children() {
			j.format(&b, c, "", "\n")
			b.WriteByte('\n')
		}
		return []Splice{{j.root.Span().Start, len(j.text), b.String()}}
	}
	j.format(&b, j.root, indent, "\n")
	return []Splice{{j.root.Span().Start, j.root.Span().End, b.String()}}
}
