package view

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/view/chip"
)

// item is what a node is drawing right now: a record, and what an `each` said about it.
// vars are read as @name. prop, open and change belong to the spot the item becomes.
type item struct {
	rec    domain.Record
	vars   map[string]string
	prop   string
	open   domain.Ref
	home   domain.Ref // enter goes there instead, where that record is worked on
	change *domain.ChangeSet
	dot    *domain.DotSpec
	file   *domain.ChangedFile
	source domain.FileSource // of file
}

// group is one batch of items from an `each`. A section makes one section of each.
type group struct {
	vars  map[string]string
	items []item
}

// binder does the reading for one Bind.
type binder struct {
	src         Source
	facts       domain.Facts
	root        domain.Record
	schemas     map[string]domain.NounSchema
	graph       *page.Graph
	laneIdx     *domain.LaneIndex
	cache       *Cache
	using       []string
	builtinOnly bool
	err         error
	chips       chip.Collector
}

func (b *binder) setRow(sec, row int)       { b.chips.SetRow(sec, row) }
func (b *binder) boundActions() []chip.Item { return b.chips.Items() }
func (b *binder) addAction(show, label string, a action) chip.Ref {
	return b.chips.Add(show, label, a.id, a.args)
}

func newBinder(src Source, facts domain.Facts, rec domain.Record, builtinOnly bool) *binder {
	return newCachedBinder(src, facts, rec, builtinOnly, nil)
}

func newCachedBinder(src Source, facts domain.Facts, rec domain.Record, builtinOnly bool, cache *Cache) *binder {
	var schemas map[string]domain.NounSchema
	if cache != nil {
		schemas = cache.schemaMap(src)
	} else {
		schemas = map[string]domain.NounSchema{}
		for _, sc := range src.Schemas() {
			schemas[sc.Kind] = sc
		}
	}
	return &binder{src: src, facts: facts, root: rec, builtinOnly: builtinOnly, schemas: schemas, cache: cache}
}

// markdownStyle is how the Markdown of a view is laid out.
func (b *binder) markdownStyle() MarkdownStyle { return ReadingStyle(b.src, false) }

func (b *binder) whole() item    { return item{rec: b.root} }
func (b *binder) failure() error { return b.err }

// withPills is a text with its references as pills.
func (b *binder) withPills(text string) string { return refpill.For(b.src).Show(text) }

func (b *binder) fail(format string, args ...any) {
	if b.err == nil {
		b.err = fmt.Errorf(format, args...)
	}
}

// enter opens the view that a node uses. A view that uses itself, however far down, would
// never end, so it is an error.
func (b *binder) enter(id, from string) (node, bool) {
	for _, open := range b.using {
		if open == id {
			b.fail("%s: view %q uses itself (%s)", from, id, strings.Join(append(b.using, id), " > "))
			return node{}, false
		}
	}
	b.using = append(b.using, id)
	if from == "" {
		return node{}, true // the view being bound
	}
	if b.cache != nil {
		v, err := b.cache.parse(b.src, id, b.builtinOnly)
		if err != nil {
			b.fail("%s: %w", from, err)
			return node{}, false
		}
		return v.rootNode(), true
	}
	rec, ok := lookup(b.src, id, b.builtinOnly)
	if !ok {
		b.fail("%s: there is no view %q to use", from, id)
		return node{}, false
	}
	root, err := parseLayout(rec.Props["layout"])
	if err != nil {
		b.fail("%s: view %s: %w", from, id, err)
		return node{}, false
	}
	return root, true
}

func (b *binder) leave() { b.using = b.using[:len(b.using)-1] }

func (b *binder) graphOf(rec domain.Record) page.Graph {
	if rec.Ref() != b.root.Ref() {
		return b.src.Graph(rec.Ref(), 1)
	}
	if b.graph == nil {
		depth := 1
		if b.src.Flag("ui.show_2hop", true) {
			depth = 2
		}
		g := b.src.Graph(rec.Ref(), depth)
		b.graph = &g
	}
	return *b.graph
}

// conventions are the reference properties that older nouns never declared.
var conventions = map[string]string{
	"taskId": "task", "paneId": "pane", "activePaneId": "pane", "pipelineId": "pipeline",
	"defaultPipelineId": "pipeline", "runId": "run", "turnId": "turn", "harness": "harness", "profileId": "profile",
}

