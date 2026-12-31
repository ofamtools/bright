// Package optimistic shows a write before the store has saved it. It knows neither the database
// nor the screen: the facade of internal/store owns the one OptimisticOverlay and lays it over
// each Snapshot, so nobody who reads has to think of it.
package optimistic

import (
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
	change    Change
	at        time.Time // when the owner acted; the store saves this as updatedAt
	baseEpoch int64     // the snapshot that the owner looked at
	newEpoch  int64     // where the write landed, once it is confirmed
	phase     Phase
	err       error
}

func (op PendingOp) ID() OpID           { return op.id }
func (op PendingOp) Change() Change     { return op.change }
func (op PendingOp) Ref() domain.Ref    { return op.change.Ref() }
func (op PendingOp) At() time.Time      { return op.at }
func (op PendingOp) BaseEpoch() int64   { return op.baseEpoch }
func (op PendingOp) Phase() Phase       { return op.phase }
func (op PendingOp) Err() error         { return op.err }
func (op PendingOp) Names() []string    { return op.change.Names() }
func (op PendingOp) drawn() bool        { return op.phase != Failed }
func (op PendingOp) about(id OpID) bool { return op.id == id }

// Open is true while nobody knows whether it can be saved.
func (op PendingOp) Open() bool { return op.phase == Dispatched || op.phase == OptimisticRendered }

// Request is the copy that crosses to the goroutine of the writer.
func (op PendingOp) Request() Request { return Request{id: op.id, at: op.at, change: op.change} }

// Apply returns rec as it will be. It never writes to rec, which is shared.
func (op PendingOp) Apply(rec domain.Record) domain.Record {
	if !op.drawn() {
		return rec
	}
	return op.change.apply(rec, op.at)
}

// made is the record that the op makes, as long as it is drawn.
func (op PendingOp) made(ref domain.Ref) (domain.Record, bool) {
	if !op.drawn() {
		return domain.Record{}, false
	}
	return op.change.newRecord(ref, op.at)
}

// amend puts a later change of the same properties in its place, before anybody saved it.
func (op *PendingOp) amend(later Change, at time.Time) {
	op.change, op.at, op.phase = op.change.newer(later), at, Dispatched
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
	id     OpID
	at     time.Time
	change Change
}

func (r Request) ID() OpID        { return r.id }
func (r Request) Ref() domain.Ref { return r.change.Ref() }
func (r Request) At() time.Time   { return r.at }
func (r Request) Change() Change  { return r.change }

// Alone is true for a change of one record, which can be saved together with others.
func (r Request) Alone() bool { return r.change.alone() }

// Value is what the request wants a property to be.
func (r Request) Value(ref domain.Ref, name string) (any, bool) { return r.change.value(ref, name) }

// Makes is true when the request makes this record.
func (r Request) Makes(ref domain.Ref) bool {
	_, ok := r.change.newRecord(ref, r.at)
	return ok
}

// Links is true when the request makes this relation.
func (r Request) Links(from domain.Ref, edge string, to domain.Ref) bool {
	return r.change.comes(from, edge, to)
}

// Instead is true when a later change leaves nothing of this one.
func (r Request) Instead(later Change) bool { return later.instead(r.change) }

// After is the same request once an earlier write of the owner is saved: he looked at that one, and
// so what it changed is no conflict.
func (r Request) After(earlier Change, now func(domain.Ref) (domain.Record, bool)) Request {
	return Request{id: r.id, at: r.at, change: r.change.after(earlier, now)}
}

// Conflicts names the properties of now that somebody else changed since the owner looked. One
// that has the wanted value by now is none, whoever set it.
func (r Request) Conflicts(now domain.Record, same func(a, b any) bool) []string {
	return r.change.conflicts(now, same)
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
