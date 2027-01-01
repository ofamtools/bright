package view

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-tui/nearest"
)

// Library is what a layout is checked against.
type Library interface {
	Schemas() []domain.NounSchema
	View(id string) (domain.Record, bool)
	ViewIDs() []string
	// Holds is whether a record of one of the nouns has the property. No nouns means any.
	Holds(kinds []string, prop string) bool
	Actions() []string
}

// Finding is something about one slot that is wrong, or worth knowing.
type Finding struct{ Slot, Text string }

func (f Finding) String() string { return f.Slot + ": " + f.Text }

// Report is what a check found.
type Report struct{ problems, notes []Finding }

func (r *Report) wrong(f Finding) { r.problems = append(r.problems, f) }
func (r *Report) note(f Finding)  { r.notes = append(r.notes, f) }

// Problems are the findings that keep a layout from being saved.
func (r Report) Problems() []Finding { return slices.Clone(r.problems) }

// NotesOn are the notes about one slot and what is in it.
func (r Report) NotesOn(address string) []string {
	var out []string
	for _, f := range r.notes {
		if address == Whole || f.Slot == address || strings.HasPrefix(f.Slot, address+".") {
			out = append(out, f.String())
		}
	}
	return out
}

// Added is the problems that were not there before, or nil. Where they are does not count:
// an old problem may have moved.
func (r Report) Added(before Report) error {
	old := map[string]int{}
	for _, f := range before.problems {
		old[f.Text]++
	}
	var lines []string
	for _, f := range r.problems {
		if old[f.Text] > 0 {
			old[f.Text]--
			continue
		}
		lines = append(lines, f.String())
	}
	if len(lines) == 0 {
		return nil
	}
	return errors.New(strings.Join(lines, "\n"))
}

// scope is what a spot can read: the nouns its record may be of (none means any), and the
// @names that only this place offers.
type scope struct{ kinds, vars []string }

// also is a scope with more @names.
func also(s scope, vars ...string) scope {
	return scope{kinds: s.kinds, vars: append(slices.Clone(s.vars), vars...)}
}

// offer is what an `each` source gives: the nouns of its items (nil: any), whether they are
// the record itself, their @names, and the @names of the title of a section.
type offer struct {
	kinds, vars, title []string
	same               bool
}

// offers has every name in sources. The items are made in sources.go and slot_source.go.
var offers = map[string]offer{
	"properties": {same: true, vars: []string{"name", "text", "link"}},
	"linked":     {vars: []string{"edge"}, title: []string{"kind", "plural", "icon", "color"}},
	"nearby":     {vars: []string{"via"}},
	"history":    {same: true, vars: []string{"seq", "time", "event", "fields", "undone"}},
	"tags":       {kinds: []string{"tag"}, vars: []string{"name", "color"}},
	"projects":   {kinds: []string{"project"}},
	"links":      {vars: []string{"edge", "live", "owner", "dotbar"}},
	"lanes":      {kinds: []string{"lane", "run"}, vars: []string{"own", "root", "depth"}, title: []string{"root"}},
	"slots":      {same: true, vars: []string{"slot", "row", "show", "now", "when", "style", "says", "view", "used"}},
	"samples":    {vars: []string{"view"}},
	"subagents":  {kinds: []string{"subagent"}, vars: []string{"state", "name", "since", "source", "below"}},
	"release":    {same: true, vars: []string{"main", "sign", "tone", "name", "says", "when"}, title: []string{"title"}},
	"dirty":      {same: true, vars: []string{"path", "source"}, title: []string{"branch", "total", "lines", "leftOut"}},
}

var (
	// always are the @names of any record.
	always = []string{"label", "icon", "color", "linked", "nearby", "answer", "lastResponse", "summary", "tail", "note", "earlier", "more", "thread", "turns", "dirty", "release", "actionBadges"}
	// common are the properties that any record can have without its noun declaring them.
	common = []string{"id", "kind", "createdAt", "updatedAt", "epoch", "title", "icon", "color", "tags", "starred", "pinned", "archived"}
	// known to `when` besides properties. See keymap.EvalWhen.
	whenFacts = []string{"focused", "page", "majorMode", "dotKind", "dotId", "focusedKind", "focusedId", "overlayKind", "dotFocused", "hasDots", "hasFocus", "atTop", "atBottom", "empty", "filtering", "overlayOpen", "liveAttach", "termVisible"}
	styleKeys = []string{"color", "width", "max", "align", "lines", "gap", "bold", "dim", "italic", "upper", "tight", "fill"}
	wholes    = []string{"width", "max", "lines", "gap"}
	colours   = []string{"noun", "status", "spot", "text", "muted", "dim", "border", "amber", "yellow", "orange", "gold", "emerald", "green", "jade", "teal", "lime", "cyan", "sky", "rose", "crimson", "red", "magenta", "orchid", "pink", "blue", "indigo", "violet", "purple", "accent", "plum", "slate", "zinc"}
	braces    = regexp.MustCompile(`\{[^{}]*\}`)
	onlyKind  = regexp.MustCompile(`^kind\s*==\s*(\w+)$`)
)

