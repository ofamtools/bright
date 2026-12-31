package keymap

import (
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionPrefix is the noun part of an action ID: what stands before the first dot.
func ActionPrefix(id string) string {
	if p, _, ok := strings.Cut(id, "."); ok && p != "" {
		return p
	}
	return id
}

// ActionContext is what a list of actions is opened on. OwnModes are the minor modes of the
// focused record, ParentModes those of each of its parents, the nearest first.
type ActionContext struct {
	Facts       domain.Facts
	OwnModes    []string
	ParentModes [][]string
	Global      bool // with the actions that work everywhere
	Others      bool // with all the rest, under ScopeOther
	Unguarded   bool // global actions show even when their guard does not hold
}

// PlacedAction is an action with its ring of the ContextChain and its live key.
type PlacedAction struct {
	Spec  catalog.ActionSpec
	Scope Scope
	Key   string
	rank  int // within the ring: the mode of the record, or the parent, that it comes from
}

// onAnyRecord is whether sp acts on whatever record has the focus.
func (c ActionContext) onAnyRecord(sp catalog.ActionSpec) bool {
	return c.Facts.HasFocus && c.Facts.FocusedKind != "" &&
		(sp.Noun == "record" || sp.Noun == "relation") && EvalWhen(sp.When, c.Facts)
}

func (c ActionContext) place(sp catalog.ActionSpec) (Scope, int, bool) {
	if pageID, ok := PageMinorModeOwner(sp.Mode); ok {
		if (slices.Contains(c.OwnModes, sp.Mode) || (!IsSubPageMinorMode(sp.Mode) && c.Facts.Page == pageID)) && EvalWhen(sp.When, c.Facts) {
			return ScopePage, 0, true
		}
		return ScopeOther, 0, c.Others
	}
	if IsTraitMinorMode(sp.Mode) {
		if slices.Contains(c.OwnModes, sp.Mode) && EvalWhen(sp.When, c.Facts) {
			return ScopePage, 1, true
		}
		return ScopeOther, 0, c.Others
	}
	if i := slices.Index(c.OwnModes, sp.Mode); i >= 0 {
		return ScopeNoun, i, true
	}
	if c.onAnyRecord(sp) {
		return ScopeNoun, len(c.OwnModes), true
	}
	if i := slices.IndexFunc(c.ParentModes, func(modes []string) bool { return slices.Contains(modes, sp.Mode) }); i >= 0 {
		return ScopeRelated, i, true
	}
	if sp.Mode == "normal" {
		onPage, holds := IsPageScopedWhen(sp.When), EvalWhen(sp.When, c.Facts)
		if onPage && holds {
			return ScopePage, 0, true
		}
		if !onPage && c.Global && (holds || c.Unguarded) {
			return ScopeGlobal, 0, true
		}
	}
	return ScopeOther, 0, c.Others
}

// Place gives the actions that belong in this context, in the order of specs.
func (c ActionContext) Place(specs []catalog.ActionSpec, keys map[string]string) []PlacedAction {
	var out []PlacedAction
	for _, sp := range specs {
		if scope, rank, ok := c.place(sp); ok {
			out = append(out, PlacedAction{Spec: sp, Scope: scope, Key: keys[sp.ID], rank: rank})
		}
	}
	return out
}

// SortPlaced orders actions by ring, then by noun, with nouns and actions that have a key first.
func SortPlaced(rows []PlacedAction) {
	type group struct {
		scope  Scope
		rank   int
		prefix string
	}
	groupOf := func(r PlacedAction) group { return group{r.Scope, r.rank, ActionPrefix(r.Spec.ID)} }
	hasKey := map[group]bool{}
	for _, r := range rows {
		if r.Key != "" {
			hasKey[groupOf(r)] = true
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		ga, gb := groupOf(a), groupOf(b)
		switch {
		case ga.scope != gb.scope:
			return ga.scope < gb.scope
		case ga.rank != gb.rank:
			return ga.rank < gb.rank
		case ga.prefix != gb.prefix && hasKey[ga] != hasKey[gb]:
			return hasKey[ga]
		case ga.prefix != gb.prefix:
			return ga.prefix < gb.prefix
		case (a.Key != "") != (b.Key != ""):
			return a.Key != ""
		case (a.Spec.ID == "ui.motion") != (b.Spec.ID == "ui.motion"):
			return b.Spec.ID == "ui.motion"
		}
		return a.Spec.ID < b.Spec.ID
	})
}
