// Package fieldrule decides which fields of a form its rules leave out, and keeps which are in
// sight. A rule is data: [{a: 1}, {b: 2, c: 3}] is `a == 1 || (b == 2 && c == 3)`.
package fieldrule

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Not is the key of a value that is any but the one it holds: {"harness": {"not": "shell"}}.
const Not = "not"

// Visible reports whether all pairs of one of the rules are in the values. Without rules it is
// always true.
func Visible(rules []map[string]any, values map[string]any) bool {
	return len(rules) == 0 || slices.ContainsFunc(rules, func(rule map[string]any) bool {
		for name, want := range rule {
			if !matches(want, values[name]) {
				return false
			}
		}
		return true
	})
}

// Negated is the value inside of a {"not": value}.
func Negated(want any) (any, bool) {
	m, _ := want.(map[string]any)
	other, ok := m[Not]
	return other, ok && len(m) == 1
}

// matches compares by what a value says, so 3 and "3" are the same. A switch that was never set
// is off, and a property with several values matches with each of them.
func matches(want, got any) bool {
	if other, ok := Negated(want); ok {
		return !matches(other, got)
	}
	if on, ok := want.(bool); ok {
		return on == domain.Truthy(got)
	}
	text := strings.TrimSpace(domain.FormatValue(want))
	switch got.(type) {
	case []any, []string:
		several := domain.Strings(got)
		return slices.Contains(several, text) || text == "" && len(several) == 0
	}
	return text == strings.TrimSpace(domain.FormatValue(got))
}

// Shown keeps which fields are in sight. Fields keep their index; a place counts only those in
// sight.
type Shown struct {
	byRule []bool // the fields that their rules leave out
	all    bool
}

// Read takes what the rules say now, and tells if that is something else than before.
func (s *Shown) Read(byRule []bool) bool {
	changed := !slices.Equal(s.byRule, byRule)
	s.byRule = byRule
	return changed
}

// ByRule reports whether the rules leave the field out, also while all fields are shown.
func (s *Shown) ByRule(idx int) bool { return idx >= 0 && idx < len(s.byRule) && s.byRule[idx] }

// Out reports whether the field is out of sight.
func (s *Shown) Out(idx int) bool { return !s.all && s.ByRule(idx) }

// All reports whether every field is in sight, whatever the rules say.
func (s *Shown) All() bool { return s.all }

// Toggle brings all fields back, or leaves it to the rules again.
func (s *Shown) Toggle() { s.all = !s.all }

// Reveal brings all fields back if this one is out of sight.
func (s *Shown) Reveal(idx int) { s.all = s.all || s.ByRule(idx) }

// Contextual is how many fields the rules leave out.
func (s *Shown) Contextual() int {
	n := 0
	for _, out := range s.byRule {
		if out {
			n++
		}
	}
	return n
}

// Count is how many fields are in sight.
func (s *Shown) Count() int { return s.At(len(s.byRule)) }

// At is the place of a field: how many are in sight before it.
func (s *Shown) At(idx int) int {
	n := 0
	for i := range min(idx, len(s.byRule)) {
		if !s.Out(i) {
			n++
		}
	}
	return n
}

// Index is the field at a place, or the nearest one.
func (s *Shown) Index(at int) int {
	last := 0
	for i := range s.byRule {
		if s.Out(i) {
			continue
		}
		if last = i; at <= 0 {
			return i
		}
		at--
	}
	return last
}
