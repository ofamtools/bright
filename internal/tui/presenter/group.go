package presenter

import (
	"cmp"
	"slices"

	"bright/internal/tui/value"
)

// Named is a collection as one side or one tab.
type Named struct {
	Name, Title, Tone string
	Of                CollectionPresenter
}

// group is Split and Tabs: it answers for the active one of its parts.
type group struct {
	parts  []Named
	active int
	split  bool
}

// NewSplit presents two sides. Focused stays the row of the left one, which the right one is about.
func NewSplit(left, right CollectionPresenter, st value.RegionState) CollectionPresenter {
	return newGroup([]Named{{Name: "left", Of: left}, {Name: "right", Of: right}}, st.Tab, true)
}

// NewTabs presents one of several collections. It needs at least one.
func NewTabs(st value.RegionState, parts ...Named) CollectionPresenter {
	return newGroup(slices.Clone(parts), st.Tab, false)
}

func newGroup(parts []Named, active string, split bool) group {
	at := slices.IndexFunc(parts, func(p Named) bool { return p.Name == active })
	return group{parts: parts, active: max(0, at), split: split}
}

func (g group) now() CollectionPresenter { return g.parts[g.active].Of }

func (g group) LoadState() value.LoadState { return g.now().LoadState() }
func (g group) Count() int                 { return g.now().Count() }
func (g group) Window(height int) (value.ScrollWindow, []ItemPresenter) {
	return g.now().Window(height)
}
func (g group) Selected() []value.Ref          { return g.now().Selected() }
func (g group) Facts() value.Facts             { return g.now().Facts() }
func (g group) Capabilities() []value.ActionID { return g.now().Capabilities() }

func (g group) Focused() (ItemPresenter, bool) {
	if g.split {
		return g.parts[0].Of.Focused()
	}
	return g.now().Focused()
}

// State is which part is active. Each part has a state of its own.
func (g group) State() value.RegionState { return value.RegionState{Tab: g.parts[g.active].Name} }

func (g group) Parts() []PartView {
	out := make([]PartView, len(g.parts))
	for n, p := range g.parts {
		out[n] = PartView{Name: p.Name, Title: cmp.Or(p.Title, p.Name), Tone: p.Tone, Count: p.Of.Count(), Active: n == g.active}
	}
	return out
}

func (g group) Part(name string) (CollectionPresenter, bool) {
	for _, p := range g.parts {
		if p.Name == name {
			return p.Of, true
		}
	}
	return nil, false
}

func (g group) Transition(m value.UIMotion) (CollectionPresenter, []value.Op, []value.Effect) {
	if m.Kind == value.MotionSwitch {
		if _, ok := g.Part(m.Name); !ok {
			return g, nil, nil
		}
		return newGroup(g.parts, m.Name, g.split), nil, nil
	}
	next, ops, effects := g.now().Transition(m)
	g.parts = slices.Clone(g.parts)
	g.parts[g.active].Of = next
	return g, ops, effects
}
