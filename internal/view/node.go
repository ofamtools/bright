package view

import (
	"encoding/json"
	"fmt"
	"strings"
)

// holders arrange other nodes, values draw one thing, and sources are what `each` may ask
// the record itself for.
var (
	holders = []string{"line", "stack", "section"}
	values  = []string{"text", "badge", "button", "glyph", "count", "spots", "markdown", "rule", "dots", showsFile, showsSectionHeader}
	sources = []string{"properties", "linked", "nearby", "history", "tags", "projects", "links", "lanes", "slots", "samples", "dirty", "release", "subagents"}
)

// node is one spot of a layout, as its JSON says it. See docs/spec-view-record.md.
type node struct {
	path, name, show, text, use, when string
	value                             []string
	of                                string         // each: something the record already has
	query                             map[string]any // each: a domain.Query with $id and $prop
	repeats                           bool
	parts                             []node
	on                                map[string]action
	color, align                      string
	width, max, lines, gap            int
	bold, dim, italic, upper, tight   bool
	fill                              bool // a spot fills its cell with its colour
	sectionHdr                        sectionHeaderSpec
}

// action is what a key does on a spot.
type action struct {
	id   string
	args map[string]any
}

// parseNode reads one node and the nodes inside it. path names it in error messages.
func parseNode(raw any, path string) (node, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return node{}, fmt.Errorf("%s: a node is an object such as {\"show\": \"text\"}", path)
	}
	n := node{path: path, gap: -1}
	n.name, _ = m["name"].(string)
	if n.name != "" {
		n.path += " (" + n.name + ")"
	}
	n.show, _ = m["show"].(string)
	n.text, _ = m["text"].(string)
	n.use, _ = m["use"].(string)
	n.when, _ = m["when"].(string)
	switch v := m["value"].(type) {
	case string:
		n.value = []string{v}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				n.value = append(n.value, s)
			}
		}
	}
	if each, ok := m["each"].(map[string]any); ok {
		n.repeats = true
		if n.of, _ = each["of"].(string); n.of == "" {
			n.query = each
		} else if !known(sources, n.of) {
			return node{}, fmt.Errorf("%s: each cannot list %q; it can list %s, or a query such as {\"kind\": \"task\"}", n.path, n.of, strings.Join(sources, ", "))
		}
	} else if m["each"] != nil {
		return node{}, fmt.Errorf("%s: each is an object: a query, or {\"of\": \"linked\"}", n.path)
	}
	switch {
	case n.use != "":
		n.show = "use"
	case n.show == "" && m["parts"] != nil:
		n.show = "stack"
	case n.show == "" && (n.text != "" || len(n.value) > 0):
		n.show = "text"
	case n.show == "split" || n.show == "tabs":
		return node{}, fmt.Errorf("%s: %q is not built yet", n.path, n.show)
	case !known(holders, n.show) && !known(values, n.show):
		return node{}, fmt.Errorf("%s: unknown component %q", n.path, n.show)
	}
	if n.show == showsSectionHeader {
		n.sectionHdr = parseSectionHeaderProps(m)
	}
	if parts, ok := m["parts"].([]any); ok {
		for i, p := range parts {
			sub, err := parseNode(p, fmt.Sprintf("%s.parts[%d]", path, i))
			if err != nil {
				return node{}, err
			}
			n.parts = append(n.parts, sub)
		}
	}
	if st, ok := m["style"].(map[string]any); ok {
		n.color, _ = st["color"].(string)
		n.align, _ = st["align"].(string)
		n.width, n.max, n.lines = whole(st["width"], 0), whole(st["max"], 0), whole(st["lines"], 0)
		n.gap = whole(st["gap"], -1)
		n.bold, _ = st["bold"].(bool)
		n.dim, _ = st["dim"].(bool)
		n.italic, _ = st["italic"].(bool)
		n.upper, _ = st["upper"].(bool)
		n.tight, _ = st["tight"].(bool)
		n.fill, _ = st["fill"].(bool)
	}
	if on, ok := m["on"].(map[string]any); ok {
		n.on = map[string]action{}
		for key, v := range on {
			switch a := v.(type) {
			case string:
				n.on[key] = action{id: a}
			case map[string]any:
				id, _ := a["action"].(string)
				args, _ := a["args"].(map[string]any)
				n.on[key] = action{id: id, args: args}
			}
		}
	}
	return n, nil
}

// parseLayout reads a view's layout property, which is JSON or a text of JSON.
func parseLayout(raw any) (node, error) {
	if text, ok := raw.(string); ok {
		if strings.TrimSpace(text) == "" {
			raw = nil
		} else if err := json.Unmarshal([]byte(text), &raw); err != nil {
			return node{}, fmt.Errorf("layout: bad JSON: %v", err)
		}
	}
	if raw == nil {
		return node{}, fmt.Errorf("layout: there is none")
	}
	return parseNode(raw, "layout")
}

func known(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

func whole(v any, fallback int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return fallback
}
