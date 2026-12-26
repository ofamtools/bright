package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bright/internal/coordination"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/page"
	"bright/internal/page/picker"
)

const (
	pageBranches pageID = "branches"

	branchWorkEvery   = 10 * time.Second // who is at work on the branches
	branchFilesKept   = 400              // ranges
	branchFilesFresh  = 3 * time.Second  // of work that is not saved: it changes without a commit
	branchReadsAtOnce = 4
)

// branchesHost reads for the Branches page, always in the background: which repo it shows, its
// commits, who works on them, and the files of ranges.
type branchesHost struct {
	place backgroundRead[branchesPlace]
	work  backgroundRead[branchesWork]
	diff  backgroundRead[page.ShowDiff]

	mu       sync.Mutex
	graphs   *gittrack.Graphs
	ask      branchesAsk
	asked    bool // and not answered yet
	at       branchesPlace
	atWork   branchesWork
	nextWork time.Time
	toldAs   string
	toldOf   *domain.CommitGraph
	files    map[string]*rangeFiles
	reading  int
	shown    string // the source and the time of the files that the page has
	diffFor  string
}

// branchesAsk says which repo somebody wants to see.
type branchesAsk struct {
	repo, dir string
	about     domain.Ref
	step      int
}

// branchesPlace is that repo, and the folder whose last commit it starts at.
type branchesPlace struct {
	repo, name, path string
	number, of       int
	folder           string
	ids, folders     map[string]string // the worktree of a branch
	problem          string
}

type branchesWork struct {
	repo string
	who  map[string]string // by branch
}

// rangeFiles are the files of one range. It has no methods: branchesHost keeps it.
type rangeFiles struct {
	list    domain.FileList
	problem string
	at      time.Time
	busy    bool
}

func (h *branchesHost) want(ask branchesAsk) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ask, h.asked = ask, true
}

// start makes the cache of commits when the page is opened for the first time.
func (h *branchesHost) start(make func() *gittrack.Graphs) *gittrack.Graphs {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.graphs == nil {
		h.graphs, h.files = make(), map[string]*rangeFiles{}
		h.graphs.Watch()
	}
	return h.graphs
}

func (h *branchesHost) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.graphs != nil {
		h.graphs.Close()
	}
}

// here is what is known of the place, and what to read of it. due is false while nothing changed.
func (h *branchesHost) here(epoch int64, now time.Time) (at branchesPlace, ask branchesAsk, due bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if at, ok := h.place.take(); ok {
		h.at = at
	}
	if !h.place.begin(epoch, h.asked, now) {
		return h.at, branchesAsk{}, false
	}
	ask = branchesAsk{repo: h.at.repo, dir: h.at.folder}
	if h.asked {
		if h.ask.step != 0 {
			ask.step = h.ask.step
		} else if h.ask != (branchesAsk{}) || h.at.repo == "" {
			ask = h.ask
		}
	}
	h.asked = false
	return h.at, ask, true
}

// workers are those at work in the repo. due says to look again.
func (h *branchesHost) workers(repo string, now time.Time) (who map[string]string, due bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if read, ok := h.work.take(); ok {
		h.atWork = read
	}
	if h.atWork.repo == repo {
		who = h.atWork.who
	}
	if h.atWork.repo == repo && now.Before(h.nextWork) || !h.work.begin(0, true, now) {
		return who, false
	}
	h.nextWork = now.Add(branchWorkEvery)
	return who, true
}

// news reports whether the page does not have this graph and what is said of it yet.
func (h *branchesHost) news(as string, graph *domain.CommitGraph) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if as == h.toldAs && graph == h.toldOf {
		return false
	}
	h.toldAs, h.toldOf, h.shown = as, graph, ""
	return true
}

// startFiles reports whether to read the files of a range now.
func (h *branchesHost) startFiles(source string, unsaved bool, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[source]
	if f != nil && (f.busy || !unsaved || now.Sub(f.at) < branchFilesFresh) || h.reading >= branchReadsAtOnce {
		return false
	}
	if len(h.files) >= branchFilesKept {
		maps.DeleteFunc(h.files, func(_ string, f *rangeFiles) bool { return !f.busy })
	}
	if f = h.files[source]; f == nil {
		f = &rangeFiles{}
		h.files[source] = f
	}
	f.busy = true
	h.reading++
	return true
}

func (h *branchesHost) finishFiles(source string, list domain.FileList, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := &rangeFiles{list: list, at: time.Now()}
	if err != nil {
		f.problem = err.Error()
	}
	h.files[source] = f
	h.reading--
}

// filesOf are the files of a range if the page does not have them yet. at is when they were read.
func (h *branchesHost) filesOf(source string) (list domain.FileList, problem string, at time.Time, isNew bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[source]
	if f == nil || f.at.IsZero() {
		return list, "", at, false
	}
	key := source + f.at.String()
	isNew, h.shown = key != h.shown, key
	return f.list, f.problem, f.at, isNew
}

// startDiff reports whether to read a diff: another one, or one of files that were read again.
func (h *branchesHost) startDiff(want string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if want == h.diffFor || !h.diff.begin(0, true, now) {
		return false
	}
	h.diffFor = want
	return true
}

