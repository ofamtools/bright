package defs

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

type snapshot struct {
	nouns    map[string]NounDef
	actions  map[ActionID]ActionSpec
	views    map[string]ViewRecord
	bindings map[string]Binding
	records  map[Ref]Record
}

// Registry is the strictly encapsulated, thread-safe implementation of Definitions.
type Registry struct {
	loadMu     sync.Mutex // orders whole Loads; taken before mu, never held by readers
	mu         sync.RWMutex
	version    Version
	snap       snapshot
	tombstones map[Ref]struct{}
	problems   []Problem
	watchers   map[uint64]chan Version
	nextWatch  uint64
}

var _ Definitions = (*Registry)(nil)

// New returns an empty Definitions Registry.
func New() *Registry { return &Registry{snap: emptySnapshot(), tombstones: map[Ref]struct{}{}} }

func emptySnapshot() snapshot {
	return snapshot{
		nouns: map[string]NounDef{}, actions: map[ActionID]ActionSpec{},
		views: map[string]ViewRecord{}, bindings: map[string]Binding{}, records: map[Ref]Record{},
	}
}

// Load validates and atomically activates layers. If any problem has Refused=true,
// the previously active snapshot stays live and Version does not advance.
func (r *Registry) Load(ctx context.Context, layers ...Layer) (Version, []Problem) {
	r.loadMu.Lock()
	defer r.loadMu.Unlock()
	if err := ctx.Err(); err != nil {
		prob := []Problem{{Message: err.Error(), Refused: true}}
		r.mu.Lock()
		v := r.version
		r.problems = prob
		r.mu.Unlock()
		return v, slices.Clone(prob)
	}
	r.mu.RLock()
	tombs := maps.Clone(r.tombstones)
	r.mu.RUnlock()
	if tombs == nil {
		tombs = map[Ref]struct{}{}
	}
	cand, origins, probs := mergeLayers(layers, tombs)
	probs = append(probs, validateLinks(&cand, tombs, origins)...)
	slices.SortFunc(probs, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Message, b.Message))
	})

	refused := slices.ContainsFunc(probs, func(p Problem) bool { return p.Refused })
	r.mu.Lock()
	r.problems = slices.Clone(probs)
	if refused {
		v := r.version
		r.mu.Unlock()
		return v, probs
	}
	r.snap, r.tombstones = cand, tombs
	r.version++
	v := r.version
	for _, ch := range r.watchers {
		notifyLatest(ch, v)
	}
	r.mu.Unlock()
	return v, probs
}

func (r *Registry) Noun(kind string) (NounDef, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n, ok := r.snap.nouns[kind]
	return cloneNoun(n), ok
}

func (r *Registry) Property(kind, name string) (Property, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.snap.nouns[kind].Properties {
		if p.Name == name {
			return cloneProperty(p), true
		}
	}
	return Property{}, false
}

func (r *Registry) Action(id ActionID) (ActionSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.snap.actions[id]
	return cloneAction(a), ok
}

func (r *Registry) View(id string) (ViewRecord, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.snap.views[id]
	return cloneView(v), ok
}

func (r *Registry) Bindings(chain ContextChain) []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	type ranked struct {
		b     Binding
		depth int
	}
	var hits []ranked
	for _, b := range r.snap.bindings {
		if depth, ok := matchScope(b.Scope, chain); ok {
			hits = append(hits, ranked{b: cloneBinding(b), depth: depth})
		}
	}
	slices.SortFunc(hits, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Compare(b.b.Priority, a.b.Priority), cmp.Compare(a.b.ID, b.b.ID))
	})
	out := make([]Binding, len(hits))
	for i, h := range hits {
		out[i] = h.b
	}
	return out
}

func (r *Registry) Problems() []Problem {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.problems)
}

