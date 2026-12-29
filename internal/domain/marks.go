package domain

import (
	"fmt"
	"sort"
	"strings"
)

// MarkSet tracks a deterministic, deduplicated set of marked record Refs across
// any noun kind. Strictly encapsulated: zero exported fields.
type MarkSet struct {
	refs  []Ref
	index map[Ref]int
}

// NewMarkSet constructs a MarkSet initialized with the given unique non-zero refs.
func NewMarkSet(refs ...Ref) *MarkSet {
	m := &MarkSet{
		index: make(map[Ref]int, len(refs)),
	}
	m.Add(refs...)
	return m
}

// MarkSetFromRecords builds a MarkSet containing every record whose `marked`
// property is truthy, preserving input order.
func MarkSetFromRecords(recs []Record) *MarkSet {
	m := NewMarkSet()
	for _, rec := range recs {
		if rec.BoolProp("marked") {
			m.Add(rec.Ref())
		}
	}
	return m
}

// IsMarked reports whether a record currently carries `marked: true`.
func IsMarked(rec Record) bool {
	return rec.BoolProp("marked")
}

// MarkedAmong is how many of the records are marked.
func MarkedAmong(recs ...Record) int {
	n := 0
	for _, rec := range recs {
		if IsMarked(rec) {
			n++
		}
	}
	return n
}

func (m *MarkSet) ensureIndex() {
	if m.index == nil {
		m.index = make(map[Ref]int, len(m.refs))
		for i, r := range m.refs {
			m.index[r] = i
		}
	}
}

// Toggle adds ref when absent or removes it when present, returning the new marked state.
func (m *MarkSet) Toggle(ref Ref) bool {
	if m == nil || ref.IsZero() {
		return false
	}
	m.ensureIndex()
	if _, ok := m.index[ref]; ok {
		m.Remove(ref)
		return false
	}
	m.Add(ref)
	return true
}

// Add inserts any non-zero refs not already in the set and returns how many were added.
func (m *MarkSet) Add(refs ...Ref) int {
	if m == nil || len(refs) == 0 {
		return 0
	}
	m.ensureIndex()
	added := 0
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		if _, exists := m.index[ref]; exists {
			continue
		}
		m.index[ref] = len(m.refs)
		m.refs = append(m.refs, ref)
		added++
	}
	return added
}

// Remove deletes any matching refs while preserving the order of remaining refs,
// returning how many were removed.
func (m *MarkSet) Remove(refs ...Ref) int {
	if m == nil || len(refs) == 0 || len(m.refs) == 0 {
		return 0
	}
	m.ensureIndex()
	drop := make(map[Ref]bool, len(refs))
	removed := 0
	for _, ref := range refs {
		if _, exists := m.index[ref]; exists && !drop[ref] {
			drop[ref] = true
			removed++
		}
	}
	if removed == 0 {
		return 0
	}
	next := make([]Ref, 0, len(m.refs)-removed)
	nextIdx := make(map[Ref]int, len(m.refs)-removed)
	for _, r := range m.refs {
		if drop[r] {
			continue
		}
		nextIdx[r] = len(next)
		next = append(next, r)
	}
	m.refs = next
	m.index = nextIdx
	return removed
}

// Clear removes all marked refs.
func (m *MarkSet) Clear() {
	if m == nil {
		return
	}
	m.refs = nil
	m.index = nil
}

// Has reports whether ref is currently marked.
func (m *MarkSet) Has(ref Ref) bool {
	if m == nil || ref.IsZero() || len(m.refs) == 0 {
		return false
	}
	if m.index != nil {
		_, ok := m.index[ref]
		return ok
	}
	for _, r := range m.refs {
		if r == ref {
			return true
		}
	}
	return false
}

// Refs returns a defensive copy of all marked refs in insertion order.
func (m *MarkSet) Refs() []Ref {
	if m == nil || len(m.refs) == 0 {
		return nil
	}
	out := make([]Ref, len(m.refs))
	copy(out, m.refs)
	return out
}

// RefsByKind returns all marked refs matching kind (or all refs if kind is empty).
func (m *MarkSet) RefsByKind(kind string) []Ref {
	if m == nil || len(m.refs) == 0 {
		return nil
	}
	k := strings.TrimSpace(kind)
	if k == "" {
		return m.Refs()
	}
	var out []Ref
	for _, r := range m.refs {
		if r.Kind == k {
			out = append(out, r)
		}
	}
	return out
}

// Count returns the total number of marked refs.
func (m *MarkSet) Count() int {
	if m == nil {
		return 0
	}
	return len(m.refs)
}

// KindCounts returns a map of noun kind -> marked count across all marked refs.
func (m *MarkSet) KindCounts() map[string]int {
	counts := map[string]int{}
	if m == nil {
		return counts
	}
	for _, r := range m.refs {
		counts[r.Kind]++
	}
	return counts
}

// Summary returns a deterministic human-readable summary of the marked set,
// such as "0 marked" or "3 marked (1 pane, 2 task)".
func (m *MarkSet) Summary() string {
	if m == nil || len(m.refs) == 0 {
		return "0 marked"
	}
	counts := m.KindCounts()
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
	}
	return fmt.Sprintf("%d marked (%s)", len(m.refs), strings.Join(parts, ", "))
}

// Clone returns an independent copy of the MarkSet.
func (m *MarkSet) Clone() *MarkSet {
	if m == nil {
		return NewMarkSet()
	}
	return NewMarkSet(m.refs...)
}