func (h *branchesHost) takeDiff() (page.ShowDiff, bool) { return h.diff.take() }
func (h *branchesHost) finishDiff(read page.ShowDiff)   { h.diff.finish(read) }
func (h *branchesHost) finishPlace(read branchesPlace)  { h.place.finish(read) }
func (h *branchesHost) finishWorkers(read branchesWork) { h.work.finish(read) }

// branchesInNavigation is false when the setting takes the page away.
func (a *App) branchesInNavigation() bool { return a.settingBool(domain.BranchesPageSetting, true) }

// openBranches opens the page on the repo of a parameter, or of what has the focus.
func (a *App) openBranches(args map[string]any) dispatch.Result {
	if !a.branchesInNavigation() {
		return dispatch.Result{Message: "The Branches page is off (setting " + domain.BranchesPageSetting + ")"}
	}
	ask := branchesAsk{repo: domain.FormatValue(args["repoId"]), dir: domain.FormatValue(args["path"])}
	if ask == (branchesAsk{}) && !a.ui.onPage(pageBranches) {
		if rec, ok := a.focusedRecord(); ok {
			ask.about = rec.Ref()
		}
	}
	a.branches.want(ask)
	a.switchPage(pageBranches)
	return dispatch.Result{Message: "Page -> Branches"}
}

// stepRepo shows the next repo on the page.
func (a *App) stepRepo(step int) dispatch.Result {
	if !a.ui.onPage(pageBranches) {
		return a.openBranches(nil)
	}
	a.branches.want(branchesAsk{step: step})
	return dispatch.Result{}
}

func (a *App) branchesCopy(command string) dispatch.Result {
	if !a.ui.onPage(pageBranches) {
		return dispatch.Result{Message: "This is for the Branches page"}
	}
	a.tellShown(page.Command{Name: command})
	return dispatch.Result{}
}

func (a *App) branchesPickerItems() []picker.Item {
	if !a.branchesInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageBranches), Label: "⑃ Branches (Commits of a Repo)", Badge: "g G",
		Detail: "Walk along the commits, compare branches, and see the files between two points", Color: "blue",
	}}
}

// feedBranches runs before each frame of the page: it hands over what was read and starts the
// next reads. It never waits for git.
func (a *App) feedBranches(now time.Time) {
	if !a.ui.onPage(pageBranches) || a.store == nil {
		return
	}
	graphs := a.branches.start(func() *gittrack.Graphs {
		return gittrack.NewGraphs(a.store, func(string) { a.markDirty() })
	})
	at, ask, due := a.branches.here(a.store.Epoch(), now)
	if due {
		if ask.about.Kind == "pane" {
			if pane, ok := a.recordFor(ask.about); ok {
				ask.dir = pane.StringProp("cwd")
			}
		}
		a.inBackground(func(ctx context.Context) { a.branches.finishPlace(a.findBranches(ctx, ask)) })
	}
	show := page.ShowGraph{
		RepoID: at.repo, Repo: at.name, Place: at.number, Repos: at.of, Folder: at.folder, Problem: at.problem,
		Lines:       a.settingInt(domain.BranchesLinesSetting, domain.DefaultBranchLines),
		NewestLeft:  a.ui.settingString(domain.BranchesDirectionSetting, domain.OldestLeft) == domain.NewestLeft,
		Comparisons: domain.ParseComparisons(a.ui.settingString(domain.BranchesComparisonsSetting, "")),
		Trees:       at.ids, Folders: at.folders,
	}
	if at.repo != "" {
		var err error
		if show.Graph, err = graphs.Have(at.repo); err != nil {
			show.Problem = err.Error()
		}
		who, look := a.branches.workers(at.repo, now)
		if show.AtWork = who; look {
			a.inBackground(func(ctx context.Context) { a.branches.finishWorkers(a.whoIsOnBranches(ctx, at)) })
		}
	}
	graph := show.Graph
	show.Graph = nil
	as := fmt.Sprint(show)
	show.Graph = graph
	if (at.repo != "" || at.problem != "" || at.of == 0 && !due) && a.branches.news(as, graph) {
		a.tell(pageBranches, show)
	}
	a.feedBranchFiles(at, now)
}

