package cache

import (
	"cmp"
	"context"
	"errors"
	"slices"
)

// entry is one list in memory.
type entry struct {
	list    RecordList
	scopes  []Scope
	used    uint64
	expired bool
}

func newEntry(list RecordList, scopes []Scope, used uint64) *entry {
	return &entry{list: list, scopes: scopes, used: used}
}

func (e *entry) madeOf(scopes []Scope) bool { return overlap(e.scopes, scopes) }
func (e *entry) expire()                    { e.expired = true }
func (e *entry) value() RecordList          { return e.list }
func (e *entry) lastUse() uint64            { return e.used }
func (e *entry) compareUse(other *entry) int {
	return cmp.Compare(e.used, other.lastUse())
}

func (e *entry) use(at uint64) RecordList {
	e.used = at
	return e.list
}

// holds is whether the list is still good when the scopes are where now says.
func (e *entry) holds(now []Epoch) bool {
	return !e.expired && !slices.ContainsFunc(now, func(at Epoch) bool {
		return at.Number > e.list.Epoch.Number && slices.Contains(e.scopes, at.Scope)
	})
}

// flight is one reading that is under way. Its answer is there once done is closed.
type flight struct {
	scopes []Scope
	done   chan struct{}
	got    Loaded[RecordList]
}

func newFlight(scopes []Scope) *flight {
	return &flight{scopes: slices.Clone(scopes), done: make(chan struct{})}
}

func (f *flight) madeOf(scopes []Scope) bool { return overlap(f.scopes, scopes) }
func (f *flight) madeFrom() []Scope          { return f.scopes }

func (f *flight) end(got Loaded[RecordList]) {
	f.got = got
	close(f.done)
}

func (f *flight) wait(ctx context.Context) Loaded[RecordList] {
	select {
	case <-f.done:
		return f.got
	case <-ctx.Done():
		return Loaded[RecordList]{State: Failed, Err: ctx.Err()}
	}
}

func overlap(x, y []Scope) bool {
	return slices.ContainsFunc(x, func(s Scope) bool { return slices.Contains(y, s) })
}

func gaveUp(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
