package optimistic

import (
	"maps"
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

// Begin tracks a change of rec, which is the record as drawn, overlay included.
func (o *OptimisticOverlay) Begin(rec domain.Record, set map[string]any, baseEpoch int64, now time.Time) *PendingOp {
	o.next++
	wanted, was := make(map[string]any, len(set)), make(map[string]any, len(set))
	for name, value := range set {
		wanted[name] = plain(value)
		was[name], _ = rec.Prop(name)
	}
	op := &PendingOp{id: o.next, ref: rec.Ref(), set: wanted, was: was, at: now.UTC().Round(0), baseEpoch: baseEpoch}
	o.ops = append(o.ops, op)
	o.revision++
	return op
}

// Apply lays the open writes over a record of the snapshot, the oldest first.
func (o *OptimisticOverlay) Apply(rec domain.Record) domain.Record {
	for _, op := range o.ops {
		rec = op.Apply(rec)
	}
	return rec
}

// Refs are the records that Apply gives another form, each once.
func (o *OptimisticOverlay) Refs() (refs []domain.Ref) {
	for _, op := range o.ops {
		if op.drawn() && !slices.Contains(refs, op.Ref()) {
			refs = append(refs, op.Ref())
		}
	}
	return refs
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

// Retry sends a failed write again, against the record as it is saved now.
func (o *OptimisticOverlay) Retry(id OpID, now domain.Record, baseEpoch int64, at time.Time) (*PendingOp, bool) {
	op, ok := o.find(id)
	if !ok || op.drawn() {
		return nil, false
	}
	set := maps.Clone(op.sets())
	o.Dismiss(id)
	return o.Begin(o.Apply(now), set, baseEpoch, at), true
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
