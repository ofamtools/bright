package app

import (
	"context"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// pageReads keeps what pages read from the store for one frame, since a page asks for the
// same records several times. A change made by this process ends it sooner.
type pageReads struct {
	store      *store.Store
	epoch      int64
	records    map[domain.Ref]domain.Record
	lists      map[latestQuery][]domain.Record
	paneLatest map[string]time.Time
}

type latestQuery struct {
	kind  string
	limit int
}

func newPageReads(st *store.Store) *pageReads { return &pageReads{store: st, epoch: -1} }

// forget makes the next read go to the store, which another process may have written to.
func (r *pageReads) forget() { r.epoch = -1; r.paneLatest = nil }

// fresh drops everything read before the last change. It is false without a store.
func (r *pageReads) fresh() bool {
	if r.store == nil {
		return false
	}
	if ep := r.store.Epoch(); ep != r.epoch {
		r.epoch = ep
		r.records, r.lists = map[domain.Ref]domain.Record{}, map[latestQuery][]domain.Record{}
		r.paneLatest = nil
	}
	return true
}

func (r *pageReads) paneLatestTurn(paneID string) (time.Time, bool) {
	if !r.fresh() || r.paneLatest == nil {
		return time.Time{}, false
	}
	return r.paneLatest[paneID], true
}

func (r *pageReads) setPaneLatest(m map[string]time.Time) {
	if r.fresh() {
		r.paneLatest = m
	}
}

func (r *pageReads) record(ref domain.Ref) (domain.Record, bool) {
	if !r.fresh() {
		return domain.Record{}, false
	}
	if rec, ok := r.records[ref]; ok {
		return rec, true
	}
	rec, err := r.store.Get(context.Background(), ref)
	if err != nil {
		return domain.Record{}, false
	}
	r.records[ref] = rec
	return rec, true
}

func (r *pageReads) latest(kind string, limit int) []domain.Record {
	if !r.fresh() {
		return nil
	}
	q := latestQuery{kind, limit}
	if recs, ok := r.lists[q]; ok {
		return recs
	}
	recs, err := r.store.List(context.Background(), domain.Query{Kind: kind, Limit: limit})
	if err != nil {
		return nil
	}
	r.lists[q] = recs
	return recs
}