// checker reads one layout for one Check.
type checker struct {
	lib     Library
	schemas map[string]domain.NounSchema
	all     []spot
	names   []string // the address of each spot
	inside  []scope  // what the values of each spot can read
	id      string
	report  Report
}

func newChecker(rec domain.Record, lib Library) (*checker, error) {
	c := &checker{lib: lib, id: rec.ID, schemas: map[string]domain.NounSchema{}}
	for _, sc := range lib.Schemas() {
		c.schemas[sc.Kind] = sc
	}
	l, err := ReadLayout(rec.Props["layout"])
	if err != nil {
		return c, err
	}
	c.all = l.spots()
	c.names = addresses(c.all)
	c.inside = make([]scope, len(c.all))
	root := scope{}
	if noun := rec.StringProp("noun"); c.schemas[noun].Kind != "" {
		root.kinds = []string{noun}
	}
	c.walk(0, root)
	return c, nil
}

// Check reads a view's record and says what cannot be drawn as it was meant.
func Check(rec domain.Record, lib Library) Report {
	c, err := newChecker(rec, lib)
	if err != nil {
		return Report{problems: []Finding{{Slot: Whole, Text: strings.TrimPrefix(err.Error(), "layout: ")}}}
	}
	return c.result(rec.StringProp("shape"))
}

func (c *checker) result(shape string) Report {
	if shape == "dots" && !slices.ContainsFunc(c.all, func(s spot) bool {
		return s.node["use"] != nil || (s.node["show"] == "dots" && s.node["each"] != nil)
	}) {
		c.wrong(0, `a view of shape dots needs a slot that lists links, such as {"show": "dots", "each": {"of": "links"}}`)
	}
	return c.report
}

func (c *checker) wrong(i int, format string, args ...any) {
	c.report.wrong(Finding{Slot: c.names[i], Text: fmt.Sprintf(format, args...)})
}

func (c *checker) note(i int, format string, args ...any) {
	c.report.note(Finding{Slot: c.names[i], Text: fmt.Sprintf(format, args...)})
}

// walk checks one spot and what is in it. here is what the spot around it can read.
func (c *checker) walk(i int, here scope) {
	n := c.all[i].node
	show, _ := n["show"].(string)
	allowedKeys := nodeKeys
	if show == showsSectionHeader {
		allowedKeys = append(slices.Clone(nodeKeys), sectionHeaderKeys...)
	}
	for _, k := range slices.Sorted(maps.Keys(n)) {
		if !slices.Contains(allowedKeys, k) {
			c.wrong(i, "a slot has no %q. %s", k, nearest.Possible(k, allowedKeys))
		}
	}
	for _, k := range []string{"name", "show", "text", "use", "when"} {
		if v, ok := n[k]; ok {
			if _, isText := v.(string); !isText {
				c.wrong(i, "%s must be a text", k)
			}
		}
	}
	item, title := c.each(i, n["each"], here)
	when, _ := n["when"].(string)
	c.when(i, when, item)
	for _, clause := range strings.Split(when, "&&") {
		if m := onlyKind.FindStringSubmatch(strings.TrimSpace(clause)); m != nil && !strings.Contains(when, "||") {
			item.kinds = []string{m[1]}
		}
	}
	says := item
	if show == "section" || show == "count" {
		says = also(title, "count")
	}
	c.inside[i] = says

	use, _ := n["use"].(string)
	components := append(slices.Clone(holders), values...)
	parts, hasParts := n["parts"].([]any)
	switch {
	case use != "":
		c.use(i, use)
	case n["parts"] != nil && !hasParts:
		c.wrong(i, "parts must be a list of slots")
	case show == "" && n["parts"] == nil && n["value"] == nil && n["text"] == nil:
		c.wrong(i, "it shows nothing: give it a value, a text, parts, or a view to use")
	case show != "" && !slices.Contains(components, show):
		c.wrong(i, "unknown component %q. %s", show, nearest.Possible(show, components))
	}
	for j, p := range parts {
		if _, ok := p.(map[string]any); !ok {
			c.wrong(i, `part %d must be a slot, such as {"value": "title"}`, j+1)
		}
	}
	switch v := n["value"].(type) {
	case nil:
	case string:
		c.path(i, v, says)
	case []any:
		for _, p := range v {
			if s, ok := p.(string); ok {
				c.path(i, s, says)
			} else {
				c.wrong(i, "value must be a property, or a list of properties")
			}
		}
	default:
		c.wrong(i, "value must be a property, or a list of properties")
	}
	text, _ := n["text"].(string)
	c.text(i, text, says)
	c.style(i, n["style"], says)
	c.keys(i, n["on"])
	if show == showsSectionHeader {
		c.checkSectionHeader(i, n, says)
	}
	for _, child := range c.all[i].parts {
		c.walk(child, item)
	}
}

