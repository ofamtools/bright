package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/filelist"
)

const (
	pageDirty pageID = "dirty"

	dirtyShownEvery = 10 * time.Second // while a page shows the files
	dirtyCountEvery = time.Minute      // for the number beside Work alone
)

// dirtyHost keeps what git said last about dirty files. One read serves the
// Dirty page, the pages of records and the number beside Work.
type dirtyHost struct {
	read backgroundRead[page.ShowDirty]
	diff backgroundRead[page.ShowDiff]

	mu      sync.Mutex
	next    time.Time
	last    page.ShowDirty
	stamp   int64  // of last
	told    int64  // the stamp that the Dirty page has
	diffFor string // the file and the stamp of the last diff
}

// start reports whether to read now. A page that shows the files wants them sooner.
func (h *dirtyHost) start(now time.Time, shown, again bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if soon := now.Add(dirtyShownEvery); shown && h.next.After(soon) {
		h.next = soon
		again = true // it was read for the number only, so it can be a minute old
	}
	if !again && now.Before(h.next) || !h.read.begin(0, true, now) {
		return false
	}
	h.next = now.Add(dirtyCountEvery)
	if shown {
		h.next = now.Add(dirtyShownEvery)
	}
	return true
}

func (h *dirtyHost) finish(read page.ShowDirty) {
	h.read.finish(read)
	h.mu.Lock()
	defer h.mu.Unlock()
	if read.Err != nil {
		read.Board = h.last.Board // keep showing what is known
	}
	h.last = read
	h.stamp++
}

// news is the last read, if the Dirty page does not have it yet.
func (h *dirtyHost) news() (page.ShowDirty, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.told == h.stamp {
		return page.ShowDirty{}, false
	}
	h.told = h.stamp
	return h.last, true
}

func (h *dirtyHost) board() (domain.DirtyBoard, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last.Board, h.stamp
}

// startDiff reports whether to read the diff of a file: when it is another one, or when the
// files were read again.
func (h *dirtyHost) startDiff(source, file string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	want := source + "\x00" + file + "\x00" + time.Duration(h.stamp).String()
	if want == h.diffFor || !h.diff.begin(0, true, now) {
		return false
	}
	h.diffFor = want
	return true
}

func (h *dirtyHost) finishDiff(read page.ShowDiff)    { h.diff.finish(read) }
func (h *dirtyHost) takeDiff() (page.ShowDiff, bool)  { return h.diff.take() }
func (a *App) dirtyBoard() (domain.DirtyBoard, int64) { return a.dirty.board() }
func (d pageSnapshot) Dirty(r domain.Ref) page.Dirty  { return d.app.dirtyOf(r) }

// dirtyOf is what a page about a record shows of it.
func (a *App) dirtyOf(ref domain.Ref) page.Dirty {
	if !a.ui.settingBool(domain.DirtyOnRecordsSetting, true) {
		return page.Dirty{}
	}
	board, stamp := a.dirtyBoard()
	trees, _ := board.Of(ref)
	return page.Dirty{Trees: trees, Stamp: stamp}
}

// dirtyCount is the number beside Work: only what nobody is working on.
func (a *App) dirtyCount() int {
	if !a.ui.settingBool(domain.DirtyPageSetting, true) {
		return 0
	}
	board, _ := a.dirtyBoard()
	return board.Counts().Nobody
}

// dirtyShown reports whether the page on the screen shows dirty files.
func (a *App) dirtyShown() bool {
	if a.ui.onPage(pageDirty) {
		return true
	}
	if !a.ui.onPage(pageShow) || !a.ui.settingBool(domain.DirtyOnRecordsSetting, true) {
		return false
	}
	_, has := domain.DirtyBoard{}.Of(a.showRef())
	return has
}

// readDirty asks git again when that is due. It never runs in the drawing of a frame.
func (a *App) readDirty(now time.Time) {
	shown := a.dirtyShown()
	if a.store == nil || !shown && (!a.ui.sideTabsOn() || !a.ui.settingBool(domain.DirtyPageSetting, true)) || a.ui.countRecords("worktree") == 0 && !a.ui.onPage(pageDirty) {
		return
	}
	again := a.ui.onPage(pageDirty) && a.over.hostedWakeDue(now)
	if !a.dirty.start(now, shown, again) {
		return
	}
	a.tell(pageDirty, page.ReadingBoards{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		var out page.ShowDirty
		if recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen()); err != nil {
			out.Err = err
		} else {
			out.Board, out.Err = recs.Dirty(ctx, a.dispatcher.Whereabouts())
		}
		a.dirty.finish(out)
		a.markDirty()
	}()
}

// feedDirty runs before each frame of the Dirty page: it hands over what was read, and reads
// the diff of the file that is chosen there.
func (a *App) feedDirty(now time.Time) {
	if !a.ui.onPage(pageDirty) || a.store == nil {
		return
	}
	if read, ok := a.dirty.news(); ok {
		a.tell(pageDirty, read)
	}
	if diff, ok := a.dirty.takeDiff(); ok {
		a.tell(pageDirty, diff)
	}
	a.readDirty(now)
	f, _ := a.factsOf(pageDirty)
	from, err := domain.ParseFileSource(f.Extra["fileSource"])
	if err != nil || f.Extra["loaded"] == "" || !a.dirty.startDiff(from.Name(), f.Extra["file"], now) {
		return
	}
	wt, _ := a.recordFor(domain.Ref{Kind: "worktree", ID: from.ID})
	repo, _ := a.recordFor(domain.Ref{Kind: "repo", ID: wt.StringProp("repoId")})
	from = coordination.SourceOf(wt)
	file := f.Extra["file"]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		out := page.ShowDiff{Worktree: from.ID}
		if file != "" {
			out.Diff, out.Err = gittrack.DiffFile(ctx, from, file)
			out.Diff.Path = file
		}
		if !wt.BoolProp("mainCheckout") {
			out.Commits, _ = gittrack.ListUnmerged(ctx, from.Dir, repo.StringProp("defaultBranch"))
		}
		a.dirty.finishDiff(out)
		a.markDirty()
	}()
}

// dirtyAction opens the page: all worktrees, one of them, or the diff of a file in it.
func (a *App) dirtyAction(actionID string, args map[string]any) (dispatch.Result, error) {
	want := page.OpenFile{Path: domain.FormatValue(args["file"])}
	if id := domain.FormatValue(args["worktreeId"]); id != "" {
		want.Source = domain.FileSource{Kind: domain.FilesDirty, ID: id}
	}
	if actionID == filelist.OpenDiff {
		from, err := domain.ParseFileSource(domain.FormatValue(args["source"]))
		if err != nil {
			return dispatch.Result{}, err
		}
		if from.Kind != domain.FilesDirty {
			return dispatch.Result{}, errors.New("Mabuchii cannot show the files of " + from.Name() + " yet")
		}
		want.Source = from
	}
	want.Away = !a.ui.onPage(pageDirty)
	res := a.openWorkTab(pageDirty)
	a.tell(pageDirty, want)
	return res, nil
}

// fileAction copies paths from the list of files on the screen, whichever page has it.
func (a *App) fileAction(command string) dispatch.Result {
	if f, ok := a.hostedFacts(); !ok || f.Extra["file"] == "" {
		return dispatch.Result{Message: "There is no file with the cursor on it"}
	}
	a.tellShown(page.Command{Name: command})
	return dispatch.Result{}
}
