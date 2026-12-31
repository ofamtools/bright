package store

import (
	"maps"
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
	laid  []domain.Ref      // the records that now shows in another form than they are saved
	links []domain.Relation // the relations that it shows or leaves out, unlike what is saved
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
	v.saved, v.laid, v.links = nil, nil, nil
	v.now.Store(nil)
}

// begin shows a write that nobody has saved yet.
func (v *shownView) begin(change optimistic.Change, now time.Time) optimistic.Request {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.begunLocked(v.open.Begin(change, v.epochLocked(), now))
}

// amend shows a later change in the place of one that still waits.
func (v *shownView) amend(id optimistic.OpID, later optimistic.Change, now time.Time) (optimistic.Request, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	op, ok := v.open.Amend(id, later, now)
	if !ok {
		return optimistic.Request{}, false
	}
	return v.begunLocked(op), true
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

// retry shows a failed write again, against the records as they are saved now.
func (v *shownView) retry(id optimistic.OpID, saved func(domain.Ref) (domain.Record, bool), now time.Time) (optimistic.Request, bool) {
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
	linked := false
	v.open.Links(func(optimistic.Link, time.Time) { linked = true })
	if len(refs) == 0 && !linked && last == v.saved {
		v.saved = saved
		v.now.Store(saved)
		return
	}
	from := v.saved
	if last == nil {
		last, from = noSnapshot, noSnapshot
	}
	next, links := last.showing(from, saved, slices.Concat(v.laid, refs), v.links, &v.open)
	v.saved, v.laid, v.links = saved, refs, links
	v.now.Store(next)
}

// openWrites are what showing lays over a saved snapshot.
type openWrites interface {
	Apply(domain.Record) domain.Record
	Made(domain.Ref) (domain.Record, bool)
	Links(func(optimistic.Link, time.Time))
}

// showing is the snapshot after s, for windows: saved, with the open writes laid over it. from is
// the saved one that s was made of, and laid and linked are the records and relations that open
// writes change now or did in s. Its numbers go on from those of s. links are the relations that
// are not as they are saved.
func (s *Snapshot) showing(from, saved *Snapshot, laid []domain.Ref, linked []domain.Relation, open openWrites) (next *Snapshot, links []domain.Relation) {
	n, news := *saved, saved.since(from)
	n.base, n.number = saved, s.number+1
	n.lay(laid, open)
	links = n.layLinks(open)
	if news.Whole() {
		n.loaded, n.moved, n.versions, n.steps = n.number, n.number, map[string]int64{}, startSteps(n.number)
		return &n, links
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
		if !seen[ref] && (had != has || had && !old.same(now) || s.cold.has(ref) != n.cold.has(ref)) {
			records = append(records, ref)
		}
		seen[ref] = true
	}
	n.note(records, slices.Concat(news.Links(), linked, links))
	return &n, links
}

// madeRow is the place in the table of the first record that is not saved yet: after all others,
// as it will be.
const madeRow = int64(1) << 62

// lay gives the records the form that they will have. One that is not there is made up only when
// an open write makes it.
func (s *Snapshot) lay(refs []domain.Ref, open openWrites) {
	touched, rows := map[domain.Ref]touch{}, []storedRow(nil)
	for _, ref := range refs {
		if _, again := touched[ref]; again {
			continue
		}
		row, ok := s.byRef.get(ref)
		if ok {
			row = row.as(open.Apply(row.record()))
		} else if rec, made := open.Made(ref); made {
			row, ok = newRow(madeRow+int64(len(rows)), rec), true
		}
		if ok {
			touched[ref], rows = wrote(ref), append(rows, row)
		}
	}
	s.takeRows(touched, rows)
}

// layLinks shows the relations that will be there, and says which are not as they are saved.
func (s *Snapshot) layLinks(open openWrites) []domain.Relation {
	touched, now := map[domain.Ref]touch{}, map[linkKey]storedLink{}
	open.Links(func(l optimistic.Link, at time.Time) {
		from, edge, to := l.Ends()
		if _, known := touched[from]; !known {
			touched[from] = linked(from)
			for _, link := range s.links.from(from) {
				now[link.key()] = link
			}
		}
		link := newLink(domain.Relation{From: from, Edge: edge, To: to, Meta: map[string]any{}, CreatedAt: at})
		_, there := now[link.key()]
		switch {
		case l.Gone():
			delete(now, link.key())
		case !there:
			now[link.key()] = link
		}
	})
	if len(touched) == 0 {
		return nil
	}
	next, changed := s.links.take(touched, slices.Collect(maps.Values(now)))
	s.links = next
	return changed
}

func newRow(row int64, rec domain.Record) storedRow {
	return storedRow{row: row, changed: rec.UpdatedAt.Format(time.RFC3339Nano), rec: rec}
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