func (r *Registry) Watch(ctx context.Context) <-chan Version {
	ch := make(chan Version, 1)
	if ctx.Err() != nil {
		close(ch)
		return ch
	}
	r.mu.Lock()
	r.nextWatch++
	id := r.nextWatch
	if r.watchers == nil {
		r.watchers = map[uint64]chan Version{}
	}
	r.watchers[id] = ch
	r.mu.Unlock()
	context.AfterFunc(ctx, func() {
		r.mu.Lock()
		if w, ok := r.watchers[id]; ok {
			delete(r.watchers, id)
			close(w)
		}
		r.mu.Unlock()
	})
	return ch
}

func mergeLayers(layers []Layer, tombs map[Ref]struct{}) (snapshot, map[Ref]string, []Problem) {
	cand, origins := emptySnapshot(), map[Ref]string{}
	var probs []Problem
	refuse := func(file, path, msg string) {
		probs = append(probs, Problem{File: file, Path: path, Message: msg, Refused: true})
	}
	take := func(origin Origin, ref Ref, file string) bool {
		if origin == OriginBuiltin {
			if _, gone := tombs[ref]; gone {
				return false
			}
		} else {
			delete(tombs, ref)
		}
		origins[ref] = file
		return true
	}
	for _, l := range layers {
		origin := cmp.Or(l.Origin, OriginBuiltin)
		for _, ref := range l.Removed {
			if ref.Kind == "" || ref.ID == "" {
				refuse(l.File, "removed", "removed ref requires kind and id")
				continue
			}
			delete(cand.records, ref)
			switch ref.Kind {
			case "noun":
				delete(cand.nouns, ref.ID)
			case "action":
				delete(cand.actions, ActionID(ref.ID))
			case "view":
				delete(cand.views, ref.ID)
			case "binding":
				delete(cand.bindings, ref.ID)
			}
			tombs[ref] = struct{}{}
		}
		for _, n := range l.Nouns {
			if k := strings.TrimSpace(n.Kind); k == "" {
				refuse(l.File, "nouns", "noun kind is required")
			} else if take(origin, Ref{Kind: "noun", ID: k}, l.File) {
				cand.nouns[k] = cloneNoun(n)
			}
		}
		for _, a := range l.Actions {
			if strings.TrimSpace(string(a.ID)) == "" {
				refuse(l.File, "actions", "action id is required")
			} else if !a.Surface.Valid() {
				refuse(l.File, "actions."+string(a.ID)+".surface", fmt.Sprintf("unknown surface %d", uint8(a.Surface)))
			} else if take(origin, Ref{Kind: "action", ID: string(a.ID)}, l.File) {
				cand.actions[a.ID] = cloneAction(a)
			}
		}
		for _, v := range l.Views {
			if strings.TrimSpace(v.ID) == "" {
				refuse(l.File, "views", "view id is required")
			} else if take(origin, Ref{Kind: "view", ID: v.ID}, l.File) {
				cand.views[v.ID] = cloneView(v)
			}
		}
		for _, b := range l.Bindings {
			if strings.TrimSpace(b.ID) == "" || strings.TrimSpace(string(b.Action)) == "" || len(b.Keys) == 0 {
				refuse(l.File, "bindings."+b.ID, "binding requires id, action, and keys")
			} else if take(origin, Ref{Kind: "binding", ID: b.ID}, l.File) {
				cp := cloneBinding(b)
				cp.Origin = cmp.Or(cp.Origin, origin)
				cand.bindings[cp.ID] = cp
			}
		}
		for _, rec := range l.Records {
			if rec.Ref.Kind == "" || rec.Ref.ID == "" {
				refuse(l.File, "records", "record ref requires kind and id")
			} else if take(origin, rec.Ref, l.File) {
				cand.records[rec.Ref] = Record{Ref: rec.Ref, Fields: slices.Clone(rec.Fields)}
			}
		}
	}
	return cand, origins, probs
}

