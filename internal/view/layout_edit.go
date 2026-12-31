package view

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/o-tui/nearest"
)

// Whole is the address of the outermost node, unless a slot has that name.
const Whole = "layout"

// Layout is a layout as its JSON says it, so that one slot can change while the rest stays
// as it was written.
type Layout struct{ root map[string]any }

// spot is one node of a Layout: which part it is, of which other node.
type spot struct {
	node   map[string]any
	parent int // in the list of spots, -1 for the outermost
	index  int // among the parent's parts
	depth  int
	parts  []int // the spots of its parts
}

// ReadLayout copies a layout property, which is JSON or a text of JSON.
func ReadLayout(raw any) (Layout, error) {
	text, ok := raw.(string)
	if !ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return Layout{}, err
		}
		text = string(b)
	}
	if strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "null" {
		return Layout{}, errors.New("layout: there is none")
	}
	var node any
	if err := json.Unmarshal([]byte(text), &node); err != nil {
		return Layout{}, fmt.Errorf("layout: bad JSON: %v", err)
	}
	root, ok := node.(map[string]any)
	if !ok {
		return Layout{}, errors.New(`layout: a layout is an object such as {"show": "stack", "parts": []}`)
	}
	return Layout{root: root}, nil
}

// JSON is the layout as the view's record holds it.
func (l Layout) JSON() map[string]any { return l.root }

// spots lists every node, each before its parts.
func (l Layout) spots() []spot {
	var out []spot
	var walk func(node map[string]any, parent, index, depth int) int
	walk = func(node map[string]any, parent, index, depth int) int {
		at := len(out)
		out = append(out, spot{node: node, parent: parent, index: index, depth: depth})
		parts, _ := node["parts"].([]any)
		for i, p := range parts {
			if m, ok := p.(map[string]any); ok {
				child := walk(m, at, i, depth+1)
				out[at].parts = append(out[at].parts, child)
			}
		}
		return at
	}
	walk(l.root, -1, 0, 0)
	return out
}

// find is every spot that an address fits. A name fits a spot anywhere below the one before
// it, and a number the n-th part of the one before it.
func find(all []spot, address string) []int {
	segs := strings.Split(strings.TrimSpace(address), ".")
	named := func(i int, name string) bool { return all[i].node["name"] == name }
	below := func(i, top int) bool {
		for i = all[i].parent; i >= 0; i = all[i].parent {
			if i == top {
				return true
			}
		}
		return false
	}
	var at []int
	for n, seg := range segs {
		var next []int
		num, numErr := strconv.Atoi(seg)
		for i := range all {
			fits := false
			switch {
			case numErr == nil && n == 0:
				fits = all[i].parent == 0 && all[i].index == num-1
			case numErr == nil:
				fits = slices.Contains(at, all[i].parent) && all[i].index == num-1
			case n == 0:
				fits = named(i, seg)
			default:
				fits = named(i, seg) && slices.ContainsFunc(at, func(top int) bool { return below(i, top) })
			}
			if fits {
				next = append(next, i)
			}
		}
		if n == 0 && seg == Whole && len(next) == 0 {
			next = []int{0}
		}
		at = next
	}
	return at
}

// addressOf is the address that fits only this spot: its name, or with the name of a spot
// around it, preferably one that has its name alone (worktrees.branch, not row.branch).
func addressOf(all []spot, i int) string {
	only := func(address string) bool { at := find(all, address); return len(at) == 1 && at[0] == i }
	name, _ := all[i].node["name"].(string)
	if usableName(name) {
		if only(name) {
			return name
		}
		repeated := ""
		for up := all[i].parent; up >= 0; up = all[up].parent {
			around, _ := all[up].node["name"].(string)
			if !usableName(around) || !only(around+"."+name) {
				continue
			}
			if len(find(all, around)) == 1 {
				return around + "." + name
			}
			repeated = cmp.Or(repeated, around+"."+name)
		}
		if repeated != "" {
			return repeated
		}
	}
	switch p := all[i].parent; {
	case p < 0:
		return Whole
	case p == 0:
		return strconv.Itoa(all[i].index + 1)
	default:
		return addressOf(all, p) + "." + strconv.Itoa(all[i].index+1)
	}
}

func usableName(name string) bool {
	_, err := strconv.Atoi(name)
	return name != "" && err != nil && !strings.ContainsAny(name, ". \t\n")
}

func addresses(all []spot) []string {
	out := make([]string, len(all))
	for i := range all {
		out[i] = addressOf(all, i)
	}
	return out
}

// NoSlot is the error for an address that fits nothing.
type NoSlot struct {
	address string
	names   []string
}

// Address is what was asked for.
func (e NoSlot) Address() string { return e.address }

func (e NoSlot) Error() string {
	return fmt.Sprintf("there is no slot %q. %s", e.address, nearest.Possible(e.address, e.names))
}