// lastPaneResponse returns the newest non-empty agent response on the same pane as rec.
func (b *binder) lastPaneResponse(rec domain.Record) string {
	if rec.Kind != "turn" {
		return ""
	}
	pid := strings.TrimSpace(rec.StringProp("paneId"))
	if pid == "" {
		return ""
	}
	var bestAgent, bestAny domain.Record
	newer := func(a, prev domain.Record) bool {
		if prev.ID == "" {
			return true
		}
		if d := a.CreatedAt.Compare(prev.CreatedAt); d != 0 {
			return d > 0
		}
		return a.ID > prev.ID
	}
	for tr := range b.src.Records("turn") {
		if strings.TrimSpace(tr.StringProp("paneId")) != pid {
			continue
		}
		if strings.TrimSpace(domain.AnswerOf(tr)) == "" {
			continue
		}
		if domain.AnswerFromAgent(tr) {
			if newer(tr, bestAgent) {
				bestAgent = tr
			}
		} else if newer(tr, bestAny) {
			bestAny = tr
		}
	}
	if bestAgent.ID != "" {
		return strings.TrimSpace(domain.AnswerOf(bestAgent))
	}
	if bestAny.ID != "" {
		return strings.TrimSpace(domain.AnswerOf(bestAny))
	}
	return ""
}

// target is the noun that a reference property of kind points at, or "".
func (b *binder) target(kind, prop string) string {
	if ps, ok := b.schemas[kind].PropertySpec(prop); ok && ps.Type == domain.PropRef && ps.TargetKind != "" {
		return ps.TargetKind
	}
	if prop == "parentId" {
		return kind
	}
	return conventions[prop]
}

// path reads one value: a property, a property reached through references
// (projectId.title), an @name the item or its record offers, or a 'literal'.
func (b *binder) path(p string, it item) string {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && p[0] == '\'' && p[len(p)-1] == '\'' {
		return p[1 : len(p)-1]
	}
	if name, ok := strings.CutPrefix(p, "@"); ok {
		if v, ok := it.vars[name]; ok {
			return v
		}
		if v, ok := b.facts.Extra[p]; ok {
			return v // what the place offers, such as @tail on a card
		}
		switch name {
		case "answer":
			return domain.AnswerOf(it.rec)
		case "lastResponse":
			return b.lastPaneResponse(it.rec)
		case "summary":
			if it.rec.Kind != "turn" {
				return it.rec.StringProp("summary")
			}
			return domain.SummaryAnswer(it.rec)
		case "more":
			return it.rec.StringProp(domain.EarlierShortProp)
		case "earlier":
			return it.rec.StringProp(domain.EarlierRepliesProp)
		case "note":
			return it.rec.StringProp(domain.TextNoteProp)
		case "label":
			return it.rec.Title()
		case "icon":
			icon, _ := b.src.Style(it.rec.Kind)
			return icon
		case "color":
			_, color := b.src.Style(it.rec.Kind)
			return color
		case "linked":
			return strconv.Itoa(len(b.graphOf(it.rec).Direct))
		case "dirty":
			return b.dirtyCount(it.rec)
		case "release":
			return b.releaseShort(it.rec)
		case "nearby":
			return strconv.Itoa(len(b.graphOf(it.rec).Indirect))
		case "actionBadges":
			return chip.Flag(b.src.Flag("ui.action_badges", true))
		}
		return ""
	}
	rec := it.rec
	names := strings.Split(p, ".")
	for _, name := range names[:len(names)-1] {
		id := strings.TrimSpace(rec.StringProp(name))
		kind := b.target(rec.Kind, name)
		if id == "" || kind == "" {
			return ""
		}
		next, ok := b.src.Record(domain.Ref{Kind: kind, ID: id})
		if !ok {
			return ""
		}
		rec = next
	}
	return strings.TrimSpace(plain(rec, names[len(names)-1]))
}

func plain(rec domain.Record, name string) string {
	v, ok := rec.Prop(name)
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			return ""
		}
	case map[string]any:
		if len(t) == 0 {
			return ""
		}
	}
	return domain.FormatValue(v)
}

// first is the first path that has a value.
func (b *binder) first(paths []string, it item) string {
	for _, p := range paths {
		if v := b.path(p, it); v != "" {
			return v
		}
	}
	return ""
}

