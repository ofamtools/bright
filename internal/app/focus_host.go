package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/app/uiasync"
	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-edit/textedit"
)

func (d pageSnapshot) ProjectionPalette() render.Palette { return d.ui.currentPalette() }

func (d pageSnapshot) BackgroundEnabled() bool { return d.app.backgroundEnabled() }
func (a *App) backgroundEnabled() bool         { return a.projecting }

// BackgroundProjection takes the page inputs on the UI thread. Only the completed
// value crosses back, through the page's mailbox, before inBackground wakes Run.
// Without an event loop the caller projects inline with the same page code.
func (d pageSnapshot) BackgroundProjection(project func(page.Snapshot)) bool {
	return d.app.projectInBackground(d.now, project)
}

func (a *App) projectInBackground(now time.Time, project func(page.Snapshot)) bool {
	if !a.projecting {
		return false
	}
	worker := a.projectionHost(now)
	a.inBackground(func(context.Context) { project(worker.snapshot()) })
	return true
}

// ProjectionRevision covers what can change independently of noun versions.
func (d pageSnapshot) ProjectionRevision() string { return d.app.projectionRevision() }

func (a *App) projectionRevision() string {
	if !a.projecting {
		return ""
	}
	return fmt.Sprint(a.revealed.projectionRef(a.ui.onPage), " ",
		a.chosenMode.keep(), a.chosenStyle.keep(), " ", a.livePanesSig())
}

func (r *revealState) projectionRef(front func(pageID) bool) domain.Ref {
	if r == nil || r.arrived && !front(r.page) {
		return domain.Ref{}
	}
	return r.rec.Ref()
}

func (r *revealState) forProjection() *revealState {
	if r == nil {
		return nil
	}
	out := *r
	return &out
}

// projectionHost uses the usual pageSnapshot adapters with a private set of
// caches. Keep the displayed lists, including search, project and turn text,
// alongside the exact store publication they came from. The mux serves its
// concurrency-safe pane cache; livePanesSig invalidates results on pane changes.
func (a *App) projectionHost(now time.Time) *App {
	w, h, full := a.mainSize()
	window := a.reads.shown().Projection()
	worker := &App{
		runs: a.runs.forProjection(), store: a.store, mux: a.mux, projectionSize: &[3]int{w, h, full},
		reads: a.reads.forProjection(window), ui: a.ui.forProjection(window),
		async: uiasync.New(), dots: NewDotStrip(), decisions: &decisionNews{},
		queue: a.queue.forProjection(), terms: a.terms.forProjection(),
		taskIndex:  a.taskIndex.forProjection(window.Latest()),
		chosenMode: a.chosenMode, chosenStyle: a.chosenStyle,
		revealed: a.revealed.forProjection(), turnTexts: a.turnTexts.forProjection(),
		virtualFS: maps.Clone(a.virtualFS),
	}
	worker.projectIdx = a.projectIdx.forProjection(worker.ui.loaded, &worker.taskIndex)
	worker.ui.lists().followProject(&worker.projectIdx)
	worker.frame.begin(now)
	worker.share()
	return worker
}

func (r *pageReads) forProjection(window *store.Window) *pageReads {
	return &pageReads{store: r.store, window: window}
}

func (u *uiState) forProjection(window *store.Window) *uiState {
	return &uiState{
		page: u.page, cache: u.cache.forProjection(window),
		searchBuf: textedit.New(u.pageSearch()), activeTagFilter: u.activeTagFilter,
		activeProjectFilter: u.activeProjectFilter, activeTermPaneID: u.activeTermPaneID,
		majorMode: u.majorMode, muxLayout: u.muxLayout,
	}
}

// Listed slices and the project and tracking maps are replaced on refresh.
// The live record map and list cache, in contrast, are mutated in place.
// Use the snapshot index for records and give the worker its own list cache.
func (c *dataCache) forProjection(window *store.Window) dataCache {
	out := dataCache{
		stored: window, lists: newWindowLists(), from: c.from, listed: maps.Clone(c.listed),
		viewed: c.viewed, reworded: c.reworded, epoch: c.epoch,
		dotRels: c.dotRels, dotLoadErr: c.dotLoadErr, schemas: c.schemas,
		counts: c.counts, projectSet: c.projectSet, tracks: c.tracks,
		palette: c.palette,
	}
	for _, key := range windowKeys {
		out.load(key, string(key), func() []domain.Record { return c.list(key) })
	}
	for kind := range c.lazyKinds { // the worker reads any other that it needs itself
		if got, ok := c.lists.Get(cache.CacheKey(kind), nil); ok {
			out.keepOnDemand(kind)
			out.load(cache.CacheKey(kind), kind, func() []domain.Record { return got.Records })
		}
	}
	return out
}

func (x *taskIndex) forProjection(s *store.Snapshot) taskIndex {
	return taskIndex{loads: x.loads, source: s, links: map[domain.Ref][]string{}}
}

func (x *projectIndex) forProjection(record func(domain.Ref) (domain.Record, bool), tasks *taskIndex) projectIndex {
	return projectIndex{
		version: x.version, projects: x.projects, inProject: x.inProject,
		taskLinks: tasks, lookupBy: record,
		resolved: map[projectResolveKey]domain.ResolvedProject{}, marks: map[projectMarkKey]page.ProjectMark{},
	}
}

func (x *projectIndex) record(ref domain.Ref) (domain.Record, bool) {
	if x.lookupBy != nil {
		return x.lookupBy(ref)
	}
	return domain.Record{}, false
}

func (q *paneQueue) forProjection() *paneQueue {
	return &paneQueue{loaded: q.loaded, epoch: q.epoch, open: q.open}
}

func (s *termViewportState) forProjection() *termViewportState {
	return &termViewportState{scrolls: maps.Clone(s.scrolls), scrollMax: maps.Clone(s.scrollMax)}
}

func (t *turnTexts) forProjection() *turnTexts {
	t.mu.Lock()
	defer t.mu.Unlock()
	return &turnTexts{
		texts:        maps.Clone(t.texts),
		opened:       maps.Clone(t.opened),
		all:          t.all,
		allHarnesses: t.allHarnesses,
		limit:        t.limit,
		plainLimit:   t.plainLimit,
	}
}

// ProjectedDots puts the cursor back on the strip the owner is manipulating.
// Every other row keeps the worker's result.
func (d pageSnapshot) ProjectedDots(rec domain.Record, dots []domain.DotSpec, opts render.DotRenderOptions) ([]domain.DotSpec, render.DotRenderOptions) {
	if d.app.ownsDotFocus(rec.Ref()) {
		return d.Dots(rec)
	}
	return dots, opts
}

func (a *App) ownsDotFocus(ref domain.Ref) bool { return a.dots.Owner() == ref }

// DotNouns returns the dependency union of all strips made by this projection.
// A custom view or unresolved mention can depend on any noun (nil).
func (d pageSnapshot) DotNouns() []string { return d.app.projectedDotNouns() }

func (a *App) projectedDotNouns() []string { return a.dotCache.dependencies() }

func (c *dotViewCache) dependencies() []string {
	kinds := map[string]bool{}
	for _, row := range c.byRef {
		if !row.addDependencies(kinds) {
			return nil
		}
	}
	return slices.AppendSeq([]string{}, maps.Keys(kinds))
}

func (k keptDots) addDependencies(kinds map[string]bool) bool {
	for _, kind := range k.nouns {
		kinds[kind] = true
	}
	return len(k.nouns) > 0
}
