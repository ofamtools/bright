package app

import (
	"context"
	"slices"
	"sync"
	"time"

	"bright/internal/coordination"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
)

const pageCoordination pageID = "coordination"

const (
	coordinationTimeout = 20 * time.Second
	coordinationPause   = time.Second // between two reads, however fast records change
)

// coordinationFeed reads the boards in the background while the Coordination page is shown.
type coordinationFeed struct {
	mu     sync.Mutex
	busy   bool
	ready  *page.ShowBoards
	epoch  int64
	readAt time.Time
}

// begin reports whether a read should start now, and marks it as started.
func (f *coordinationFeed) begin(epoch int64, due bool, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy || !due && (epoch == f.epoch || now.Sub(f.readAt) < coordinationPause) {
		return false
	}
	f.busy, f.epoch, f.readAt = true, epoch, now
	return true
}

func (f *coordinationFeed) finish(boards []domain.WorkBoard, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy, f.ready = false, &page.ShowBoards{Boards: boards, Err: err}
}

// take returns what was read since the last time.
func (f *coordinationFeed) take() (page.ShowBoards, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ready == nil {
		return page.ShowBoards{}, false
	}
	out := *f.ready
	f.ready = nil
	return out, true
}

// feedCoordination runs before each frame of the Coordination page: it hands over what was read
// and starts the next read when that is due.
func (a *App) feedCoordination() {
	if !a.ui.onPage(pageCoordination) || a.store == nil {
		return
	}
	if boards, ok := a.boards.take(); ok {
		a.tell(pageCoordination, boards)
	}
	f, _ := a.factsOf(pageCoordination)
	repo, now := f.Extra["repo"], time.Now()
	if !a.boards.begin(a.store.Epoch(), a.hostedWakeDue(now) || repo == "", now) {
		return
	}
	a.tell(pageCoordination, page.ReadingBoards{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		a.boards.finish(a.readCoordination(ctx, repo))
		a.markDirty()
	}()
}

func (a *App) readCoordination(ctx context.Context, repoID string) ([]domain.WorkBoard, error) {
	recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen())
	if err != nil {
		return nil, err
	}
	boards := recs.Busy()
	if len(boards) == 0 {
		return nil, nil
	}
	i := max(0, slices.IndexFunc(boards, func(b domain.WorkBoard) bool { return b.RepoID == repoID }))
	if repo, ok := recs.Repo(boards[i].RepoID); ok {
		boards[i] = recs.Board(ctx, repo)
	}
	return boards, nil
}

func (a *App) openCoordination() dispatch.Result {
	a.switchPage(pageCoordination)
	return dispatch.Result{Message: "Page -> Coordination"}
}

// coordinationInNavigation is the setting that shows the page in the page picker and the pins.
func (a *App) coordinationInNavigation() bool {
	return a.settingBool(domain.CoordinationPageSetting, true)
}
