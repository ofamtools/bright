package tags

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/value"
)

// tagRow is one tag. A tag that is only on records has no record of its own yet.
type tagRow struct {
	name string
	rec  domain.Record
	uses int
	what string // what it does, in a few words
}

func (r tagRow) title() string         { return r.name }
func (r tagRow) saved() bool           { return r.rec.ID != "" }
func (r tagRow) record() domain.Record { return r.rec }
func (r tagRow) count() int            { return r.uses }

// color is the name of the tag's colour.
func (r tagRow) color() string { return cmp.Or(r.rec.StringProp("color"), "pink") }

func (r tagRow) withMeta(uses int, what string) tagRow {
	r.uses, r.what = uses, what
	return r
}

func (r tagRow) does() string { return r.what }

// describe says in a few words what the tag does beyond being one.
func (r tagRow) describe(s page.Snapshot) string {
	var out []string
	if id := r.rec.StringProp(domain.TagProfile); id != "" {
		out = append(out, s.Label(domain.Ref{Kind: "profile", ID: id}))
	}
	if kind := r.rec.StringProp(domain.TagMakes); kind != "" {
		out = append(out, "makes "+strings.ToLower(nounTitle(s, kind)))
	}
	if n := valuesIn(r.rec); n > 0 {
		out = append(out, fmt.Sprintf("fills in %d", n))
	}
	if r.rec.BoolProp(domain.TagStrip) {
		out = append(out, "leaves the text")
	}
	return strings.Join(out, " · ")
}

func fillsInObject(rec domain.Record) map[string]any {
	obj, _ := rec.Props[domain.TagFillsIn].(map[string]any)
	return obj
}

func valuesIn(rec domain.Record) (n int) {
	for noun := range fillsInObject(rec) {
		n += len(rec.TagPart(domain.TagFills, noun))
	}
	return n
}

func tagName(rec domain.Record) string {
	return cmp.Or(domain.NormalizeTagName(rec.StringProp("name")), rec.ID)
}

// tagsInUse is an optional Snapshot capability: how many records have a tag, by its name in
// lower case.
type tagsInUse interface{ TagsInUse() map[string]int }

// loadTags has those that do something first, then the others by name.
func loadTags(s page.Snapshot, match domain.FilterMatcher, searching bool) []tagRow {
	uses := map[string]int{}
	if u, ok := s.(tagsInUse); ok {
		uses = u.TagsInUse()
	}
	var out []tagRow
	seen := map[string]bool{}
	add := func(r tagRow) {
		key := strings.ToLower(r.title())
		if seen[key] {
			return
		}
		seen[key] = true
		r = r.withMeta(uses[key], r.describe(s))
		if !searching || matches(match, r.title()+" "+r.record().StringProp("description")) {
			out = append(out, r)
		}
	}
	for rec := range s.Records("tag") {
		add(tagRow{name: tagName(rec), rec: rec})
	}
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		add(tagRow{name: name})
	}
	idle := func(r tagRow) int {
		if r.does() == "" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(out, func(a, b tagRow) int {
		return cmp.Or(cmp.Compare(idle(a), idle(b)), strings.Compare(strings.ToLower(a.title()), strings.ToLower(b.title())))
	})
	return out
}

func matches(m domain.FilterMatcher, text string) bool {
	_, ok := m.MatchText(text)
	return ok
}

// part is what the fields on the right are about: the tag itself, the values for a noun, or the
// record that the tag makes.
type part struct{ kind, noun, label string }

func itself() part                    { return part{kind: domain.TagItself, label: "The tag itself"} }
func fillsIn(noun, label string) part { return part{kind: domain.TagFills, noun: noun, label: label} }

func (p part) key() string         { return strings.TrimSuffix(p.kind+":"+p.noun, ":") }
func (p part) kindName() string    { return p.kind }
func (p part) nounName() string    { return p.noun }
func (p part) of(kind string) bool { return p.kind == kind }
func (p part) title() string       { return p.label }

func (p part) args(tag string, more map[string]any) map[string]any {
	args := map[string]any{"tag": tag, "part": p.kind}
	if p.noun != "" {
		args["noun"] = p.noun
	}
	maps.Copy(args, more)
	return args
}

