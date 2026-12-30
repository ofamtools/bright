package store

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"ofam.dev/mabuchii/internal/domain"
)

// linkList is all relations in one list, the newest first. The first who asks for it has it made
// from an older list and what came and went since; until then it costs nothing. Everything but
// base stays as it is once others have the list.
type linkList struct {
	base       atomic.Pointer[linkList] // the older list, which is made; nil when this one is made too
	came, gone map[linkKey]*storedLink
	making     sync.Once
	order      []*storedLink
	relations  []domain.Relation
}

// madeList is a list of links that come the newest first.
func madeList(order []*storedLink) *linkList {
	l := &linkList{order: order, relations: make([]domain.Relation, len(order))}
	for i, link := range order {
		l.relations[i] = link.relation()
	}
	return l
}

// waits is what this list is to be made of. It is false when the list is made.
func (l *linkList) waits() (base *linkList, came, gone map[linkKey]*storedLink, waits bool) {
	base = l.base.Load()
	return base, l.came, l.gone, base != nil
}

// with is the list after some links went and others came.
func (l *linkList) with(gone, came []*storedLink) *linkList {
	if len(gone)+len(came) == 0 {
		return l
	}
	next := &linkList{came: map[linkKey]*storedLink{}, gone: map[linkKey]*storedLink{}}
	base, before, after, waits := l.waits()
	if waits {
		next.came, next.gone = maps.Clone(before), maps.Clone(after)
	} else {
		base = l
	}
	next.base.Store(base)
	for _, link := range gone {
		if next.came[link.key()] == link { // the older list never had it
			delete(next.came, link.key())
		} else {
			next.gone[link.key()] = link
		}
	}
	for _, link := range came {
		next.came[link.key()] = link
	}
	return next
}

func (l *linkList) all() []domain.Relation {
	l.making.Do(func() {
		if base, came, gone, waits := l.waits(); waits {
			l.order, l.relations = base.merged(slices.SortedFunc(maps.Values(gone), compareLinks), slices.SortedFunc(maps.Values(came), compareLinks))
			l.base.Store(nil) // or every list there ever was is kept
		}
	})
	return l.relations
}

// merged copies what did not change as it is, and sorts nothing again.
func (l *linkList) merged(gone, came []*storedLink) ([]*storedLink, []domain.Relation) {
	room := len(l.order) - len(gone) + len(came)
	order, relations := make([]*storedLink, 0, room), make([]domain.Relation, 0, room)
	from := 0
	keep := func(to int) {
		order, relations = append(order, l.order[from:to]...), append(relations, l.relations[from:to]...)
		from = to
	}
	for len(came)+len(gone) > 0 {
		if len(gone) > 0 && (len(came) == 0 || compareLinks(gone[0], came[0]) <= 0) {
			at, _ := slices.BinarySearchFunc(l.order, gone[0], compareLinks)
			keep(at)
			from, gone = at+1, gone[1:]
			continue
		}
		at, _ := slices.BinarySearchFunc(l.order, came[0], compareLinks)
		keep(max(at, from))
		order, relations = append(order, came[0]), append(relations, came[0].relation())
		came = came[1:]
	}
	keep(len(l.order))
	return order, relations
}
