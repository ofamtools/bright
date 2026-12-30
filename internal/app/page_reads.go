package app

import (
	"context"
	"errors"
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

// pageReads is where a frame reads what the lists of the window do not have. The window answers
// from memory; what it found, and what is not there, is kept until something is written (graphs
// also until the live panes change). What takes all turns or panes to work out has the version of
// those as its key, so that no other write has it made again.
type pageReads struct {
	store      *store.Store
	window     *store.Window
	from       *store.Snapshot // the one that the answers are of
	panesSig   string
	records    map[domain.Ref]foundRecord
	lists      map[latestQuery][]domain.Record
	graphs     map[graphQuery]graphEntry
	paneLatest map[string]time.Time
	latestVer  int64
	paneUnread map[string]int
	unreadVer  int64
	childPanes map[string][]domain.Record
	childVer   int64
}

// foundRecord is the answer to one question for a record. That it is not there is an answer too.
type foundRecord struct {
	rec   domain.Record
	there bool
}

func (f foundRecord) answer() (domain.Record, bool) { return f.rec, f.there }

type latestQuery struct {
	kind  string
	limit int
}

type graphQuery struct {
	ref   domain.Ref
	depth int
}

func newPageReads(st *store.Store) *pageReads {
	r := &pageReads{store: st}
	if st != nil {
		r.window = st.NewWindow()
	}
	return r
}

func (r *pageReads) shown() *store.Window { return r.window }

func (r *pageReads) forget() {
	r.from = nil
	r.panesSig = ""
	r.graphs = nil
	r.paneLatest = nil
	r.paneUnread = nil
	r.childPanes = nil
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
	_ = r.window.Open(context.Background())
	if now := r.window.Latest(); now != r.from {
		r.from = now
		r.records = map[domain.Ref]foundRecord{}
		r.lists = map[latestQuery][]domain.Record{}
		r.graphs = map[graphQuery]graphEntry{}
	}
	return true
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

func (r *pageReads) paneLatestTurn(paneID string, ver int64) (time.Time, bool) {
	if r.store == nil || r.paneLatest == nil || r.latestVer != ver {
		return time.Time{}, false
	}
	return r.paneLatest[paneID], true
}

func (r *pageReads) setPaneLatest(m map[string]time.Time, ver int64) {
	if r.store != nil {
		r.paneLatest, r.latestVer = m, ver
	}
}

func (r *pageReads) paneUnreadBy(paneID string, ver int64, build func() map[string]int) int {
	if r.store != nil && r.paneUnread != nil && r.unreadVer == ver {
		return r.paneUnread[paneID]
	}
	m := build()
	if r.store != nil {
		r.paneUnread, r.unreadVer = m, ver
	}
	return m[paneID]
}

func (r *pageReads) childPanesBy(parentID string, ver int64, build func() map[string][]domain.Record) []domain.Record {
	if r.store != nil && r.childPanes != nil && r.childVer == ver {
		return r.childPanes[parentID]
	}
	m := build()
	if r.store != nil {
		r.childPanes, r.childVer = m, ver
	}
	return m[parentID]
}

func (r *pageReads) record(ref domain.Ref) (domain.Record, bool) {
	if !r.fresh() {
		return domain.Record{}, false
	}
	if got, ok := r.records[ref]; ok {
		return got.answer()
	}
	rec, err := r.window.Get(context.Background(), ref)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return domain.Record{}, false // it could not be read: the next one may be luckier
	}
	r.records[ref] = foundRecord{rec: rec, there: err == nil}
	return r.records[ref].answer()
}

// query lists records like Store.List. Who asks in every frame keeps the answer itself.
func (r *pageReads) query(q domain.Query) ([]domain.Record, error) {
	if r.window == nil {
		return nil, nil
	}
	return r.window.Query(context.Background(), q)
}

// links are the relations of one record, the newest first.
func (r *pageReads) links(ref domain.Ref) []domain.Relation {
	if r.window == nil {
		return nil
	}
	return r.window.Links(ref)
}

func (r *pageReads) latest(kind string, limit int) []domain.Record {
	if !r.fresh() {
		return nil
	}
	q := latestQuery{kind, limit}
	if recs, ok := r.lists[q]; ok {
		return recs
	}
	recs, err := r.query(domain.Query{Kind: kind, Limit: limit})
	if err != nil {
		return nil
	}
	r.lists[q] = recs
	return recs
}
