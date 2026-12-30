package store

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// shownView is what the windows show: the newest saved snapshot with the open writes laid over it.
// It is a Snapshot like any other, so lists, counts and versions are right without anybody asking
// for the open writes. A new saved snapshot, and the end of the writes that it has by itself, are
// one step: nobody sees the one without the other.
type shownView struct {
	now atomic.Pointer[Snapshot] // nil until something is saved in memory

	mu    sync.Mutex // guards what follows, and that only one makes the next snapshot
	saved *Snapshot
	open  optimistic.OptimisticOverlay
	laid  []domain.Ref // the records that now shows in another form than they are saved
}

func (v *shownView) latest() *Snapshot { return v.now.Load() }

// take puts a new saved snapshot under the open writes.
func (v *shownView) take(saved *Snapshot) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open.CatchUp(saved.Epoch())
	v.showLocked(saved)
}

func (v *shownView) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.saved, v.laid = nil, nil
	v.now.Store(nil)
}

// begin shows a write that nobody has saved yet.
func (v *shownView) begin(rec domain.Record, set map[string]any, now time.Time) optimistic.Request {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.begunLocked(v.open.Begin(rec, set, v.epochLocked(), now))
}

// settle takes in the answer of the writer. A write that failed is not shown any more.
func (v *shownView) settle(r optimistic.Receipt) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open.Settle(r)
	upTo := r.Epoch()
	if v.saved != nil {
		upTo = v.saved.Epoch()
	}
	v.open.CatchUp(upTo)
	v.againLocked()
}

// retry shows a failed write again, against the record as it is saved now.
func (v *shownView) retry(id optimistic.OpID, saved domain.Record, now time.Time) (optimistic.Request, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	op, ok := v.open.Retry(id, saved, v.epochLocked(), now)
	if !ok {
		return optimistic.Request{}, false
	}
	return v.begunLocked(op), true
}

func (v *shownView) dismiss(id optimistic.OpID) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open.Dismiss(id)
}

func (v *shownView) drawn() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open.Drawn()
}

func (v *shownView) list() []optimistic.PendingOp {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.open.List()
}

func (v *shownView) begunLocked(op *optimistic.PendingOp) optimistic.Request {
	v.againLocked()
	return op.Request()
}

func (v *shownView) epochLocked() int64 {
	if v.saved == nil {
		return 0
	}
	return v.saved.Epoch()
}

// againLocked is for when the open writes are others, and nothing new is saved.
func (v *shownView) againLocked() {
	if v.saved != nil {
		v.showLocked(v.saved)
	}
}

// showLocked publishes the next snapshot. While nothing was ever open, it is the saved one itself.
func (v *shownView) showLocked(saved *Snapshot) {
	refs, last := v.open.Refs(), v.now.Load()
	if len(refs) == 0 && last == v.saved {
		v.saved = saved
		v.now.Store(saved)
		return
	}
	from := v.saved
	if last == nil {
		last, from = noSnapshot, noSnapshot
	}
	next := last.showing(from, saved, slices.Concat(v.laid, refs), v.open.Apply)
	v.saved, v.laid = saved, refs
	v.now.Store(next)
}

// showing is the snapshot after s, for windows: saved, with the open writes laid over it. from is
// the saved one that s was made of, and laid are the records that open writes change now or did
// in s. Its numbers go on from those of s.
func (s *Snapshot) showing(from, saved *Snapshot, laid []domain.Ref, apply func(domain.Record) domain.Record) *Snapshot {
	n, news := *saved, saved.since(from)
	n.base, n.number = saved, s.number+1
	n.lay(laid, apply)
	if news.Whole() {
		n.loaded, n.moved, n.versions, n.steps = n.number, n.number, map[string]int64{}, startSteps(n.number)
		return &n
	}
	n.loaded, n.moved, n.versions, n.steps = s.loaded, s.moved, s.versions, s.steps
	if s.base == nil { // the list goes on with the saved snapshots, so this one needs its own
		n.steps = s.steps.apart()
	}
	var records []domain.Ref
	seen := map[domain.Ref]bool{}
	for _, ref := range slices.Concat(news.Records(), laid) {
		old, had := s.byRef.get(ref)
		now, has := n.byRef.get(ref)
		if !seen[ref] && (had != has || had && !old.same(now)) {
			records = append(records, ref)
		}
		seen[ref] = true
	}
	n.note(records, news.Links())
	return &n
}

// lay gives the records the form that they will have. What is not there is not made up.
func (s *Snapshot) lay(refs []domain.Ref, apply func(domain.Record) domain.Record) {
	touched, rows := map[domain.Ref]touch{}, []storedRow(nil)
	for _, ref := range refs {
		row, ok := s.byRef.get(ref)
		if _, again := touched[ref]; !ok || again {
			continue
		}
		touched[ref] = wrote(ref)
		rows = append(rows, row.as(apply(row.record())))
	}
	s.takeRows(touched, rows)
}

// as is the row with another form of its record. One with another name has to be saved first.
func (r storedRow) as(rec domain.Record) storedRow {
	if rec.Ref() != r.ref() {
		return r
	}
	out := storedRow{row: r.row, changed: r.changed, rec: rec}
	if !rec.UpdatedAt.Equal(r.rec.UpdatedAt) {
		out.changed = rec.UpdatedAt.Format(time.RFC3339Nano)
	}
	return out
}