// fill replaces each {path} in a text, where {a|b} is the first of them with a value.
func (b *binder) fill(text string, it item) string {
	if !strings.Contains(text, "{") {
		return text
	}
	var out strings.Builder
	for {
		i := strings.IndexByte(text, '{')
		if i < 0 {
			break
		}
		j := strings.IndexByte(text[i:], '}')
		if j < 0 {
			break
		}
		out.WriteString(text[:i])
		out.WriteString(b.first(strings.Split(text[i+1:i+j], "|"), it))
		text = text[i+j+1:]
	}
	out.WriteString(text)
	return out.String()
}

// holds evaluates a node's `when` with the key bindings' own evaluator. Names it does not
// know are the record's properties, the item's @names, and focused. A `{...}` expression
// on the left of == or != (or standing alone) is expanded as a value before comparison.
func (b *binder) holds(when string, it item) bool {
	if strings.TrimSpace(when) == "" {
		return true
	}
	var facts domain.Facts
	factsBuilt := false
	ensureFacts := func() domain.Facts {
		if factsBuilt {
			return facts
		}
		facts = b.facts
		facts.Extra = maps.Clone(b.facts.Extra)
		if facts.Extra == nil {
			facts.Extra = map[string]string{}
		}
		for name := range it.rec.Props {
			facts.Extra[name] = plain(it.rec, name)
		}
		facts.Extra["id"], facts.Extra["kind"] = it.rec.ID, it.rec.Kind
		for name, v := range it.vars {
			facts.Extra["@"+name] = v
		}
		if b.facts.HasFocus && b.facts.FocusedKind == it.rec.Kind && b.facts.FocusedID == it.rec.ID {
			facts.Extra["focused"] = "true"
		}
		factsBuilt = true
		return facts
	}
	for _, raw := range strings.Split(when, "&&") {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if lhs, rhs, ok := strings.Cut(c, "!="); ok && strings.Contains(lhs, "{") {
			if strings.TrimSpace(b.fill(lhs, it)) == strings.TrimSpace(b.fill(rhs, it)) {
				return false
			}
			continue
		}
		if lhs, rhs, ok := strings.Cut(c, "=="); ok && strings.Contains(lhs, "{") {
			if strings.TrimSpace(b.fill(lhs, it)) != strings.TrimSpace(b.fill(rhs, it)) {
				return false
			}
			continue
		}
		if !strings.Contains(c, "!=") && !strings.Contains(c, "==") && strings.Contains(c, "{") {
			neg := false
			expr := c
			if strings.HasPrefix(expr, "!") {
				neg = true
				expr = strings.TrimSpace(expr[1:])
			}
			val := strings.TrimSpace(b.fill(expr, it)) != ""
			if neg {
				val = !val
			}
			if !val {
				return false
			}
			continue
		}
		filled := strings.ReplaceAll(b.fill(c, it), "&&", "& &")
		if !keymap.EvalWhen(filled, ensureFacts()) {
			return false
		}
	}
	return true
}

// colour turns a style's color into the name of a palette colour: `noun` is the colour of
// the record's noun, `status` the colour of what the spot says, and `spot` that colour as
// the squares of a `spots` have it.
func (b *binder) colour(spec, fallback, text string, it item) string {
	switch name := strings.TrimSpace(b.fill(spec, it)); name {
	case "":
		if fallback == "" {
			return "text"
		}
		return b.colour(fallback, "text", text, it)
	case "noun":
		return b.path("@color", it)
	case "status":
		return text
	case "spot":
		return "spot:" + text
	default:
		return name
	}
}

// dollars fills in $id and $prop in a query or in an action's arguments.
func (b *binder) dollars(v any, it item) any {
	switch t := v.(type) {
	case string:
		if name, ok := strings.CutPrefix(t, "$"); ok {
			return b.path(name, it)
		}
		return b.fill(t, it)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, sub := range t {
			out[k] = b.dollars(sub, it)
		}
		return out
	}
	return v
}

func (b *binder) act(a action, it item) action {
	if a.id == "" {
		return action{}
	}
	args, _ := b.dollars(a.args, it).(map[string]any)
	return action{id: a.id, args: args}
}

var errNoKind = errors.New("a query needs a kind")
