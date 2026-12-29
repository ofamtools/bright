package app

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

const fsGraphTTL = 2 * time.Second

type graphEntry struct {
	graph page.Graph
	at    time.Time
}

func (e graphEntry) value() page.Graph          { return e.graph }
func (e graphEntry) freshFS(now time.Time) bool { return now.Sub(e.at) < fsGraphTTL }

// pageReads caches store reads keyed by store.Epoch() (and live pane signature for graphs).
type pageReads struct {
	store       *store.Store
	epoch       int64
	panesSig    string
	records     map[domain.Ref]domain.Record
	lists       map[latestQuery][]domain.Record
	graphs      map[graphQuery]graphEntry
	paneLatest  map[string]time.Time
	childPanes  map[string][]domain.Record
	childVer    int64
	markedReady bool
	markedTotal int
}

type latestQuery struct {
	kind  string
	limit int
}

type graphQuery struct {
	ref   domain.Ref
	depth int
}

func newPageReads(st *store.Store) *pageReads { return &pageReads{store: st, epoch: -1} }
func (r *pageReads) forget() {
	r.epoch = -1
	r.panesSig = ""
	r.graphs = nil
	r.paneLatest = nil
	r.childPanes = nil
	r.markedReady = false
	r.markedTotal = 0
}
func (r *pageReads) syncPanes(sig string) {
	if r.panesSig != sig {
		r.panesSig, r.graphs = sig, nil
	}
}

func (r *pageReads) fresh() bool {
	if r.store == nil {
		return false
	}
	if ep := r.store.Epoch(); ep != r.epoch {
		r.epoch = ep
		r.records = map[domain.Ref]domain.Record{}
		r.lists = map[latestQuery][]domain.Record{}
		r.graphs = map[graphQuery]graphEntry{}
		r.paneLatest, r.childPanes = nil, nil
		r.markedReady, r.markedTotal = false, 0
	}
	return true
}

func (r *pageReads) markedCount() int {
	if !r.fresh() {
		return 0
	}
	if r.markedReady {
		return r.markedTotal
	}
	recs, err := r.store.List(context.Background(), domain.Query{
		Filters: map[string]string{"marked": "true"},
	})
	if err == nil {
		r.markedTotal = len(recs)
	}
	r.markedReady = true
	return r.markedTotal
}

func (r *pageReads) graph(ref domain.Ref, depth int) (page.Graph, bool) {
	if !r.fresh() || r.graphs == nil {
		return page.Graph{}, false
	}
	e, ok := r.graphs[graphQuery{ref: ref, depth: depth}]
	if !ok || ((ref.Kind == "file" || ref.Kind == "dir") && !e.freshFS(time.Now())) {
		return page.Graph{}, false
	}
	return e.value(), true
}

func (r *pageReads) setGraph(ref domain.Ref, depth int, g page.Graph) {
	if !r.fresh() {
		return
	}
	if r.graphs == nil {
		r.graphs = map[graphQuery]graphEntry{}
	}
	r.graphs[graphQuery{ref: ref, depth: depth}] = graphEntry{graph: g, at: time.Now()}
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

func (r *pageReads) childPanesBy(parentID string, ver int64, build func() map[string][]domain.Record) []domain.Record {
	if r.fresh() && r.childPanes != nil && r.childVer == ver {
		return r.childPanes[parentID]
	}
	m := build()
	if r.fresh() {
		r.childPanes, r.childVer = m, ver
	}
	return m[parentID]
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