// feedBranchFiles reads the files of the range on the page, then those of its neighbours, and the
// diff that is open.
func (a *App) feedBranchFiles(at branchesPlace, now time.Time) {
	f, _ := a.factsOf(pageBranches)
	source := f.Extra["source"]
	if source == "" || f.Extra["repo"] != at.repo {
		return
	}
	for _, name := range append([]string{source}, strings.Split(f.Extra["near"], "\n")...) {
		from, err := domain.ParseFileSource(name)
		if err != nil || !a.branches.startFiles(name, filepath.IsAbs(from.To), now) {
			continue
		}
		from.Dir = at.path
		a.inBackground(func(ctx context.Context) {
			list, err := gittrack.ListFiles(ctx, from)
			list.Source = from
			a.branches.finishFiles(name, list, err)
		})
	}
	list, problem, read, isNew := a.branches.filesOf(source)
	if isNew {
		list.Source.Dir = cmp.Or(f.Extra["folder"], at.path)
		a.tell(pageBranches, page.ShowRange{Files: list, Problem: problem})
	}
	if diff, ok := a.branches.takeDiff(); ok {
		a.tell(pageBranches, diff)
	}
	from, err := domain.ParseFileSource(f.Extra["diffSource"])
	path := f.Extra["diffPath"]
	if err != nil {
		a.branches.startDiff("", now) // the same one can be opened again
		return
	}
	want := from.Name() + "\x00" + path
	if filepath.IsAbs(from.To) {
		want += read.String()
	}
	if !a.branches.startDiff(want, now) {
		return
	}
	from.Dir = at.path
	a.inBackground(func(ctx context.Context) {
		out := page.ShowDiff{}
		if path == "" {
			out.Diff, out.Err = gittrack.DiffAll(ctx, from)
		} else {
			out.Diff, out.Err = gittrack.DiffFile(ctx, from, path)
		}
		out.Diff.Source, out.Diff.Path = from, path
		a.branches.finishDiff(out)
	})
}

// inBackground runs a read, and draws what came out of it.
func (a *App) inBackground(read func(context.Context)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		read(ctx)
		a.markDirty()
	}()
}

// findBranches finds the repo that somebody asked for. When nothing says which one, it is that of
// the folder that Bright runs in, or else the one with the latest worktree.
func (a *App) findBranches(ctx context.Context, ask branchesAsk) (out branchesPlace) {
	recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen())
	if err != nil {
		return branchesPlace{problem: err.Error()}
	}
	repos, err1 := a.store.List(ctx, domain.Query{Kind: "repo"})
	trees, err2 := a.store.List(ctx, domain.Query{Kind: "worktree"})
	if err := cmp.Or(err1, err2); err != nil {
		return branchesPlace{problem: err.Error()}
	}
	if len(repos) == 0 {
		return out
	}
	slices.SortFunc(repos, func(x, y domain.Record) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Title()), strings.ToLower(y.Title())), strings.Compare(x.ID, y.ID))
	})
	slices.SortStableFunc(trees, func(x, y domain.Record) int { return y.UpdatedAt.Compare(x.UpdatedAt) })
	number := func(id string) int {
		return slices.IndexFunc(repos, func(r domain.Record) bool { return r.ID == id })
	}
	folder := func(dir string) int {
		if dir == "" {
			return -1
		}
		repo, tree, _ := recs.Find(dir)
		if out.folder = tree.StringProp("path"); out.folder == "" {
			out.folder = repo.StringProp("path")
		}
		return number(repo.ID)
	}
	at := number(ask.repo)
	if at >= 0 {
		if found := folder(ask.dir); found != at {
			out.folder = ""
		}
	} else if at = folder(ask.dir); at < 0 {
		at = folder(a.folderOf(ctx, recs, ask.about))
	}
	if at < 0 {
		here, _ := os.Getwd()
		at = folder(here)
	}
	if at < 0 && len(trees) > 0 {
		at = number(trees[0].StringProp("repoId"))
	}
	at = max(0, at)
	if ask.step != 0 {
		at, out.folder = ((at+ask.step)%len(repos)+len(repos))%len(repos), ""
	}
	repo := repos[at]
	out.repo, out.name, out.path, out.number, out.of = repo.ID, repo.Title(), repo.StringProp("path"), at+1, len(repos)
	out.folder = cmp.Or(out.folder, out.path)
	out.ids, out.folders = map[string]string{}, map[string]string{}
	for _, wt := range trees {
		branch, status := wt.StringProp("branch"), wt.StringProp("status")
		if wt.StringProp("repoId") == repo.ID && branch != "" && status != "removed" && status != "pruned" && out.ids[branch] == "" {
			out.ids[branch], out.folders[branch] = wt.ID, wt.StringProp("path")
		}
	}
	return out
}

// folderOf is the folder that a record is about.
func (a *App) folderOf(ctx context.Context, recs *coordination.Records, about domain.Ref) string {
	rec, err := a.store.Get(ctx, about)
	if about.ID == "" || err != nil {
		return ""
	}
	if rec.Kind == "lane" {
		rec, _ = recs.WorktreeOf(rec)
	}
	return cmp.Or(rec.StringProp("path"), rec.StringProp("cwd"))
}

// whoIsOnBranches says who is at work in the worktrees of a repo, by branch.
func (a *App) whoIsOnBranches(ctx context.Context, at branchesPlace) branchesWork {
	out := branchesWork{repo: at.repo, who: map[string]string{}}
	recs, err := coordination.Load(ctx, a.store, a.dispatcher.PaneOpen())
	if err != nil {
		return out
	}
	who, _ := recs.AtWork(ctx, a.dispatcher.Whereabouts(), slices.Collect(maps.Values(at.ids))...)
	for branch, id := range at.ids {
		if text := who[id]; text != "" {
			out.who[branch] = text
		}
	}
	return out
}
