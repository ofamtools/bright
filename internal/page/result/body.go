package result

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/data"
)

// body is an answer sorted into what can be shown: rows, one record, or a text.
type body struct {
	rows  []row
	parts bool // the rows are from several lists
	tree  bool
	facts []page.Value // short values beside the list
	one   domain.Ref
	text  string // the whole answer to read and to copy
	plain bool   // the text is as it is, not Markdown
}

// newBody sorts any answer by its shape. It knows no action and no noun.
func newBody(a page.Answer, s page.Snapshot) body {
	if text, ok := a.Data.(string); ok {
		return body{text: text, plain: true}
	}
	v := valueOf(a.Data)
	if rec, ok := v.record(); ok {
		return body{one: rec.Ref()}
	}
	b := body{text: v.markdown()}
	if v.objects() {
		for _, item := range v.entries() {
			b.rows = append(b.rows, newRow("", item, a, s))
		}
	}
	lists := 0
	for _, f := range v.all() {
		name, text := domain.HumanName(f.name), f.val.text()
		switch {
		case f.val.objects():
			lists++
			for _, item := range f.val.entries() {
				b.rows = append(b.rows, newRow(name, item, a, s))
			}
		case f.val.isPlain() && text != "" && len(text) <= inlineMax && !strings.Contains(text, "\n"):
			b.facts = append(b.facts, page.Value{Label: name, Text: text})
		}
	}
	b.parts = lists > 1
	if b.kind() != "" && b.bare() && !b.parts {
		b.rows, b.tree = outline(b.rows, schemaOf(b.kind(), s))
	}
	return b
}

// kept is the answer of an action that was run for what it does: its record as a row, or its
// message.
func (b body) kept(a page.Answer, s page.Snapshot) body {
	if rec, ok := s.Record(b.one); ok {
		return body{rows: []row{{rec: rec, title: rec.Title()}}}
	}
	if len(b.rows) == 0 && b.text == "" || !b.one.IsZero() {
		return body{text: cmp.Or(a.Message, a.Title+": done"), plain: true}
	}
	return b
}

// outline puts records below the ones they belong to. It is false when none belongs to
// another one.
func outline(rows []row, sc domain.NounSchema) ([]row, bool) {
	recs, at := make([]domain.Record, len(rows)), make(map[string]row, len(rows))
	for i, r := range rows {
		recs[i] = r.record()
		at[recs[i].ID] = r
	}
	order, prefixes, ok := data.Outline(sc, recs)
	if !ok || len(at) != len(rows) {
		return rows, false
	}
	out := make([]row, len(order))
	for i, rec := range order {
		out[i] = at[rec.ID].under(prefixes[i])
	}
	return out, true
}

func schemaOf(kind string, s page.Snapshot) domain.NounSchema {
	for _, sc := range s.Schemas() {
		if sc.Kind == kind {
			return sc
		}
	}
	return domain.NounSchema{Kind: kind}
}

func (b body) size() int            { return len(b.rows) }
func (b body) at(i int) row         { return b.rows[i] }
func (b body) all() []row           { return b.rows }
func (b body) single() domain.Ref   { return b.one }
func (b body) words() string        { return b.text }
func (b body) isPlain() bool        { return b.plain }
func (b body) isTree() bool         { return b.tree }
func (b body) beside() []page.Value { return b.facts }
func (b body) isEmpty() bool        { return len(b.rows) == 0 && strings.TrimSpace(b.text) == "" }

// refresh reads the record of one row again when records have changed.
func (b body) refresh(i int, s page.Snapshot) { b.rows[i] = b.rows[i].fresh(s) }

// kind is the noun of all rows, or "" when they differ or are no records.
func (b body) kind() string {
	kind := ""
	for i, r := range b.rows {
		if k := r.record().Kind; i > 0 && k != kind {
			return ""
		} else {
			kind = k
		}
	}
	return kind
}

// bare is true when all rows are records without fields of their own.
func (b body) bare() bool {
	return !slices.ContainsFunc(b.rows, func(r row) bool { return !r.bare() })
}

// columns are what the noun shows in lists, or the own fields of the rows: the status first
// and an id last.
func (b body) columns(s page.Snapshot) []column {
	var cols []column
	kind := b.kind()
	if b.parts {
		cols = append(cols, column{name: partCol, label: "Part"})
	}
	switch {
	case !b.bare():
		for _, r := range b.rows[:min(sampled, len(b.rows))] {
			cols = r.columns(cols)
		}
	case kind != "":
		sc := schemaOf(kind, s)
		names := sc.Columns
		if _, ok := sc.PropertySpec("status"); ok && !slices.Contains(names, "status") {
			names = append([]string{"status"}, names...)
		}
		for _, name := range names {
			if name == sc.EffectiveLabelProp() || name == "id" {
				continue
			}
			label := domain.HumanName(name)
			if ps, ok := sc.PropertySpec(name); ok && ps.Label != "" {
				label = ps.Label
			}
			cols = append(cols, column{name: name, label: strings.TrimSuffix(label, " ID")})
		}
	default:
		cols = append(cols, column{name: nounCol, label: "Noun"}, column{name: "status", label: "Status"})
	}
	if b.bare() {
		cols = append(cols, column{name: ageColumn, label: "Changed"})
	}
	slices.SortStableFunc(cols, func(a, b column) int { return rank(a) - rank(b) })
	return cols
}
