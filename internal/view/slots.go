package view

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Slot is one spot of a view, as people read it.
type Slot struct {
	View    string `json:"view"` // the view to change it in
	Address string `json:"slot"`
	Name    string `json:"name,omitempty"`
	Show    string `json:"show"`
	Now     string `json:"now"` // a property, a "text", a view or a number of parts
	Each    string `json:"each,omitempty"`
	When    string `json:"when,omitempty"`
	Style   string `json:"style,omitempty"`
	On      string `json:"on,omitempty"`
	Depth   int    `json:"depth"`
	Used    bool   `json:"used,omitempty"` // it is in a view that the asked one uses
	Says    string `json:"says,omitempty"` // what it shows for a real record

	node map[string]any
}

// Node is the slot's own JSON.
func (s Slot) Node() map[string]any { return s.node }

// Slots lists every slot of a view, and under a slot that uses another view, the slots of
// that one. It also reads a layout that cannot be drawn, so that it can be repaired.
func Slots(rec domain.Record, stored func(id string) (domain.Record, bool)) ([]Slot, error) {
	return listSlots(rec, stored, 0, nil)
}

func listSlots(rec domain.Record, stored func(id string) (domain.Record, bool), depth int, open []string) ([]Slot, error) {
	l, err := ReadLayout(rec.Props["layout"])
	if err != nil {
		return nil, fmt.Errorf("view %s: %w", rec.ID, err)
	}
	open = append(slices.Clone(open), rec.ID)
	all := l.spots()
	var out []Slot
	for i, at := range all {
		s := ReadSlot(at.node)
		s.View, s.Address, s.Depth, s.Used = rec.ID, addressOf(all, i), depth+at.depth, len(open) > 1
		out = append(out, s)
		id, _ := at.node["use"].(string)
		if id == "" || slices.Contains(open, id) {
			continue
		}
		if used, ok := stored(id); ok {
			// A used view that cannot be read is named by the check of its own.
			inner, _ := listSlots(used, stored, s.Depth+1, open)
			out = append(out, inner...)
		}
	}
	return out, nil
}

// ReadSlot reads one slot from its JSON.
func ReadSlot(n map[string]any) Slot {
	s := Slot{node: n}
	s.Name, _ = n["name"].(string)
	s.Show, _ = n["show"].(string)
	s.When, _ = n["when"].(string)
	text, hasText := n["text"].(string)
	use, _ := n["use"].(string)
	parts, _ := n["parts"].([]any)
	switch {
	case use != "":
		s.Show, s.Now = "use", "view "+use
	case hasText:
		s.Now = `"` + strings.ReplaceAll(text, "\n", "⏎") + `"` // a list has one line for each slot
	case n["value"] != nil:
		s.Now = strings.Join(paths(n["value"]), " | ")
	case len(parts) == 1:
		s.Now = "1 part"
	case len(parts) > 0:
		s.Now = fmt.Sprintf("%d parts", len(parts))
	}
	if s.Show == "" {
		s.Show = "text"
		if n["parts"] != nil {
			s.Show = "stack"
		}
	}
	if s.Now == "" && s.Show == "glyph" {
		s.Now = "@icon"
	}
	if s.Now == "" && s.Show == showsSectionHeader {
		if title, ok := n["title"].(string); ok && title != "" {
			s.Now = `"` + strings.ReplaceAll(title, "\n", "⏎") + `"`
		}
	}
	if each, ok := n["each"].(map[string]any); ok {
		if s.Each, _ = each["of"].(string); s.Each == "" {
			s.Each = plainJSON(each)
			if kind, _ := each["kind"].(string); kind != "" {
				s.Each = kind + " records"
			}
		}
	}
	if style, ok := n["style"].(map[string]any); ok {
		s.Style = StyleText(style)
	}
	if on, ok := n["on"].(map[string]any); ok {
		s.On = plainJSON(on)
	}
	return s
}

func paths(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, len(v))
		for i, p := range v {
			out[i] = fmt.Sprint(p)
		}
		return out
	}
	return nil
}