// each is what the items of a spot can read, and what the title over them can.
func (c *checker) each(i int, raw any, here scope) (item, title scope) {
	if raw == nil {
		return here, here
	}
	each, ok := raw.(map[string]any)
	if !ok {
		c.wrong(i, `each must be an object: {"of": "linked"}, or a query such as {"kind": "task"}`)
		return here, here
	}
	if of, _ := each["of"].(string); of != "" {
		if !slices.Contains(sources, of) {
			c.wrong(i, "each cannot list %q. %s Or a query, such as {\"kind\": \"task\"}", of, nearest.Possible(of, sources))
			return scope{}, here
		}
		o := offers[of]
		item = scope{kinds: o.kinds, vars: o.vars}
		if o.same {
			item.kinds = here.kinds
		}
		return item, also(here, o.title...)
	}
	b, _ := json.Marshal(each)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var q domain.Query
	if err := dec.Decode(&q); err != nil {
		c.wrong(i, "each: %s. A query has kind, filters, search, tag, sortBy, desc, limit, includeArchived", strings.TrimPrefix(err.Error(), "json: "))
		return scope{}, here
	}
	if q.Kind == "" {
		c.wrong(i, `each needs {"of": ...} or a kind. %s`, nearest.Possible("", sources))
		return scope{}, here
	}
	item = scope{kinds: []string{q.Kind}}
	if strings.ContainsAny(q.Kind, "${") {
		return scope{}, here
	}
	if c.schemas[q.Kind].Kind == "" && !c.lib.Holds(item.kinds, "") {
		c.wrong(i, "there is no noun %q. %s", q.Kind, nearest.Possible(q.Kind, slices.Collect(maps.Keys(c.schemas))))
		return scope{}, here
	}
	for _, prop := range slices.Sorted(maps.Keys(q.Filters)) {
		c.path(i, prop, item)
		if name, ok := strings.CutPrefix(q.Filters[prop], "$"); ok {
			c.path(i, name, here)
		} else {
			c.text(i, q.Filters[prop], here)
		}
	}
	if q.SortBy != "" {
		c.path(i, q.SortBy, item)
	}
	return item, here
}

// use follows the views that a view draws, to see that they are there and end.
func (c *checker) use(i int, id string) {
	if _, ok := c.lib.View(id); !ok && id != c.id {
		c.wrong(i, "there is no view %q. %s", id, nearest.Possible(id, c.lib.ViewIDs()))
		return
	}
	var circle func(id string, open []string) []string
	circle = func(id string, open []string) []string {
		open = append(slices.Clone(open), id)
		if id == c.id {
			return open
		}
		rec, _ := c.lib.View(id)
		for _, next := range Uses(rec) {
			if !slices.Contains(open, next) {
				if found := circle(next, open); found != nil {
					return found
				}
			}
		}
		return nil
	}
	if chain := circle(id, nil); chain != nil {
		c.wrong(i, "view %q would use itself (%s > %s)", c.id, c.id, strings.Join(chain, " > "))
	}
}

