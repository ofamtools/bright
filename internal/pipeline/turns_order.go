package pipeline

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// inTheWay are the runs that have to end before this one begins. One that waits itself for the end of
// this one is passed over: to wait for it would be to wait for ever. Every other one counts, also
// when its step waits for a run that waits for its turn.
func (k *turnKeeper) inTheWay(t *turn) []*turn {
	return slices.DeleteFunc(k.before(t), func(w *turn) bool { return k.waitsFor(w, t, map[string]bool{}) })
}

// before are the runs at work that a run which waits does not go with, and those that wait only for the
// end of runs like it: when one follows the other, their turn would never come.
func (k *turnKeeper) before(t *turn) (others []*turn) {
	for _, id := range slices.Sorted(maps.Keys(k.working)) {
		if w := k.working[id]; !t.goesWith(w) {
			others = append(others, w)
		}
	}
	for _, w := range k.waiting {
		if w != t && w.isAfter(t.pipeline()) {
			others = append(others, w)
		}
	}
	return others
}

// waitsFor reports whether a run cannot go on before the other one has ended.
func (k *turnKeeper) waitsFor(t, other *turn, seen map[string]bool) bool {
	if t == other {
		return true
	}
	if seen[t.run()] {
		return false
	}
	seen[t.run()] = true
	var next []*turn
	for _, id := range k.calls[t.run()] {
		if w := k.byRun(id); w != nil {
			next = append(next, w)
		}
	}
	if k.working[t.run()] == nil {
		next = append(next, k.before(t)...)
	}
	return slices.ContainsFunc(next, func(w *turn) bool { return k.waitsFor(w, other, seen) })
}

func (k *turnKeeper) byRun(runID string) *turn {
	if w := k.working[runID]; w != nil {
		return w
	}
	if i := slices.IndexFunc(k.waiting, func(w *turn) bool { return w.run() == runID }); i >= 0 {
		return k.waiting[i]
	}
	return nil
}

// namesOf are the names of runs for people. Those of the same pipeline have their values with them.
func namesOf(turns []*turn) (names []string) {
	times := map[string]int{}
	for _, t := range turns {
		times[t.name()]++
	}
	for _, t := range turns {
		name := t.name()
		if times[name] > 1 {
			name = t.longName()
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// shortValues are the short ones of what a run was started with.
func shortValues(values map[string]any) string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		switch values[name].(type) {
		case string, bool, float64:
			out = append(out, fmt.Sprintf("%s %s", name, truncate(domain.FormatValue(values[name]), 40)))
		}
	}
	return truncate(strings.Join(out, ", "), 80)
}
