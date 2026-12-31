package tags

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	pageval "ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/o-tui/value"
)

// tagRow is one tag. A tag that is only on records has no record of its own yet.
type tagRow struct {
	name string
	rec  domain.Record
	uses int
	what string
}

func (r tagRow) title() string         { return r.name }
func (r tagRow) saved() bool           { return r.rec.ID != "" }
func (r tagRow) useCount() int         { return r.uses }
func (r tagRow) record() domain.Record { return r.rec }
func (r tagRow) matches(m domain.FilterMatcher) bool {
	_, ok := m.MatchText(r.name + " " + r.rec.StringProp("description"))
	return ok
}

func (r tagRow) compare(other tagRow) int {
	idle := func(s string) int {
		if s == "" {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(idle(r.what), idle(other.what)), strings.Compare(strings.ToLower(r.name), strings.ToLower(other.name)))
}

func (r tagRow) line(nameW int, showDoes bool) declarative.Line {
	return declarative.Line{Key: r.name, Record: r.rec, Values: func() []value.Field {
		does, cnt := "", ""
		if showDoes {
			does = r.what
		}
		if r.uses > 0 {
			cnt = fmt.Sprintf("%*d", countW, r.uses)
		}
		return []value.Field{
			declarative.Flag("starred", r.rec.BoolProp("starred")),
			declarative.Toned("tagName", fit("#"+r.name, nameW), cmp.Or(r.rec.StringProp("color"), "pink")),
			declarative.Text("does", does), declarative.Text("countStr", cnt),
		}
	}}
}

func (r tagRow) header(rightW int) (value.Field, string) {
	text := "#" + r.name
	title := declarative.Toned("tagTitle", text, cmp.Or(r.rec.StringProp("color"), "pink"))
	about := cmp.Or(r.rec.StringProp("description"), r.what)
	if rightW-1-min(max(0, rightW-1), runewidth.StringWidth(text))-2 <= 8 {
		about = ""
	}
	return title, about
}

func (r tagRow) parts(s page.Snapshot, more string) []part {
	nouns := []string{domain.TagEveryNoun}
	add := func(kinds ...string) {
		for _, kind := range kinds {
			if kind = strings.TrimSpace(kind); kind != "" && !slices.Contains(nouns, kind) {
				nouns = append(nouns, kind)
			}
		}
	}
	add(strings.Split(r.rec.StringProp(domain.TagWorksOn), ",")...)
	add(slices.Sorted(maps.Keys(fillsInObject(r.rec)))...)
	add("task", more)
	out := []part{itself()}
	if kind := r.rec.StringProp(domain.TagMakes); kind != "" {
		out = append(out, part{kind: domain.TagMade, noun: kind, label: "Makes " + nounTitle(s, kind)})
	}
	for _, noun := range nouns {
		out = append(out, fillsIn(noun, nounTitle(s, noun)))
	}
	return out
}

func (r tagRow) describe(s page.Snapshot) tagRow {
	var out []string
	if id := r.rec.StringProp(domain.TagProfile); id != "" {
		out = append(out, s.Label(domain.Ref{Kind: "profile", ID: id}))
	}
	if kind := r.rec.StringProp(domain.TagMakes); kind != "" {
		out = append(out, "makes "+strings.ToLower(nounTitle(s, kind)))
	}
	if r.rec.BoolProp(domain.TagSpawnsPane) {
		out = append(out, "spawns pane")
	}
	n := 0
	for noun := range fillsInObject(r.rec) {
		n += len(r.rec.TagPart(domain.TagFills, noun))
	}
	if n > 0 {
		out = append(out, fmt.Sprintf("fills in %d", n))
	}
	if r.rec.BoolProp(domain.TagStrip) {
		out = append(out, "leaves the text")
	}
	r.what = strings.Join(out, " · ")
	return r
}

func fillsInObject(rec domain.Record) map[string]any {
	obj, _ := rec.Props[domain.TagFillsIn].(map[string]any)
	return obj
}

func tagName(rec domain.Record) string {
	return cmp.Or(domain.NormalizeTagName(rec.StringProp("name")), rec.ID)
}

type tagsInUse interface{ TagsInUse() map[string]int }

func loadTags(s page.Snapshot, match domain.FilterMatcher, searching bool) []tagRow {
	uses := map[string]int{}
	if u, ok := s.(tagsInUse); ok {
		uses = u.TagsInUse()
	}
	var out []tagRow
	seen := map[string]bool{}
	add := func(name string, rec domain.Record) {
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		if r := (tagRow{name: name, rec: rec, uses: uses[key]}).describe(s); !searching || r.matches(match) {
			out = append(out, r)
		}
	}
	for rec := range s.Records("tag") {
		add(tagName(rec), rec)
	}
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		add(name, domain.Record{})
	}
	slices.SortStableFunc(out, func(a, b tagRow) int { return a.compare(b) })
	return out
}

