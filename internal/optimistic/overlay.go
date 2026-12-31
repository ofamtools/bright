package optimistic

import (
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// OptimisticOverlay has the open writes. It has no lock: whoever owns it guards it.
type OptimisticOverlay struct {
	next     OpID
	revision int64        // moves whenever Apply may give something else
	ops      []*PendingOp // in the order in which the owner acted
}

// Revision is part of every version of what is shown, beside the epoch.
func (o *OptimisticOverlay) Revision() int64 { return o.revision }

// Begin tracks a change of records as drawn, overlay included. A write that failed and that this one
// replaces is not worth asking about any more.
func (o *OptimisticOverlay) Begin(change Change, baseEpoch int64, now time.Time) *PendingOp {
	o.ops = slices.DeleteFunc(o.ops, func(op *PendingOp) bool { return !op.drawn() && change.instead(op.Change()) })
	o.next++
	op := &PendingOp{id: o.next, change: change, at: moment(now), baseEpoch: baseEpoch}
	o.ops = append(o.ops, op)
	o.revision++
	return op
}

// Amend puts a later change in the place of one that still waits.
func (o *OptimisticOverlay) Amend(id OpID, later Change, now time.Time) (*PendingOp, bool) {
	op, ok := o.find(id)
	if !ok || !op.Open() || !later.instead(op.Change()) {
		return nil, false
	}
	op.amend(later, moment(now))
	o.revision++
	return op, true
}

func moment(now time.Time) time.Time { return now.UTC().Round(0) }

// Apply lays the open writes over a record of the snapshot, the oldest first.
func (o *OptimisticOverlay) Apply(rec domain.Record) domain.Record {
	for _, op := range o.ops {
		rec = op.Apply(rec)
	}
	return rec
}

// Made is a record that an open write makes, for as long as the snapshot does not have it.
func (o *OptimisticOverlay) Made(ref domain.Ref) (domain.Record, bool) {
	for _, op := range o.ops {
		if rec, ok := op.made(ref); ok {
			return o.Apply(rec), true
		}
	}
	return domain.Record{}, false
}

// Refs are the records that Apply gives another form and those that Made has, each once.
func (o *OptimisticOverlay) Refs() (refs []domain.Ref) {
	for _, op := range o.ops {
		if !op.drawn() {
			continue
		}
		for _, ref := range op.Change().Refs() {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// Links has yield called with each relation that comes or goes, and when, the oldest first.
func (o *OptimisticOverlay) Links(yield func(Link, time.Time)) {
	for _, op := range o.ops {
		if op.drawn() {
			for _, l := range op.Change().Links() {
				yield(l, op.At())
			}
		}
	}
}

// Drawn is called after a frame.
func (o *OptimisticOverlay) Drawn() {
	for _, op := range o.ops {
		op.draw()
	}
}

// Settle takes in an answer. A confirmed write stays until CatchUp; a refused one is not drawn any
// more, and is given back.
func (o *OptimisticOverlay) Settle(r Receipt) (failed *PendingOp) {
	op, ok := o.find(r.ID())
	if !ok {
		return nil
	}
	if r.Err() == nil {
		op.confirm(r.Epoch())
		return nil
	}
	op.Rollback(r.Err())
	o.revision++
	return op
}

// CatchUp lets go of what the snapshot shows by itself. It goes in the same step that swaps the
// snapshot in, before anything is drawn from it.
func (o *OptimisticOverlay) CatchUp(snapshotEpoch int64) {
	n := len(o.ops)
	o.ops = slices.DeleteFunc(o.ops, func(op *PendingOp) bool { return op.shownBy(snapshotEpoch) })
	if len(o.ops) != n {
		o.revision++
	}
}

// Retry sends a failed write again, against the records as they are saved now.
func (o *OptimisticOverlay) Retry(id OpID, saved func(domain.Ref) (domain.Record, bool), baseEpoch int64, at time.Time) (*PendingOp, bool) {
	op, ok := o.find(id)
	if !ok || op.drawn() {
		return nil, false
	}
	change := op.Change()
	o.Dismiss(id)
	return o.Begin(change.again(func(ref domain.Ref) (domain.Record, bool) {
		rec, ok := saved(ref)
		return o.Apply(rec), ok
	}), baseEpoch, at), true
}

// Dismiss forgets a failed write. An open one stays.
func (o *OptimisticOverlay) Dismiss(id OpID) {
	o.ops = slices.DeleteFunc(o.ops, func(op *PendingOp) bool { return op.about(id) && !op.drawn() })
}

// List has all open and failed writes, the oldest first. They are copies.
func (o *OptimisticOverlay) List() []PendingOp {
	out := make([]PendingOp, len(o.ops))
	for i, op := range o.ops {
		out[i] = *op
	}
	return out
}

func (o *OptimisticOverlay) find(id OpID) (*PendingOp, bool) {
	i := slices.IndexFunc(o.ops, func(op *PendingOp) bool { return op.about(id) })
	if i < 0 {
		return nil, false
	}
	return o.ops[i], true
}
