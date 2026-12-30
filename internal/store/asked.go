package store

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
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
// other writes; the first change that writes what was asked for is checked against it.
type askedWrite struct {
	want optimistic.Request
	met  atomic.Bool
}

func withAsked(ctx context.Context, want optimistic.Request) context.Context {
	return context.WithValue(ctx, askedKey{}, &askedWrite{want: want})
}

// askedFor is nil when this change is none that an open write asked for. Then all of what follows
// does nothing.
func askedFor(ctx context.Context, ref domain.Ref, patch map[string]any) *askedWrite {
	a, _ := ctx.Value(askedKey{}).(*askedWrite)
	if a == nil || !a.about(ref, patch) {
		return nil
	}
	return a
}

func (a *askedWrite) about(ref domain.Ref, patch map[string]any) bool {
	if a.met.Load() || a.want.Ref() != ref {
		return false
	}
	for name := range patch {
		if _, ok := a.want.Value(name); ok {
			return true
		}
	}
	return false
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

func (a *askedWrite) done() {
	if a != nil {
		a.met.Store(true)
	}
}