// Paths reads "response|summary" as the value of a slot: one property, or the first of
// several that is not empty.
func Paths(text string) any {
	list := strings.Split(text, "|")
	if len(list) == 1 {
		return strings.TrimSpace(text)
	}
	out := make([]any, len(list))
	for i, p := range list {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

// StyleText writes a style as ParseStyle reads it.
func StyleText(style map[string]any) string {
	var out []string
	for _, k := range slices.SortedFunc(maps.Keys(style), func(a, b string) int {
		return cmp.Or(slices.Index(styleKeys, a)-slices.Index(styleKeys, b), strings.Compare(a, b))
	}) {
		if style[k] == true {
			out = append(out, k)
		} else {
			out = append(out, fmt.Sprintf("%s=%v", k, style[k]))
		}
	}
	return strings.Join(out, " ")
}

// ParseStyle reads "color=amber bold width=12". A key without a value after the = is taken
// off, and one without = is switched on.
func ParseStyle(text string) map[string]any {
	out := map[string]any{}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' }) {
		k, v, given := strings.Cut(word, "=")
		var number int
		switch _, err := fmt.Sscanf(v, "%d", &number); {
		case !given || v == "true":
			out[k] = true
		case v == "":
			out[k] = nil
		case v == "false":
			out[k] = false
		case err == nil && fmt.Sprint(number) == v:
			out[k] = float64(number)
		default:
			out[k] = v
		}
	}
	return out
}

// Option is something that a slot could show.
type Option struct {
	Path   string `json:"path"`
	Group  string `json:"group"` // property, reference or value
	Of     string `json:"of,omitempty"`
	Detail string `json:"detail,omitempty"`
}

var alwaysSays = map[string]string{
	"label": "its name in lists", "icon": "the icon of its noun", "color": "the colour of its noun",
	"linked": "how many records are linked to it", "nearby": "how many records are two links away",
	"dirty":        "how many files of its worktrees are in no commit, where that is known",
	"release":      "the release that its work went out in, or how that goes on; nothing when no branch was handed in for it",
	"answer":       "the last part of its response: of an answer in several parts, the outcome",
	"summary":      "its summary; of a turn without the question in front, for a place that shows the prompt too",
	"tail":         "the last lines on the screen of its pane, where the place offers them (cards of turns do)",
	"note":         "of a turn whose text could not be read from the agent's file: why, and what is shown in its place",
	"more":         "of a turn with several replies whose answer is one short line: '+2 earlier', for a closed card",
	"thread":       "of a turn on the closed card of a thread with several turns: what happened in the last ones, a line each",
	"turns":        "how many turns that thread has, where @thread is offered",
	"earlier":      "of a turn with several replies: how many came before the answer, and the key that opens them",
	"actionBadges": "true when ui.action_badges is on and record views show interactive action badges",
}

// Options lists what one slot could show: the properties of its record, those behind a
// reference, and the @values that this place offers.
func Options(rec domain.Record, address string, lib Library) ([]Option, error) {
	l, err := ReadLayout(rec.Props["layout"])
	if err != nil {
		return nil, err
	}
	_, i, err := l.at(address)
	if err != nil {
		return nil, err
	}
	c, err := newChecker(rec, lib)
	if err != nil {
		return nil, err
	}
	return c.options(i), nil
}

func (c *checker) options(i int) []Option {
	s := c.inside[i]
	of := strings.Join(s.kinds, ", ")
	var out []Option
	for _, name := range c.properties(s.kinds) {
		o := Option{Path: name, Group: "property", Of: of}
		for _, k := range c.declares(s.kinds, name) {
			if ps, _ := c.schemas[k].PropertySpec(name); o.Detail == "" {
				o.Detail = cmp.Or(ps.Description, string(ps.Type))
			}
		}
		out = append(out, o)
	}
	if len(s.kinds) > 0 { // for any noun this would be every property of every noun, many times
		for _, ref := range c.references(s.kinds) {
			to := c.targets(s.kinds, ref)
			for _, name := range c.properties(to) {
				out = append(out, Option{Path: ref + "." + name, Group: "reference", Of: strings.Join(to, ", ")})
			}
		}
	}
	for _, name := range s.vars {
		if !slices.Contains(always, name) {
			out = append(out, Option{Path: "@" + name, Group: "value", Detail: "only here"})
		}
	}
	for _, name := range always {
		out = append(out, Option{Path: "@" + name, Group: "value", Detail: alwaysSays[name]})
	}
	return out
}

// Components are what a slot can be drawn with.
func Components() []string { return append(slices.Clone(holders), values...) }

// StyleHelp says what a style can have.
func StyleHelp() string { return strings.Join(styleKeys, ", ") }