func nounTitle(s page.Snapshot, kind string) string {
	if kind == domain.TagEveryNoun {
		return "Every noun"
	}
	for _, sc := range s.Schemas() {
		if sc.Kind == kind {
			return cmp.Or(sc.Plural, domain.HumanName(kind))
		}
	}
	return domain.HumanName(kind)
}

// partsOf are the tag, what it makes, every noun, and the nouns that it names or has values for.
func partsOf(s page.Snapshot, row tagRow, more string) []part {
	nouns := []string{domain.TagEveryNoun}
	add := func(kinds ...string) {
		for _, kind := range kinds {
			if kind = strings.TrimSpace(kind); kind != "" && !slices.Contains(nouns, kind) {
				nouns = append(nouns, kind)
			}
		}
	}
	add(strings.Split(row.record().StringProp(domain.TagWorksOn), ",")...)
	add(slices.Sorted(maps.Keys(fillsInObject(row.record())))...)
	add("task", more)
	out := []part{itself()}
	if kind := row.record().StringProp(domain.TagMakes); kind != "" {
		out = append(out, part{kind: domain.TagMade, noun: kind, label: "Makes " + nounTitle(s, kind)})
	}
	for _, noun := range nouns {
		out = append(out, fillsIn(noun, nounTitle(s, noun)))
	}
	return out
}

// field is one property of a part with the value that is filled in.
type field struct {
	spec domain.PropertySpec
	now  any
	has  bool
	view domain.ValueView
}

func (f field) name() string { return f.spec.Name }
func (f field) label() string {
	return cmp.Or(f.spec.Label, domain.HumanName(f.spec.Name))
}
func (f field) help() string            { return f.spec.Description }
func (f field) filled() bool            { return f.has }
func (f field) isSwitch() bool          { return f.spec.Type == domain.PropBool }
func (f field) on() bool                { return domain.Truthy(f.now) }
func (f field) value() domain.ValueView { return f.view }

// isNested is true for a value that has parts of its own.
func (f field) isNested() bool { return f.spec.Type == domain.PropJSON }

// summary is a value with parts of its own in words. It is empty for a plain value.
func (f field) summary() string {
	switch v := f.now.(type) {
	case map[string]any:
		return countOf(len(v), "entry", "entries")
	case []any:
		return countOf(len(v), "entry", "entries")
	}
	return ""
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// fieldsOf are the properties of a part, those with a value first unless it is the tag itself.
func fieldsOf(s page.Snapshot, row tagRow, at part) []field {
	schema, _ := domain.TagPartSchema(s.Schemas(), at.kindName(), at.nounName())
	values := row.record().TagPart(at.kindName(), at.nounName())
	var out []field
	add := func(spec domain.PropertySpec) {
		now, has := values[spec.Name]
		has = has && domain.FormatValue(now) != ""
		out = append(out, field{spec: spec, now: now, has: has, view: value.Shown(s, domain.ViewValue(spec, now, nil))})
	}
	for _, spec := range schema.Properties {
		if spec.Name == "name" && at == itself() && !row.saved() {
			values = map[string]any{"name": row.title()}
		}
		add(spec)
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if _, has := schema.PropertySpec(name); !has {
			add(domain.PropertySpec{Name: name, Type: domain.PropString})
		}
	}
	if at != itself() {
		slices.SortStableFunc(out, func(a, b field) int {
			if a.filled() != b.filled() {
				if a.filled() {
					return -1
				}
				return 1
			}
			if at.nounName() == domain.TagEveryNoun {
				return cmp.Or(
					strings.Compare(strings.ToLower(a.label()), strings.ToLower(b.label())),
					strings.Compare(strings.ToLower(a.name()), strings.ToLower(b.name())),
				)
			}
			return 0
		})
	}
	return out
}

func nounChoices(s page.Snapshot) []page.Choice {
	schemas := s.Schemas()
	out := make([]page.Choice, 0, len(schemas))
	for _, sc := range schemas {
		if len(sc.Properties) == 0 {
			continue
		}
		icon, color := s.Style(sc.Kind)
		out = append(out, page.Choice{ID: sc.Kind, Label: strings.TrimSpace(icon + " " + nounTitle(s, sc.Kind)), Detail: countOf(len(sc.Properties), "field", "fields"), Color: color})
	}
	return out
}
