package app

import (
	"context"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	pageCoordination pageID = "coordination"
	pageWorktrees    pageID = "worktrees"
	pageRepos        pageID = "repos"
)

const coordinationTimeout = 20 * time.Second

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
	if !a.boards.begin(a.store.Epoch(), a.over.hostedWakeDue(now) || repo == "", now) {
		return
	}
	a.tell(pageCoordination, page.ReadingBoards{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		boards, err := a.guide.readCoordination(ctx, repo)
		a.boards.finish(page.ShowBoards{Boards: boards, Err: err})
		a.markDirty()
	}()
}

func (g *actionGuide) readCoordination(ctx context.Context, repoID string) ([]domain.WorkBoard, error) {
	recs, err := coordination.Load(ctx, g.store, g.dispatcher.PaneOpen())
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

// feedCheckouts does the same for the Worktrees page and the Repos page, which show one read. It
// asks git about every worktree, so it reads again only when that is due, not at every change.
func (a *App) feedCheckouts() {
	if !a.ui.onPage(pageWorktrees) && !a.ui.onPage(pageRepos) || a.store == nil {
		return
	}
	if repos, ok := a.checkouts.take(); ok {
		a.tell(pageWorktrees, repos)
		a.tell(pageRepos, repos)
	}
	f, _ := a.hostedFacts()
	now := time.Now()
	if !a.checkouts.begin(0, a.over.hostedWakeDue(now) || f.Extra["loaded"] == "", now) {
		return
	}
	a.tellShown(page.ReadingBoards{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		var out page.ShowRepos
		if recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen()); err != nil {
			out.Err = err
		} else {
			out.Repos = recs.Checkouts(ctx)
		}
		a.checkouts.finish(out)
		a.markDirty()
	}()
}

// coordinationInNavigation is the setting that shows the page in the page picker and the pins.
func (u *uiState) coordinationInNavigation() bool {
	return u.settingBool(domain.CoordinationPageSetting, true)
}
