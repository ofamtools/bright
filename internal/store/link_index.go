package store

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// storedLink is a relation with what decides its place: the newest first.
type storedLink struct {
	made string
	rel  domain.Relation
}

// newLink is a relation as it will be stored.
func newLink(rel domain.Relation) storedLink {
	return storedLink{made: rel.CreatedAt.Format(time.RFC3339Nano), rel: rel}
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

// source is the record that the relation starts at, target the one that it leads to.
func (k linkKey) source() domain.Ref { return k.from }
func (k linkKey) target() domain.Ref { return k.to }
func (k linkKey) name() string       { return k.edge }

// columns are the values of from_kind, from_id, edge, to_kind and to_id.
func (k linkKey) columns() []any {
	return []any{k.from.Kind, k.from.ID, k.edge, k.to.Kind, k.to.ID}
}

func (k linkKey) compare(other linkKey) int {
	return cmp.Or(compareRefs(k.from, other.from), strings.Compare(k.edge, other.edge), compareRefs(k.to, other.to))
}

func compareRefs(a, b domain.Ref) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID))
}

// linkIndex has every relation at both of its ends, and in one list. Nobody changes one: taking in
// a write gives another, with other entries for the records that the write links.
type linkIndex struct {
	byRef shards[domain.Ref, []*storedLink] // the newest first
	list  *linkList
}

// newLinkIndex takes relations that come the newest first.
func newLinkIndex(links []storedLink) linkIndex {
	order, byRef := make([]*storedLink, len(links)), shards[domain.Ref, []*storedLink]{}.edit()
	for i := range links {
		link := &links[i]
		order[i] = link
		for _, end := range link.ends() {
			at, _ := byRef.get(end)
			byRef.set(end, append(at, link))
		}
	}
	return linkIndex{byRef: byRef.done(), list: madeList(order)}
}

// ends are the records that the relation links: one, when it links a record to itself.
func (l storedLink) ends() []domain.Ref {
	if l.rel.From == l.rel.To {
		return []domain.Ref{l.rel.From}
	}
	return []domain.Ref{l.rel.From, l.rel.To}
}

func compareLinks(a, b *storedLink) int { return a.compare(*b) }

func (x linkIndex) of(ref domain.Ref) []domain.Relation {
	links, _ := x.byRef.get(ref)
	if len(links) == 0 {
		return nil
	}
	out := make([]domain.Relation, len(links))
	for i, link := range links {
		out[i] = link.relation()
	}
	return out
}

// from are the relations that start at a record.
func (x linkIndex) from(ref domain.Ref) (out []storedLink) {
	links, _ := x.byRef.get(ref)
	for _, link := range links {
		if link.relation().From == ref {
			out = append(out, *link)
		}
	}
	return out
}

func (x linkIndex) all() []domain.Relation { return x.list.all() }

// take gives the index with the relations that were read in place of those of the touched records,
// and says which came and went.
func (x linkIndex) take(touched map[domain.Ref]touch, read []storedLink) (next linkIndex, changed []domain.Relation) {
	fresh := make(map[linkKey]storedLink, len(read))
	for _, link := range read {
		fresh[link.key()] = link
	}
	old := map[linkKey]*storedLink{}
	for ref, t := range touched {
		links, _ := x.byRef.get(ref)
		for _, link := range links {
			if t.hasAround() || link.relation().From == ref {
				old[link.key()] = link
			}
		}
	}
	var gone, came []*storedLink
	for _, link := range slices.SortedFunc(maps.Values(old), compareLinks) {
		if now, still := fresh[link.key()]; still && link.same(now) {
			delete(fresh, link.key())
			continue
		}
		gone, changed = append(gone, link), append(changed, link.relation())
	}
	for _, link := range slices.SortedFunc(maps.Values(fresh), storedLink.compare) {
		came, changed = append(came, &link), append(changed, link.relation())
	}
	if len(changed) == 0 {
		return x, nil
	}
	byRef := x.byRef.edit()
	for _, link := range gone {
		for _, end := range link.ends() {
			links, _ := byRef.get(end)
			links = slices.DeleteFunc(slices.Clone(links), func(l *storedLink) bool { return l == link })
			if len(links) == 0 {
				byRef.drop(end)
			} else {
				byRef.set(end, links)
			}
		}
	}
	for _, link := range came {
		for _, end := range link.ends() {
			links, _ := byRef.get(end)
			at, _ := slices.BinarySearchFunc(links, link, compareLinks)
			byRef.set(end, slices.Insert(slices.Clone(links), at, link))
		}
	}
	return linkIndex{byRef: byRef.done(), list: x.list.with(gone, came)}, changed
}
