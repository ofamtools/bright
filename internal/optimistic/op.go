// Package optimistic shows a write before the store has saved it. It knows neither the database
// nor the screen: the facade of internal/store owns the one OptimisticOverlay and lays it over
// each Snapshot, so nobody who reads has to think of it.
package optimistic

import (
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// OpID names one open write. The numbers only grow within one process.
type OpID uint64

// Phase is how far a write is.
type Phase uint8

const (
	Dispatched         Phase = iota // handed to the writer, not drawn yet
	OptimisticRendered              // at least one frame showed it
	Confirmed                       // saved; the snapshot is still older
	Failed                          // refused; not drawn any more, and kept so that it can be tried again
)

func (p Phase) String() string {
	switch p {
	case Dispatched:
		return "dispatched"
	case OptimisticRendered:
		return "shown"
	case Confirmed:
		return "saved"
	}
	return "failed"
}

// PendingOp is one write that the snapshot does not show yet. Only its overlay changes it.
type PendingOp struct {
	id        OpID
	ref       domain.Ref
	set       map[string]any // absolute values, never "the other one"; nil removes the property
	was       map[string]any // the same properties when the owner acted, for the conflict check
	at        time.Time      // when the owner acted; the store saves this as updatedAt
	baseEpoch int64          // the snapshot that the owner looked at
	newEpoch  int64          // where the write landed, once it is confirmed
	phase     Phase
	err       error
}

func (op PendingOp) ID() OpID             { return op.id }
func (op PendingOp) Ref() domain.Ref      { return op.ref }
func (op PendingOp) At() time.Time        { return op.at }
func (op PendingOp) BaseEpoch() int64     { return op.baseEpoch }
func (op PendingOp) Phase() Phase         { return op.phase }
func (op PendingOp) Err() error           { return op.err }
func (op PendingOp) Names() []string      { return slices.Sorted(maps.Keys(op.set)) }
func (op PendingOp) drawn() bool          { return op.phase != Failed }
func (op PendingOp) about(id OpID) bool   { return op.id == id }
func (op PendingOp) sets() map[string]any { return op.set }

// Request is the copy that crosses to the goroutine of the writer.
func (op PendingOp) Request() Request {
	return Request{id: op.id, ref: op.ref, at: op.at, set: maps.Clone(op.set), was: maps.Clone(op.was)}
}

// Apply returns rec as it will be. It never writes to rec, which is shared.
func (op PendingOp) Apply(rec domain.Record) domain.Record {
	if !op.drawn() || rec.Ref() != op.ref {
		return rec
	}
	at := op.at
	if rec.UpdatedAt.After(at) { // somebody wrote later, and a record does not get older
		at = rec.UpdatedAt
	}
	out, _, err := Patched(rec, op.set, at)
	if err != nil {
		return rec // the writer refuses it too, and says why
	}
	return out
}

func (op *PendingOp) draw() {
	if op.phase == Dispatched {
		op.phase = OptimisticRendered
	}
}

func (op *PendingOp) confirm(epoch int64) { op.phase, op.newEpoch = Confirmed, epoch }

// Rollback stops drawing the op. The snapshot was never touched, so there is nothing to restore.
func (op *PendingOp) Rollback(err error) { op.phase, op.err = Failed, err }

func (op PendingOp) shownBy(snapshotEpoch int64) bool {
	return op.phase == Confirmed && snapshotEpoch >= op.newEpoch
}

// Request is an immutable order to the writer.
type Request struct {
	id       OpID
	ref      domain.Ref
	at       time.Time
	set, was map[string]any
}

func (r Request) ID() OpID              { return r.id }
func (r Request) Ref() domain.Ref       { return r.ref }
func (r Request) At() time.Time         { return r.at }
func (r Request) Patch() map[string]any { return maps.Clone(r.set) }

// Value is what the request wants a property to be.
func (r Request) Value(name string) (any, bool) {
	v, ok := r.set[name]
	return v, ok
}

// Conflicts names the properties that somebody else changed since the owner looked. One that has
// the wanted value by now is none, whoever set it.
func (r Request) Conflicts(now domain.Record, same func(a, b any) bool) (names []string) {
	for name, old := range r.was {
		if is, _ := now.Prop(name); !same(is, old) && !same(is, r.set[name]) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Receipt is the answer of the writer.
type Receipt struct {
	id    OpID
	epoch int64
	err   error
}

// Committed says that the write is saved, and visible from this epoch on.
func Committed(id OpID, epoch int64) Receipt { return Receipt{id: id, epoch: epoch} }

// Refused says that nothing was saved.
func Refused(id OpID, err error) Receipt { return Receipt{id: id, err: err} }

func (r Receipt) ID() OpID     { return r.id }
func (r Receipt) Epoch() int64 { return r.epoch }
func (r Receipt) Err() error   { return r.err }