func validateLinks(cand *snapshot, tombs map[Ref]struct{}, origins map[Ref]string) []Problem {
	var probs []Problem
	refuse := func(file, path, msg string) {
		probs = append(probs, Problem{File: file, Path: path, Message: msg, Refused: true})
	}
	for kind, n := range cand.nouns {
		for _, e := range n.Edges {
			for _, target := range e.Kinds {
				if _, ok := cand.nouns[target]; !ok {
					refuse(origins[Ref{Kind: "noun", ID: kind}], "nouns."+kind+".edges."+e.Relation, fmt.Sprintf("edge %q targets unknown noun %q", e.Relation, target))
				}
			}
		}
	}
	for id, a := range cand.actions {
		if a.Noun != "" {
			if _, ok := cand.nouns[a.Noun]; !ok {
				refuse(origins[Ref{Kind: "action", ID: string(id)}], "actions."+string(id)+".noun", fmt.Sprintf("action %q references unknown noun %q", id, a.Noun))
			}
		}
	}
	for id, b := range cand.bindings {
		if _, ok := cand.actions[b.Action]; !ok {
			if _, removed := tombs[Ref{Kind: "action", ID: string(b.Action)}]; removed && b.Origin == OriginBuiltin {
				delete(cand.bindings, id)
				continue
			}
			refuse(origins[Ref{Kind: "binding", ID: id}], "bindings."+id+".action", fmt.Sprintf("binding %q references unknown action %q", id, b.Action))
		}
	}
	for id, v := range cand.views {
		if v.Noun == "" {
			continue
		}
		file := origins[Ref{Kind: "view", ID: id}]
		noun, ok := cand.nouns[v.Noun]
		if !ok {
			refuse(file, "views."+id+".noun", fmt.Sprintf("view %q references unknown noun %q", id, v.Noun))
			continue
		}
		for _, prop := range v.Properties {
			if !slices.ContainsFunc(noun.Properties, func(p Property) bool { return p.Name == prop }) {
				refuse(file, "views."+id+".properties."+prop, fmt.Sprintf("view %q references unknown property %q on noun %q", id, prop, v.Noun))
			}
		}
	}
	return probs
}

func matchScope(scope ScopeRef, chain ContextChain) (int, bool) {
	if scope == (ScopeRef{}) {
		return len(chain), true
	}
	for i, c := range chain {
		if (scope.Ref.Kind == "" || scope.Ref.Kind == c.Ref.Kind) && (scope.Ref.ID == "" || scope.Ref.ID == c.Ref.ID) &&
			(scope.Property == "" || scope.Property == c.Property) && (scope.Trait == "" || scope.Trait == c.Trait) {
			return i, true
		}
	}
	return 0, false
}

func notifyLatest(ch chan Version, v Version) {
	select {
	case ch <- v:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- v:
	default:
	}
}

func cloneProperty(p Property) Property {
	p.Options, p.RefKinds = slices.Clone(p.Options), slices.Clone(p.RefKinds)
	return p
}
func cloneProps(ps []Property) []Property {
	out := make([]Property, len(ps))
	for i, p := range ps {
		out[i] = cloneProperty(p)
	}
	return out
}
func cloneNoun(n NounDef) NounDef {
	n.Properties, n.Edges = cloneProps(n.Properties), slices.Clone(n.Edges)
	for i := range n.Edges {
		n.Edges[i].Kinds = slices.Clone(n.Edges[i].Kinds)
	}
	return n
}
func cloneAction(a ActionSpec) ActionSpec {
	a.Params, a.Result = cloneProps(a.Params), cloneProps(a.Result)
	return a
}
func cloneView(v ViewRecord) ViewRecord {
	v.Properties, v.Fields = slices.Clone(v.Properties), slices.Clone(v.Fields)
	return v
}
func cloneBinding(b Binding) Binding {
	b.Keys, b.Args = slices.Clone(b.Keys), slices.Clone(b.Args)
	return b
}
