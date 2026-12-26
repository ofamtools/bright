package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"bright/internal/coordination"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/page"
	"bright/internal/page/filelist"
)

const (
	pageUnsaved pageID = "unsaved"

	unsavedShownEvery = 10 * time.Second // while a page shows the files
	unsavedCountEvery = time.Minute      // for the number beside Work alone
)

// unsavedHost keeps what git said last about files that are not saved. One read serves the
// Unsaved page, the pages of records and the number beside Work.
type unsavedHost struct {
	read backgroundRead[page.ShowUnsaved]
	diff backgroundRead[page.ShowDiff]

	mu      sync.Mutex
	next    time.Time
	last    page.ShowUnsaved
	stamp   int64  // of last
	told    int64  // the stamp that the Unsaved page has
	diffFor string // the file and the stamp of the last diff
}

// start reports whether to read now. A page that shows the files wants them sooner.
func (h *unsavedHost) start(now time.Time, shown, again bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if soon := now.Add(unsavedShownEvery); shown && h.next.After(soon) {
		h.next = soon
		again = true // it was read for the number only, so it can be a minute old
	}
	if !again && now.Before(h.next) || !h.read.begin(0, true, now) {
		return false
	}
	h.next = now.Add(unsavedCountEvery)
	if shown {
		h.next = now.Add(unsavedShownEvery)
	}
	return true
}

func (h *unsavedHost) finish(read page.ShowUnsaved) {
	h.read.finish(read)
	h.mu.Lock()
	defer h.mu.Unlock()
	if read.Err != nil {
		read.Board = h.last.Board // keep showing what is known
	}
	h.last = read
	h.stamp++
}

// news is the last read, if the Unsaved page does not have it yet.
func (h *unsavedHost) news() (page.ShowUnsaved, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.told == h.stamp {
		return page.ShowUnsaved{}, false
	}
	h.told = h.stamp
	return h.last, true
}

func (h *unsavedHost) board() (domain.UnsavedBoard, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last.Board, h.stamp
}

// startDiff reports whether to read the diff of a file: when it is another one, or when the
// files were read again.
func (h *unsavedHost) startDiff(source, file string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	want := source + "\x00" + file + "\x00" + time.Duration(h.stamp).String()
	if want == h.diffFor || !h.diff.begin(0, true, now) {
		return false
	}
	h.diffFor = want
	return true
}

func (h *unsavedHost) finishDiff(read page.ShowDiff)      { h.diff.finish(read) }
func (h *unsavedHost) takeDiff() (page.ShowDiff, bool)    { return h.diff.take() }
func (a *App) unsavedBoard() (domain.UnsavedBoard, int64) { return a.unsaved.board() }
func (d pageSnapshot) Unsaved(r domain.Ref) page.Unsaved  { return d.app.unsavedOf(r) }

// unsavedOf is what a page about a record shows of it.
func (a *App) unsavedOf(ref domain.Ref) page.Unsaved {
	if !a.settingBool(domain.UnsavedOnRecordsSetting, true) {
		return page.Unsaved{}
	}
	board, stamp := a.unsavedBoard()
	trees, _ := board.Of(ref)
	return page.Unsaved{Trees: trees, Stamp: stamp}
}

// unsavedCount is the number beside Work: only what nobody is working on.
func (a *App) unsavedCount() int {
	if !a.settingBool(domain.UnsavedPageSetting, true) {
		return 0
	}
	board, _ := a.unsavedBoard()
	return board.Counts().Nobody
}

// unsavedShown reports whether the page on the screen shows files that are not saved.
func (a *App) unsavedShown() bool {
	if a.ui.onPage(pageUnsaved) {
		return true
	}
	if !a.ui.onPage(pageShow) || !a.settingBool(domain.UnsavedOnRecordsSetting, true) {
		return false
	}
	_, has := domain.UnsavedBoard{}.Of(a.showRef())
	return has
}

// readUnsaved asks git again when that is due. It never runs in the drawing of a frame.
func (a *App) readUnsaved(now time.Time) {
	shown := a.unsavedShown()
	if a.store == nil || !shown && (!a.sideTabsOn() || !a.settingBool(domain.UnsavedPageSetting, true)) || a.countRecords("worktree") == 0 && !a.ui.onPage(pageUnsaved) {
		return
	}
	again := a.ui.onPage(pageUnsaved) && a.hostedWakeDue(now)
	if !a.unsaved.start(now, shown, again) {
		return
	}
	a.tell(pageUnsaved, page.ReadingBoards{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		var out page.ShowUnsaved
		if recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen()); err != nil {
			out.Err = err
		} else {
			out.Board, out.Err = recs.Unsaved(ctx)
		}
		a.unsaved.finish(out)
		a.markDirty()
	}()
}

// feedUnsaved runs before each frame of the Unsaved page: it hands over what was read, and reads
// the diff of the file that is chosen there.
func (a *App) feedUnsaved(now time.Time) {
	if !a.ui.onPage(pageUnsaved) || a.store == nil {
		return
	}
	if read, ok := a.unsaved.news(); ok {
		a.tell(pageUnsaved, read)
	}
	if diff, ok := a.unsaved.takeDiff(); ok {
		a.tell(pageUnsaved, diff)
	}
	a.readUnsaved(now)
	f, _ := a.factsOf(pageUnsaved)
	from, err := domain.ParseFileSource(f.Extra["fileSource"])
	if err != nil || f.Extra["loaded"] == "" || !a.unsaved.startDiff(from.Name(), f.Extra["file"], now) {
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
			out.Commits, _ = gittrack.UnmergedCommits(ctx, from.Dir, repo.StringProp("defaultBranch"))
		}
		a.unsaved.finishDiff(out)
		a.markDirty()
	}()
}

// unsavedAction opens the page: all worktrees, one of them, or the diff of a file in it.
func (a *App) unsavedAction(actionID string, args map[string]any) (dispatch.Result, error) {
	want := page.OpenFile{Path: domain.FormatValue(args["file"])}
	if id := domain.FormatValue(args["worktreeId"]); id != "" {
		want.Source = domain.FileSource{Kind: domain.FilesUnsaved, ID: id}
	}
	if actionID == filelist.OpenDiff {
		from, err := domain.ParseFileSource(domain.FormatValue(args["source"]))
		if err != nil {
			return dispatch.Result{}, err
		}
		if from.Kind != domain.FilesUnsaved {
			return dispatch.Result{}, errors.New("Bright cannot show the files of " + from.Name() + " yet")
		}
		want.Source = from
	}
	want.Away = !a.ui.onPage(pageUnsaved)
	res := a.openWorkTab(pageUnsaved)
	a.tell(pageUnsaved, want)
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