// Uses are the views that a view draws in its slots.
func Uses(rec domain.Record) []string {
	l, err := ReadLayout(rec.Props["layout"])
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range l.spots() {
		if id, _ := s.node["use"].(string); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// text checks every {path} in a text.
func (c *checker) text(i int, text string, s scope) {
	for _, m := range braces.FindAllString(text, -1) {
		for _, p := range strings.Split(m[1:len(m)-1], "|") {
			c.path(i, p, s)
		}
	}
	switch rest := braces.ReplaceAllString(text, ""); {
	case strings.Contains(rest, "{"):
		c.wrong(i, "the text %q opens a { without a } after it. Write {title}, or {summary|title} for the first that has a value", text)
	case strings.Contains(rest, "}"):
		c.note(i, "the text %q has a } without a {, which is shown as it is", text)
	}
}

// declares are the nouns, of the given ones or of all, that declare a property.
func (c *checker) declares(kinds []string, prop string) []string {
	if kinds == nil {
		kinds = slices.Sorted(maps.Keys(c.schemas))
	}
	var out []string
	for _, k := range kinds {
		if _, ok := c.schemas[k].PropertySpec(prop); ok {
			out = append(out, k)
		}
	}
	return out
}

// targets are the nouns that a reference property leads to.
func (c *checker) targets(kinds []string, prop string) []string {
	b := &binder{schemas: c.schemas}
	if kinds == nil {
		kinds = slices.Sorted(maps.Keys(c.schemas))
	}
	var out []string
	for _, k := range kinds {
		if to := b.target(k, prop); to != "" && !slices.Contains(out, to) {
			out = append(out, to)
		}
	}
	return out
}

// path checks one value: a property, one through references, an @name or a 'literal'.
func (c *checker) path(i int, p string, s scope) {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && p[0] == '\'' && p[len(p)-1] == '\'' {
		return
	}
	if p == "" {
		c.wrong(i, "there is an empty property name")
		return
	}
	if name, ok := strings.CutPrefix(p, "@"); ok {
		c.at(i, name, s, append(slices.Clone(always), s.vars...))
		return
	}
	kinds := s.kinds
	names := strings.Split(p, ".")
	for _, name := range names[:len(names)-1] {
		to := c.targets(kinds, name)
		if len(to) == 0 {
			if c.prop(i, name, kinds) {
				c.wrong(i, "%q leads nowhere: %s is not a reference. %s", p, name, nearest.Possible(name, c.references(kinds)))
			}
			return
		}
		kinds = to
	}
	c.prop(i, names[len(names)-1], kinds)
}

// at checks an @name against those that can be read here.
func (c *checker) at(i int, name string, s scope, here []string) {
	if slices.Contains(here, name) {
		return
	}
	all := slices.Clone(always)
	var where []string
	for _, of := range slices.Sorted(maps.Keys(offers)) {
		o := offers[of]
		all = append(append(all, o.vars...), o.title...)
		if slices.Contains(o.vars, name) || slices.Contains(o.title, name) {
			where = append(where, of)
		}
	}
	if len(where) == 0 && name != "count" {
		c.wrong(i, "there is no @%s. %s", name, nearest.Possible("@"+name, atNames(append(all, "count"))))
		return
	}
	if name == "count" {
		where = []string{"a section title or a count"}
	}
	c.note(i, "@%s says something only in %s", name, strings.Join(where, ", "))
}

func atNames(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "@" + n
	}
	return out
}

// prop checks one property name. It is false when nothing has it.
func (c *checker) prop(i int, name string, kinds []string) bool {
	if slices.Contains(common, name) || len(c.declares(kinds, name)) > 0 {
		return true
	}
	of := "any noun"
	if len(kinds) > 0 {
		of = strings.Join(kinds, " or ")
	}
	if c.lib.Holds(kinds, name) {
		c.note(i, "%s does not declare %q, but records have it", of, name)
		return true
	}
	if others := c.declares(nil, name); len(others) > 0 {
		c.note(i, "%s has no %q, so this stays empty. It is declared by %s", of, name, strings.Join(others[:min(4, len(others))], ", "))
		return true
	}
	hint := ""
	if strings.ContainsAny(name, " {}") {
		hint = " For words of your own, or several properties in one line, use text."
	}
	c.wrong(i, "unknown property %q of %s.%s %s", name, of, hint, nearest.Possible(name, c.properties(kinds)))
	return false
}

func (c *checker) properties(kinds []string) []string {
	if kinds == nil {
		kinds = slices.Collect(maps.Keys(c.schemas))
	}
	out := []string{"id", "kind", "createdAt", "updatedAt", "tags"}
	for _, k := range kinds {
		for _, ps := range c.schemas[k].Properties {
			out = append(out, ps.Name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (c *checker) references(kinds []string) []string {
	return slices.DeleteFunc(c.properties(kinds), func(name string) bool { return len(c.targets(kinds, name)) == 0 })
}

// when checks the grammar of the key bindings, and the names in it.
func (c *checker) when(i int, when string, s scope) {
	if strings.TrimSpace(when) == "" {
		return
	}
	bad := func(why string) {
		c.wrong(i, "when %q cannot be read: %s. Write status==done, status!=done, body or !body, and join them with && or ||", when, why)
	}
	for _, m := range braces.FindAllString(when, -1) {
		c.text(i, m, s)
	}
	bare := braces.ReplaceAllString(when, "{}")
	if strings.ContainsAny(strings.ReplaceAll(bare, "{}", ""), "{}") {
		bad("a { and its } do not match")
		return
	}
	for _, clause := range strings.FieldsFunc(strings.NewReplacer("&&", "\x00", "||", "\x00").Replace(" "+bare+" "), func(r rune) bool { return r == 0 }) {
		clause = strings.TrimSpace(clause)
		left, _, compares := strings.Cut(strings.Replace(clause, "!=", "==", 1), "==")
		name := strings.TrimSpace(left)
		if !compares {
			name = strings.TrimSpace(strings.TrimPrefix(name, "!"))
		}
		switch {
		case clause == "" || name == "":
			bad("there is a part without a name")
			return
		case strings.ContainsAny(name, "=&|<>! "):
			bad(fmt.Sprintf("%q is not a comparison", clause))
			return
		case strings.Contains(name, "{}") || strings.HasPrefix(name, "minor:") || slices.Contains(whenFacts, name):
		case strings.HasPrefix(name, "@"):
			if slices.Contains(always, name[1:]) && !slices.Contains(s.vars, name[1:]) {
				c.wrong(i, "when reads %s only as {%s}", name, name)
				continue
			}
			c.at(i, name[1:], s, append(slices.Clone(s.vars), "count"))
		case strings.Contains(name, "."):
			c.wrong(i, "when reads a value through a reference only as {%s}", name)
		default:
			c.prop(i, name, s.kinds)
		}
	}
}

func (c *checker) style(i int, raw any, s scope) {
	if raw == nil {
		return
	}
	style, ok := raw.(map[string]any)
	if !ok {
		c.wrong(i, `style must be an object such as {"color": "amber", "bold": true}`)
		return
	}
	for _, k := range slices.Sorted(maps.Keys(style)) {
		v := style[k]
		text, _ := v.(string)
		switch {
		case !slices.Contains(styleKeys, k):
			c.wrong(i, "style has no %q. %s", k, nearest.Possible(k, styleKeys))
		case k == "color" && strings.Contains(text, "{"):
			c.text(i, text, s)
		case k == "color":
			if _, isStatus := domain.LookupStatusIndicator(text); !isStatus && !slices.Contains(colours, strings.ToLower(text)) {
				c.wrong(i, "unknown colour %q. %s", cmp.Or(text, fmt.Sprint(v)), nearest.Possible(text, colours))
			}
		case k == "align":
			if text != "left" && text != "right" {
				c.wrong(i, "align is left or right, not %v", v)
			}
		case slices.Contains(wholes, k):
			if f, ok := v.(float64); !ok || f != float64(int(f)) {
				c.wrong(i, "%s must be a whole number, not %v", k, v)
			}
		default:
			if _, ok := v.(bool); !ok {
				c.wrong(i, "%s is true or false, not %v", k, v)
			}
		}
	}
}

// keys checks what the keys of a spot do.
func (c *checker) keys(i int, raw any) {
	if raw == nil {
		return
	}
	on, ok := raw.(map[string]any)
	if !ok {
		c.wrong(i, `on must be an object such as {"enter": "task.cycle_status"}`)
		return
	}
	for _, key := range slices.Sorted(maps.Keys(on)) {
		if key != "enter" {
			c.wrong(i, "a slot can only have a key for enter, not %q", key)
			continue
		}
		id, _ := on[key].(string)
		if m, ok := on[key].(map[string]any); ok {
			id, _ = m["action"].(string)
		}
		if actions := c.lib.Actions(); !slices.Contains(actions, id) {
			c.wrong(i, "there is no action %q. %s", id, nearest.Possible(id, actions))
		}
	}
}
