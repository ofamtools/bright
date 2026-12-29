// Package dotorder decides in which order the dots of a record stand, and how the settings
// ui.dot_order and ui.dot_layout are read.
package dotorder

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Layout is the value of ui.dot_layout.
type Layout string

const (
	ByType Layout = "by_type" // one row for each noun kind
	Line   Layout = "line"    // all dots on one row
)

// ParseLayout reads ui.dot_layout. What it does not know is ByType.
func ParseLayout(raw string) Layout {
	if Layout(strings.ToLower(strings.TrimSpace(raw))) == Line {
		return Line
	}
	return ByType
}

// Order is the value of ui.dot_order.
type Order string

const (
	FewestFirst Order = "qty_asc" // the kinds with the fewest dots first
	ByKind      Order = "kind"    // artifacts first, then by the name of the kind
)

// ParseOrder reads ui.dot_order. What it does not know is FewestFirst.
func ParseOrder(raw string) Order {
	if Order(strings.ToLower(strings.TrimSpace(raw))) == ByKind {
		return ByKind
	}
	return FewestFirst
}

// Sort puts dots, the dots of owner, in order. They come as domain.BuildDotSpecs lists them,
// which is ByKind. The property links at the front stay where ui.dot_props (propNames) puts
// them, and metadata hubs stay last.
func Sort(dots []domain.DotSpec, owner domain.Record, schema domain.NounSchema, propNames []string, order Order) {
	if order != FewestFirst {
		return
	}
	counts := map[string]int{}
	for _, d := range dots {
		counts[d.Kind]++
	}
	slices.SortStableFunc(dots[leadingProperties(dots, owner, schema, propNames):], func(a, b domain.DotSpec) int {
		return cmp.Or(
			cmp.Compare(domain.HubRank(a.Kind)/2, domain.HubRank(b.Kind)/2),
			cmp.Compare(counts[a.Kind], counts[b.Kind]),
		)
	})
}

// leadingProperties counts the dots at the front that are property links of owner. It counts
// them anew because a view or ui.dot_excluded_kinds may have taken some out.
func leadingProperties(dots []domain.DotSpec, owner domain.Record, schema domain.NounSchema, propNames []string) int {
	linked := map[domain.Ref]bool{}
	for _, name := range propNames {
		for target := range domain.PropertyRefs(schema, owner, name) {
			linked[target] = true
		}
	}
	n := 0
	for n < len(dots) && linked[dots[n].Ref] {
		n++
	}
	return n
}

// Coalesce puts the dots of one kind next to each other, at the place of the first one, so
// that each kind is one run and , and . step through the rows from left to right.
func Coalesce(dots []domain.DotSpec) []domain.DotSpec {
	var kinds []string
	byKind := map[string][]domain.DotSpec{}
	for _, d := range dots {
		if _, seen := byKind[d.Kind]; !seen {
			kinds = append(kinds, d.Kind)
		}
		byKind[d.Kind] = append(byKind[d.Kind], d)
	}
	out := make([]domain.DotSpec, 0, len(dots))
	for _, kind := range kinds {
		out = append(out, byKind[kind]...)
	}
	return out
}