type part struct{ kind, noun, label string }

func itself() part                    { return part{kind: domain.TagItself, label: "The tag itself"} }
func fillsIn(noun, label string) part { return part{kind: domain.TagFills, noun: noun, label: label} }
func (p part) key() string            { return strings.TrimSuffix(p.kind+":"+p.noun, ":") }
func (p part) of(kind string) bool    { return p.kind == kind }
func (p part) title() string          { return p.label }

func (p part) args(tag string, more map[string]any) map[string]any {
	args := map[string]any{"tag": tag, "part": p.kind}
	if p.noun != "" {
		args["noun"] = p.noun
	}
	maps.Copy(args, more)
	return args
}

func (p part) fields(s page.Snapshot, row tagRow) []field {
	schema, _ := domain.TagPartSchema(s.Schemas(), p.kind, p.noun)
	values := row.record().TagPart(p.kind, p.noun)
	var out []field
	add := func(spec domain.PropertySpec) {
		now, has := values[spec.Name]
		has = has && domain.FormatValue(now) != ""
		out = append(out, field{spec: spec, now: now, has: has, view: pageval.Shown(s, domain.ViewValue(spec, now, nil))})
	}
	for _, spec := range schema.Properties {
		if spec.Name == "name" && p == itself() && !row.saved() {
			values = map[string]any{"name": row.title()}
		}
		add(spec)
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if _, has := schema.PropertySpec(name); !has {
			add(domain.PropertySpec{Name: name, Type: domain.PropString})
		}
	}
	if p != itself() {
		every := p.noun == domain.TagEveryNoun
		slices.SortStableFunc(out, func(a, b field) int { return a.compare(b, every) })
	}
	return out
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

type field struct {
	spec domain.PropertySpec
	now  any
	has  bool
	view domain.ValueView
}

func (f field) name() string            { return f.spec.Name }
func (f field) label() string           { return cmp.Or(f.spec.Label, domain.HumanName(f.spec.Name)) }
func (f field) help() string            { return f.spec.Description }
func (f field) filled() bool            { return f.has }
func (f field) isSwitch() bool          { return f.spec.Type == domain.PropBool }
func (f field) on() bool                { return domain.Truthy(f.now) }
func (f field) value() domain.ValueView { return f.view }

func (f field) compare(other field, byName bool) int {
	if f.has != other.has {
		if f.has {
			return -1
		}
		return 1
	}
	if byName {
		return cmp.Or(strings.Compare(strings.ToLower(f.label()), strings.ToLower(other.label())), strings.Compare(strings.ToLower(f.spec.Name), strings.ToLower(other.spec.Name)))
	}
	return 0
}

func (f field) line(labelW int, isItself bool) declarative.Line {
	return declarative.Line{Key: f.spec.Name, Values: func() []value.Field {
		sum := ""
		switch v := f.now.(type) {
		case map[string]any:
			sum = countOf(len(v), "entry", "entries")
		case []any:
			sum = countOf(len(v), "entry", "entries")
		}
		drawVal := sum == "" && (f.has || isItself && f.isSwitch())
		emptyVal := ""
		if sum == "" && !drawVal {
			_, goesIn := pageval.Text(f.view)
			if f.spec.Type == domain.PropJSON {
				goesIn = "nothing yet"
			}
			emptyVal = "—  " + goesIn
		}
		return []value.Field{
			declarative.Text("label", fit(f.label(), labelW)), declarative.Flag("filled", f.has),
			declarative.Flag("hasSummary", sum != ""), declarative.Text("summary", sum),
			declarative.Flag("drawVal", drawVal), declarative.Flag("hasEmpty", sum == "" && !drawVal),
			declarative.Text("emptyVal", emptyVal),
		}
	}}
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func nounChoices(s page.Snapshot) []page.Choice {
	var out []page.Choice
	for _, sc := range s.Schemas() {
		if len(sc.Properties) == 0 {
			continue
		}
		icon, color := s.Style(sc.Kind)
		out = append(out, page.Choice{ID: sc.Kind, Label: strings.TrimSpace(icon + " " + nounTitle(s, sc.Kind)), Detail: countOf(len(sc.Properties), "field", "fields"), Color: color})
	}
	return out
}

func fit(s string, w int) string {
	if w <= 0 || runewidth.StringWidth(s) <= w {
		return s
	}
	return runewidth.Truncate(s, w, "…")
}
