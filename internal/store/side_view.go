package store

import (
	"context"
	"errors"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// sideView is what the windows show that is in no Snapshot: rows of the side tables, and the
// past of the records that somebody looks at. Whoever publishes a Snapshot has it renewed first,
// and so does whoever wrote only to a side table. So a frame takes what is here and reads no table.
type sideView struct {
	reading sync.Mutex // one reading at a time, so that an older one never comes after a newer one

	mu     sync.Mutex // guards what follows; nobody holds it while the database is asked
	known  bool
	at     sideState
	checks []MessageCheck
	reads  map[string][]domain.SourceRead // by source, the newest first
	pasts  map[pastOf]past                // what a window asked
}

// pastOf is a question about the past of a record: its last changes, or, with an edge, whether it
// ever had a relation of that kind.
type pastOf struct {
	ref   domain.Ref
	limit int
	edge  string
}

func (of pastOf) read(ctx context.Context, s *Store, at int64) (past, error) {
	if of.edge != "" {
		linked, err := s.EverLinked(ctx, of.ref, of.edge)
		return past{at: at, linked: linked}, err
	}
	sets, err := s.RecordHistory(ctx, of.ref, of.limit)
	return past{at: at, sets: sets}, err
}

// writtenAt is the snapshot after the last write that can have changed the answer.
func (of pastOf) writtenAt(now *Snapshot) int64 {
	if of.edge != "" {
		return now.linkedAt(of.ref.Kind)
	}
	return max(now.writtenAt(of.ref), now.writtenAt(now.follow(of.ref)))
}

// past is the answer, with the snapshot that it is of.
type past struct {
	at     int64
	sets   []domain.ChangeSet
	linked bool
}

func (p past) has(at int64) bool           { return p.at >= at }
func (p past) changes() []domain.ChangeSet { return p.sets }
func (p past) everLinked() bool            { return p.linked }

// mostPasts is how many are kept: enough for the records that a page shows at once.
const mostPasts = 64

// renew reads again what may be another now. What can not be read stays as it was, and the next
// call tries again.
func (v *sideView) renew(ctx context.Context, s *Store, now *Snapshot) {
	v.reading.Lock()
	defer v.reading.Unlock()
	if at := s.sideNow(); !v.isOf(at) {
		checks, err1 := s.OpenChecks(ctx)
		reads, err2 := s.allSourceReads(ctx)
		if errors.Join(err1, err2) == nil {
			v.take(at, checks, reads)
		}
	}
	for _, of := range v.outdated(now) {
		p, err := of.read(ctx, s, of.writtenAt(now))
		v.replace(of, p, err)
	}
}

func (v *sideView) isOf(at sideState) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.known && v.at == at
}

func (v *sideView) take(at sideState, checks []MessageCheck, reads map[string][]domain.SourceRead) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.known, v.at, v.checks, v.reads = true, at, checks, reads
}

func (v *sideView) outdated(now *Snapshot) (out []pastOf) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !now.whole() {
		return nil
	}
	for of, had := range v.pasts {
		if !had.has(of.writtenAt(now)) {
			out = append(out, of)
		}
	}
	return out
}

// replace is for an answer that somebody asked for. After a mistake the next look reads the table.
func (v *sideView) replace(of pastOf, p past, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		delete(v.pasts, of)
		return
	}
	if _, wanted := v.pasts[of]; wanted {
		v.pasts[of] = p
	}
}

// keep has an answer renewed from now on.
func (v *sideView) keep(of pastOf, p past) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pasts == nil || len(v.pasts) >= mostPasts {
		v.pasts = map[pastOf]past{}
	}
	v.pasts[of] = p
}

func (v *sideView) past(of pastOf, at int64) (past, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	had, ok := v.pasts[of]
	return had, ok && had.has(at)
}

func (v *sideView) openChecks() ([]MessageCheck, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.checks), v.known
}

func (v *sideView) sourceReads(source string, limit int) ([]domain.SourceRead, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	list := v.reads[source]
	if limit >= 0 { // as LIMIT in SQL
		list = list[:min(limit, len(list))]
	}
	return slices.Clone(list), v.known
}

func (s *Store) knownChecks() ([]MessageCheck, bool) { return s.memory.openChecks() }
func (s *Store) knownReads(source string, limit int) ([]domain.SourceRead, bool) {
	return s.memory.sourceReads(source, limit)
}

// pastAt answers from the memory, or else from the table, and has the answer renewed from then on.
func (s *Store) pastAt(ctx context.Context, of pastOf, at int64) (past, error) {
	if p, known := s.memory.past(of, at); known {
		return p, nil
	}
	p, err := of.read(ctx, s, at)
	if err == nil {
		s.memory.keepPast(of, p)
	}
	return p, err
}

// renewSide goes before a snapshot is published, so that who sees the snapshot sees these too.
func (s *Store) renewSide(ctx context.Context, now *Snapshot) { s.memory.renewSide(ctx, s, now) }

// sideWritten is for a write to a side table that moves no epoch.
func (s *Store) sideWritten(ctx context.Context) {
	if now := s.memory.latest(); now != nil {
		s.renewSide(ctx, now)
	}
}
