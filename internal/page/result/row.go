package result

import (
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// row is one line of the list: a record, or anything else with fields.
type row struct {
	rec    domain.Record // with a noun when the row stands for a record
	title  string
	part   string // the list it came from, when the answer has several
	fields []field
	from   value
	prefix string // the lines of the tree before the title
	gone   bool
	epoch  int64 // version of its noun when the record was read
}

// newRow finds the record that a thing is or names, and what else it says.
func newRow(part string, v value, a page.Answer, s page.Snapshot) row {
	r := row{part: part, from: v}
	if rec, ok := v.record(); ok {
		r.rec, r.title = rec, rec.Title()
		return r
	}
	if !v.isObject() {
		r.title = v.text()
		return r
	}
	asked := domain.Ref{Kind: domain.FormatValue(a.Args["kind"]), ID: domain.FormatValue(a.Args["id"])}
	named := []domain.Ref{v.ref()}
	var weak []domain.Ref // names only by the field that holds them
	for _, f := range v.all() {
		if rec, ok := f.val.record(); ok && !r.isRecord() {
			r.rec, r.title = rec, rec.Title()
			continue
		}
		if ref := f.val.ref(); f.val.isObject() && !ref.IsZero() {
			named = append(named, ref)
			f.val = plainValue(s.Label(ref))
		} else if kind, ok := strings.CutSuffix(f.name, "Id"); ok && kind != "" && f.val.isPlain() {
			weak = append(weak, domain.Ref{Kind: snake(kind), ID: f.val.text()})
		}
		if !f.val.objects() && f.val.text() != "" {
			r.fields = append(r.fields, f)
		}
	}
	own := domain.Ref{Kind: a.Noun, ID: v.get("id").text()}
	if own.ID == "" {
		own.ID = v.get("kind").text()
	}
	for _, ref := range slices.Concat(named, []domain.Ref{own}, weak) {
		if r.isRecord() {
			break
		}
		if ref.Kind == "" || ref.ID == "" || ref == asked {
			continue
		}
		if rec, ok := s.Record(ref); ok {
			r.rec = rec
		}
	}
	for _, name := range []string{"title", "label", "name", "plural"} {
		if r.title == "" {
			r.title = v.get(name).text()
		}
	}
	if r.title == "" && r.isRecord() {
		r.title = r.rec.Title()
	}
	if r.title == "" && len(r.fields) > 0 {
		r.title = r.fields[0].val.text()
	}
	return r
}

func snake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (r row) isRecord() bool        { return r.rec.Kind != "" }
func (r row) record() domain.Record { return r.rec }

// inspectRecord projects a non-record result row (plain map/struct) as a readable
// record so the Inspector never goes blank when a Result row is focused.
func (r row) inspectRecord(idx int, fallbackKind string) (domain.Record, bool) {
	if r.title == "" && len(r.fields) == 0 {
		return domain.Record{}, false
	}
	kind := fallbackKind
	if kind == "" {
		kind = "result"
	}
	props := make(map[string]any, len(r.fields)+1)
	if r.title != "" {
		props["title"] = r.title
	}
	for _, f := range r.fields {
		props[f.name] = f.val.text()
	}
	id := r.from.get("id").text()
	if id == "" {
		id = "row-" + strconv.Itoa(idx+1)
	}
	return domain.Record{Kind: kind, ID: id, Props: props}, true
}
func (r row) ref() domain.Ref  { return r.rec.Ref() }
func (r row) isGone() bool     { return r.gone }
func (r row) partName() string { return r.part }
func (r row) fieldCount() int  { return len(r.fields) }
func (r row) branch() string   { return r.prefix }
func (r row) words() string    { return r.from.markdown() }

// bare is true for a record that comes without fields of its own.
func (r row) bare() bool { return r.isRecord() && len(r.fields) == 0 }

// name is the title, with what happened to the record since.
func (r row) name() string {
	switch {
	case r.gone:
		return r.title + " · gone"
	case r.rec.BoolProp("archived"):
		return r.title + " · archived"
	}
	return r.title
}

// under is the row at its place in a tree.
func (r row) under(prefix string) row {
	r.prefix = prefix
	return r
}

// fresh is the row with its record as it is now.
func (r row) fresh(s page.Snapshot) row {
	if !r.isRecord() {
		return r
	}
	now := page.Version(s, r.rec.Kind)
	if r.epoch == now {
		return r
	}
	r.epoch = now
	rec, ok := s.Current(r.rec.Ref())
	if r.gone = !ok; ok {
		if r.title == r.rec.Title() {
			r.title = rec.Title()
		}
		r.rec = rec
	}
	return r
}

// columns adds the fields of this row that are not there yet.
func (r row) columns(cols []column) []column {
	for _, f := range r.fields {
		if f.val.text() != r.title && !slices.ContainsFunc(cols, func(c column) bool { return c.name == f.name }) {
			cols = append(cols, column{name: f.name, label: domain.HumanName(f.name)})
		}
	}
	return cols
}

func (r row) cell(name string, s page.Snapshot) string {
	switch name {
	case partCol:
		return r.part
	case nounCol:
		return strings.ReplaceAll(r.rec.Kind, "_", " ")
	case ageColumn:
		return domain.AgeSince(r.rec.UpdatedAt, s.Now())
	}
	text := ""
	if i := slices.IndexFunc(r.fields, func(f field) bool { return f.name == name }); i >= 0 {
		text = r.fields[i].val.text()
	} else if r.bare() {
		text = s.Text(r.rec, name)
	}
	return strings.Join(strings.Fields(text), " ")
}

func (r row) found(match domain.FilterMatcher) bool {
	if r.isRecord() {
		if _, ok := match.MatchRecord(r.rec, ""); ok {
			return true
		}
	}
	words := []string{r.title, r.part}
	for _, f := range r.fields {
		words = append(words, f.val.text())
	}
	_, ok := match.MatchText(strings.Join(words, " "))
	return ok
}
