package app

import (
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

// The parts of App that need only a few of its fields. Each has just those, so that what it can change is
// seen at a glance; App itself is left with what has to join several of them.

// library answers what is saved: records, scopes, drafts, and names of things.
type library struct {
	store      *store.Store
	catalog    *catalog.Catalog
	reads      *pageReads
	ui         *uiState
	taskIndex  *taskIndex
	projectIdx *projectIndex
}

// shown is the window that the frames read from.
func (l *library) shown() *store.Window { return l.reads.shown() }

// searching finds records and lines, in the way that the owner chose.
type searching struct {
	store           *store.Store
	ui              *uiState
	lib             *library
	chosenMode      *filterChoice
	chosenStyle     *filterChoice
	found           *recordFinder
	newChangesVer   int64
	newChangesCount int
	newChangesReady bool
}

// mail knows what waits to be typed into a pane, and who wrote it.
type mail struct {
	store *store.Store
	ui    *uiState
	lib   *library
	queue *paneQueue
}

// actionGuide knows the actions: which there are, what one is called, and what a run of it would do.
type actionGuide struct {
	catalog    *catalog.Catalog
	dispatcher *dispatch.Dispatcher
	store      *store.Store
	ui         *uiState
	lib        *library
}

func (g *actionGuide) actionMode(id string) string {
	if g == nil || g.catalog == nil || id == "" {
		return ""
	}
	if sp, ok := g.catalog.Get(id); ok {
		return sp.Mode
	}
	return ""
}

// chrome draws what stands around the pages: bars, badges, the list at the side, and the frames of modals.
type chrome struct {
	screen *render.Screen
	ui     *uiState
	lib    *library
	guide  *actionGuide
	search *searching
	brand  *brandBadge
	keymap *keymap.Resolver
}

// overlays finds the page that is open over the page.
type overlays struct {
	hosted *pageHost
	ui     *uiState
	lib    *library
}

// share hands each owner its parts, once App has all of them.
func (a *App) share() {
	a.lib = &library{store: a.store, catalog: a.catalog, reads: a.reads, ui: a.ui, taskIndex: &a.taskIndex, projectIdx: &a.projectIdx}
	a.search = &searching{store: a.store, ui: a.ui, lib: a.lib, chosenMode: &a.chosenMode, chosenStyle: &a.chosenStyle, found: &a.found}
	a.mail = &mail{store: a.store, ui: a.ui, lib: a.lib, queue: a.queue}
	a.guide = &actionGuide{catalog: a.catalog, dispatcher: a.dispatcher, store: a.store, ui: a.ui, lib: a.lib}
	a.chrome = &chrome{screen: a.screen, ui: a.ui, lib: a.lib, guide: a.guide, search: a.search, brand: &a.brand, keymap: a.keymap}
	a.over = &overlays{hosted: a.hosted, ui: a.ui, lib: a.lib}
}