// at is the one spot that has the address.
func (l Layout) at(address string) ([]spot, int, error) {
	all := l.spots()
	hits := find(all, address)
	switch len(hits) {
	case 1:
		return all, hits[0], nil
	case 0:
		return nil, 0, NoSlot{address: address, names: addresses(all)}
	}
	var full []string
	for _, i := range hits {
		full = append(full, addressOf(all, i))
	}
	return nil, 0, fmt.Errorf("%q fits %d slots: %s", address, len(hits), strings.Join(full, ", "))
}

// Address is the shortest address of a slot, for any address that fits it.
func (l Layout) Address(address string) (string, error) {
	all, i, err := l.at(address)
	if err != nil {
		return "", err
	}
	return addressOf(all, i), nil
}

// Place is where a slot is, in numbers: 2.3. It stays when the slot gets another name.
func (l Layout) Place(address string) (string, error) {
	all, i, err := l.at(address)
	if err != nil {
		return "", err
	}
	place := ""
	for ; all[i].parent >= 0; i = all[i].parent {
		place = "." + strconv.Itoa(all[i].index+1) + place
	}
	return Whole + place, nil
}

// Beside is the address of the slot that is step places further in the same parts, or "".
func (l Layout) Beside(address string, step int) string {
	all, i, err := l.at(address)
	if err != nil || all[i].parent < 0 {
		return ""
	}
	for j, s := range all {
		if s.parent == all[i].parent && s.index == all[i].index+step {
			return addressOf(all, j)
		}
	}
	return ""
}

// Node is a copy of one slot's JSON.
func (l Layout) Node(address string) (map[string]any, error) {
	all, i, err := l.at(address)
	if err != nil {
		return nil, err
	}
	node, err := ReadLayout(all[i].node)
	return node.root, err
}

// Set changes the given keys of one slot and takes the keys in clear off. What the slot can
// no longer use goes too, and is returned: a field has no parts, a used view has no text.
func (l Layout) Set(address string, change map[string]any, clear []string) (gone []string, err error) {
	all, i, err := l.at(address)
	if err != nil {
		return nil, err
	}
	node := all[i].node
	drop := func(keys ...string) {
		for _, k := range keys {
			if _, has := node[k]; has {
				if _, given := change[k]; !given {
					delete(node, k)
					gone = append(gone, k)
				}
			}
		}
	}
	section := node["show"] == "section"
	leaf := func() { // it says something itself now
		drop("use")
		if !section {
			drop("parts")
			if show, _ := node["show"].(string); show != "" && (known(holders, show) || show == "rule" || show == "dots") {
				drop("show")
			}
		}
	}
	switch {
	case change["use"] != nil:
		drop("show", "value", "text", "each", "parts", "style", "on")
	case change["value"] != nil:
		drop("text")
		leaf()
	case change["text"] != nil:
		drop("value")
		leaf()
	case change["parts"] != nil:
		drop("use")
		if show, _ := node["show"].(string); !known(holders, show) && show != "spots" {
			drop("value", "text")
			if change["show"] == nil {
				node["show"] = "line"
			}
		}
	}
	for k, v := range change {
		if style, ok := v.(map[string]any); ok && k == "style" {
			v = merged(node["style"], style)
		}
		node[k] = v
	}
	for _, k := range clear {
		if _, has := node[k]; !has {
			return nil, fmt.Errorf("%s has no %q to take off. It has: %s", address, k, strings.Join(slices.Sorted(maps.Keys(node)), ", "))
		}
		delete(node, k)
	}
	if style, ok := node["style"].(map[string]any); ok && len(style) == 0 {
		delete(node, "style")
	}
	return gone, nil
}

