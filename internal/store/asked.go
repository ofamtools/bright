package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// ConflictError says that somebody else changed what a write was to change. Nothing was saved.
type ConflictError struct {
	now   domain.Record
	names []string
}

// Now is the record as it is saved.
func (e *ConflictError) Now() domain.Record { return e.now }

// Names are the properties that are not as they were when the owner acted.
func (e *ConflictError) Names() []string { return e.names }

func (e *ConflictError) Error() string {
	parts := make([]string, len(e.names))
	for i, name := range e.names {
		parts[i] = fmt.Sprintf("%s is now %q", name, e.now.StringProp(name))
	}
	return "somebody else changed it meanwhile: " + strings.Join(parts, ", ")
}

type askedKey struct{}

// askedWrite is the open write that an action saves. The action can be a long way, with rules and
// other writes; the first change of each record that writes what was asked for is checked against it.
type askedWrite struct {
	want optimistic.Request

	mu  sync.Mutex // guards met
	met map[domain.Ref]bool
}

func withAsked(ctx context.Context, want optimistic.Request) context.Context {
	return context.WithValue(ctx, askedKey{}, &askedWrite{want: want, met: map[domain.Ref]bool{}})
}

func askedIn(ctx context.Context) *askedWrite {
	a, _ := ctx.Value(askedKey{}).(*askedWrite)
	return a
}

// askedFor is nil when this change is none that an open write asked for. Then all of what follows
// does nothing.
func askedFor(ctx context.Context, ref domain.Ref, patch map[string]any) *askedWrite {
	a := askedIn(ctx)
	if a == nil || !a.about(ref, patch) {
		return nil
	}
	return a
}

func (a *askedWrite) about(ref domain.Ref, patch map[string]any) bool {
	if a.was(ref) {
		return false
	}
	for name := range patch {
		if _, ok := a.want.Value(ref, name); ok {
			return !a.want.Makes(ref)
		}
	}
	return false
}

func (a *askedWrite) was(ref domain.Ref) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.met[ref]
}

// accepts refuses the change when somebody else changed the same properties since the owner looked.
func (a *askedWrite) accepts(now domain.Record) error {
	if a == nil {
		return nil
	}
	if names := a.want.Conflicts(now, optimistic.Same); len(names) > 0 {
		return &ConflictError{now: ownRecord(now), names: names}
	}
	return nil
}

// moment is when the owner acted, which is what the window shows already as the last change. A
// record does not get older by it.
func (a *askedWrite) moment(before domain.Record, now time.Time) time.Time {
	if a == nil {
		return now
	}
	if at := a.want.At(); at.After(before.UpdatedAt) {
		return at
	}
	return before.UpdatedAt
}

func (a *askedWrite) done(ref domain.Ref) {
	if a != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.met[ref] = true
	}
}

// madeAt is when the owner made this record, or now when no open write asked for it.
func madeAt(ctx context.Context, ref domain.Ref, now time.Time) time.Time {
	return askedIn(ctx).madeAt(ref, now)
}

func (a *askedWrite) madeAt(ref domain.Ref, now time.Time) time.Time {
	if a != nil && a.want.Makes(ref) {
		return a.want.At()
	}
	return now
}

// linkedAt is the same for a relation.
func linkedAt(ctx context.Context, from domain.Ref, edge string, to domain.Ref, now time.Time) time.Time {
	return askedIn(ctx).linkedAt(from, edge, to, now)
}

func (a *askedWrite) linkedAt(from domain.Ref, edge string, to domain.Ref, now time.Time) time.Time {
	if a != nil && a.want.Links(from, edge, to) {
		return a.want.At()
	}
	return now
}
