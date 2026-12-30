package store

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// storedLink is a relation with what decides its place: the newest first.
type storedLink struct {
	made string
	rel  domain.Relation
}

func (l storedLink) madeAt() string            { return l.made }
func (l storedLink) relation() domain.Relation { return l.rel }

func (l storedLink) compare(other storedLink) int {
	return cmp.Or(strings.Compare(other.made, l.made), l.key().compare(other.key()))
}

func (l storedLink) key() linkKey { return linkKey{l.rel.From, l.rel.Edge, l.rel.To} }

func (l storedLink) same(other storedLink) bool {
	return l.made == other.made && reflect.DeepEqual(l.rel.Meta, other.rel.Meta)
}

// linkKey is what there can be only one relation of.
type linkKey struct {
	from domain.Ref
	edge string
	to   domain.Ref
}

func (k linkKey) compare(other linkKey) int {
	return cmp.Or(compareRefs(k.from, other.from), strings.Compare(k.edge, other.edge), compareRefs(k.to, other.to))
}

func compareRefs(a, b domain.Ref) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID))
}

// linkIndex has every relation at both of its ends, and in one list. A write changes only the
// entries of the records that it links. The list is brought up to date when somebody asks for it.
type linkIndex struct {
	byRef     map[domain.Ref][]*storedLink // the newest first
	order     []*storedLink                // the list, in its order
	relations []domain.Relation            // the list, as others get it: never changed in place
	came      map[linkKey]*storedLink      // not in the list yet
	gone      map[linkKey]*storedLink      // still in the list
}

// newLinkIndex takes relations that come the newest first.
func newLinkIndex(links []storedLink) *linkIndex {
	x := &linkIndex{
		byRef: map[domain.Ref][]*storedLink{}, came: map[linkKey]*storedLink{}, gone: map[linkKey]*storedLink{},
		order: make([]*storedLink, len(links)), relations: make([]domain.Relation, len(links)),
	}
	x.fill(links)
	return x
}

func (x *linkIndex) fill(links []storedLink) {
	for i := range links {
		link := &links[i]
		x.order[i], x.relations[i] = link, link.relation()
		for _, end := range link.ends() {
			x.byRef[end] = append(x.byRef[end], link)
		}
	}
}

// ends are the records that the relation links: one, when it links a record to itself.
func (l storedLink) ends() []domain.Ref {
	if l.rel.From == l.rel.To {
		return []domain.Ref{l.rel.From}
	}
	return []domain.Ref{l.rel.From, l.rel.To}
}

func compareLinks(a, b *storedLink) int { return a.compare(*b) }

func (x *linkIndex) of(ref domain.Ref) []domain.Relation {
	links := x.byRef[ref]
	if len(links) == 0 {
		return nil
	}
	out := make([]domain.Relation, len(links))
	for i, link := range links {
		out[i] = link.relation()
	}
	return out
}

// take puts the relations that were read in place of those of the touched records, and says which
// came and went.
func (x *linkIndex) take(touched map[domain.Ref]touch, read []storedLink) (changed []domain.Relation) {
	fresh := make(map[linkKey]storedLink, len(read))
	for _, link := range read {
		fresh[link.key()] = link
	}
	old := map[linkKey]*storedLink{}
	for ref, t := range touched {
		for _, link := range x.byRef[ref] {
			if t.hasAround() || link.relation().From == ref {
				old[link.key()] = link
			}
		}
	}
	for _, link := range slices.SortedFunc(maps.Values(old), compareLinks) {
		if now, still := fresh[link.key()]; still && link.same(now) {
			delete(fresh, link.key())
			continue
		}
		x.remove(link)
		changed = append(changed, link.relation())
	}
	for _, link := range slices.SortedFunc(maps.Values(fresh), storedLink.compare) {
		x.add(&link)
		changed = append(changed, link.relation())
	}
	return changed
}

func (x *linkIndex) add(link *storedLink) {
	for _, end := range link.ends() {
		at, _ := slices.BinarySearchFunc(x.byRef[end], link, compareLinks)
		x.byRef[end] = slices.Insert(x.byRef[end], at, link)
	}
	x.came[link.key()] = link
}

func (x *linkIndex) remove(link *storedLink) {
	for _, end := range link.ends() {
		if at, ok := slices.BinarySearchFunc(x.byRef[end], link, compareLinks); ok {
			x.byRef[end] = slices.Delete(x.byRef[end], at, at+1)
		}
		if len(x.byRef[end]) == 0 {
			delete(x.byRef, end)
		}
	}
	if x.came[link.key()] == link { // the list never had it
		delete(x.came, link.key())
	} else {
		x.gone[link.key()] = link
	}
}

// listed is false while the list waits for relations that came or went.
func (x *linkIndex) listed() bool { return len(x.came)+len(x.gone) == 0 }

// all is the list. What did not change is copied as it is, and nothing is sorted again.
func (x *linkIndex) all() []domain.Relation {
	if x.listed() {
		return x.relations
	}
	came := slices.SortedFunc(maps.Values(x.came), compareLinks)
	gone := slices.SortedFunc(maps.Values(x.gone), compareLinks)
	room := len(x.order) - len(gone) + len(came)
	order, relations := make([]*storedLink, 0, room), make([]domain.Relation, 0, room)
	from := 0
	keep := func(to int) {
		order, relations = append(order, x.order[from:to]...), append(relations, x.relations[from:to]...)
		from = to
	}
	for len(came)+len(gone) > 0 {
		if len(gone) > 0 && (len(came) == 0 || compareLinks(gone[0], came[0]) <= 0) {
			at, _ := slices.BinarySearchFunc(x.order, gone[0], compareLinks)
			keep(at)
			from, gone = at+1, gone[1:]
			continue
		}
		at, _ := slices.BinarySearchFunc(x.order, came[0], compareLinks)
		keep(max(at, from))
		order, relations = append(order, came[0]), append(relations, came[0].relation())
		came = came[1:]
	}
	keep(len(x.order))
	x.order, x.relations = order, relations
	clear(x.came)
	clear(x.gone)
	return x.relations
}