// merged is a style with some of its keys changed. A null takes a key off.
func merged(old any, change map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := old.(map[string]any); ok {
		maps.Copy(out, m)
	}
	for k, v := range change {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// Target is where a slot goes: into another one, or before or after it. All empty is the end
// of the layout.
type Target struct{ Into, Before, After string }

// place finds the node that gets the part, and where among its parts.
func (l Layout) place(to Target) (map[string]any, int, error) {
	address := cmp.Or(to.Before, to.After)
	if address == "" {
		all, i, err := l.at(cmp.Or(to.Into, Whole))
		if err != nil {
			return nil, 0, err
		}
		show, _ := all[i].node["show"].(string)
		parts, _ := all[i].node["parts"].([]any)
		if len(parts) == 0 && !known(holders, show) {
			return nil, 0, fmt.Errorf("%s holds no other slots: put it --before or --after that one, or give it --parts", addressOf(all, i))
		}
		return all[i].node, len(parts), nil
	}
	all, i, err := l.at(address)
	if err != nil {
		return nil, 0, err
	}
	if all[i].parent < 0 {
		return nil, 0, fmt.Errorf("%s is the whole layout: there is no place beside it, use --into", address)
	}
	at := all[i].index
	if to.Before == "" {
		at++
	}
	return all[all[i].parent].node, at, nil
}

func insert(holder map[string]any, at int, node map[string]any) {
	parts, _ := holder["parts"].([]any)
	holder["parts"] = slices.Insert(slices.Clone(parts), min(at, len(parts)), any(node))
}

// Add puts a new slot in and returns its address.
func (l Layout) Add(to Target, node map[string]any) (string, error) {
	holder, at, err := l.place(to)
	if err != nil {
		return "", err
	}
	insert(holder, at, node)
	return l.addressOfNode(holder, at), nil
}

func (l Layout) addressOfNode(holder map[string]any, at int) string {
	all := l.spots()
	for i, s := range all {
		if s.parent >= 0 && s.index == at && sameNode(all[s.parent].node, holder) {
			return addressOf(all, i)
		}
	}
	return Whole
}

func sameNode(a, b map[string]any) bool {
	return fmt.Sprintf("%p", a) == fmt.Sprintf("%p", b)
}

// Remove takes a slot out, with all that is in it.
func (l Layout) Remove(address string) (map[string]any, error) {
	all, i, err := l.at(address)
	if err != nil {
		return nil, err
	}
	if all[i].parent < 0 {
		return nil, errors.New("that is the whole layout: a view needs one")
	}
	holder := all[all[i].parent].node
	holder["parts"] = slices.Delete(slices.Clone(holder["parts"].([]any)), all[i].index, all[i].index+1)
	return all[i].node, nil
}

// Move puts a slot, with all that is in it, somewhere else, and returns its new address.
func (l Layout) Move(address string, to Target) (string, error) {
	all, i, err := l.at(address)
	if err != nil {
		return "", err
	}
	holder, at, err := l.place(to)
	if err != nil {
		return "", err
	}
	if all[i].parent < 0 {
		return "", errors.New("that is the whole layout: it cannot move")
	}
	for up := slices.IndexFunc(all, func(s spot) bool { return sameNode(s.node, holder) }); up >= 0; up = all[up].parent {
		if up == i {
			return "", fmt.Errorf("%s cannot move into itself", address)
		}
	}
	from := all[all[i].parent].node
	if sameNode(from, holder) && all[i].index < at {
		at--
	}
	if _, err := l.Remove(addressOf(all, i)); err != nil {
		return "", err
	}
	insert(holder, at, all[i].node)
	return l.addressOfNode(holder, at), nil
}

// Restore puts one slot back as another layout has it. A slot that is gone goes back in the
// place it had there.
func (l Layout) Restore(address string, from Layout) error {
	theirs, was, err := from.at(address)
	if err != nil {
		return err
	}
	node, err := from.Node(address)
	if err != nil {
		return err
	}
	if mine, i, err := l.at(address); err == nil {
		clear(mine[i].node)
		maps.Copy(mine[i].node, node)
		return nil
	}
	up := addressOf(theirs, theirs[was].parent)
	mine, i, err := l.at(up)
	if err != nil {
		return fmt.Errorf("%s was in %s, which is not here any more: reset that, or the whole view", address, up)
	}
	insert(mine[i].node, theirs[was].index, node)
	return nil
}

// The order in which a view and its nodes write their keys.
var (
	nodeKeys = []string{"name", "show", "value", "use", "text", "when", "each", "style", "on", "parts"}
	viewKeys = []string{"id", "title", "noun", "shape", "description", "template", "mark", "layout"}
)

// Format writes a view as people read it: one slot on each line.
func Format(props map[string]any) string {
	var b strings.Builder
	b.WriteString("{\n")
	first := true
	for _, k := range viewKeys {
		v, ok := props[k]
		if !ok || v == nil || v == "" {
			continue
		}
		if !first {
			b.WriteString(",\n")
		}
		first = false
		b.WriteString("  " + plainJSON(k) + ": ")
		if k == "layout" {
			if node, ok := v.(map[string]any); ok {
				writeNode(&b, node, "  ")
			} else if l, err := ReadLayout(v); err == nil {
				writeNode(&b, l.JSON(), "  ")
			} else {
				b.WriteString(plainJSON(v))
			}
		} else {
			b.WriteString(plainJSON(v))
		}
	}
	b.WriteString("\n}\n")
	return b.String()
}

func writeNode(b *strings.Builder, node map[string]any, indent string) {
	ordered := nodeKeys
	if node["show"] == showsSectionHeader {
		ordered = append(slices.Clone(nodeKeys), sectionHeaderKeys...)
	}
	place := func(key string) int { // a key that is not known comes last
		if i := slices.Index(ordered, key); i >= 0 {
			return i
		}
		return len(ordered)
	}
	keys := slices.SortedFunc(maps.Keys(node), func(x, y string) int {
		return cmp.Or(place(x)-place(y), strings.Compare(x, y))
	})
	b.WriteString("{ ")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(plainJSON(k) + ": ")
		parts, isParts := node[k].([]any)
		if k != "parts" || !isParts || len(parts) == 0 {
			b.WriteString(plainJSON(node[k]))
			continue
		}
		b.WriteString("[\n")
		for j, p := range parts {
			b.WriteString(indent + "  ")
			if m, ok := p.(map[string]any); ok {
				writeNode(b, m, indent+"  ")
			} else {
				b.WriteString(plainJSON(p))
			}
			if j < len(parts)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	}
	b.WriteString(" }")
}

// plainJSON is one line of JSON that keeps < > and & as they are.
func plainJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimSpace(b.String())
}
