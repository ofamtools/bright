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

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	pageBranches     pageID = "branches"
	pageFlatBranches pageID = "flat_branches"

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

	mu          sync.Mutex
	graphs      *gittrack.Graphs
	ask         branchesAsk
	asked       bool // and not answered yet
	at          branchesPlace
	atWork      branchesWork
	nextWork    time.Time
	toldOn      pageID
	toldAs      string
	toldOf      *domain.CommitGraph
	focusRepo   string
	focusBranch string
	focusSeq    int
	files       map[string]*rangeFiles
	reading     int
	shown       string // the source and the time of the files that the page has
	diffFor     string
}

// branchesAsk says which repo somebody wants to see.
type branchesAsk struct {
	Repo, Dir string
	About     domain.Ref
	Step      int
}

// branchesPlace is that repo, and the folder whose last commit it starts at.
type branchesPlace struct {
	Repo, Name, Path string
	Number, Of       int
	Folder           string
	IDs, Folders     map[string]string // the worktree of a branch
	Problem          string
}

type branchesWork struct {
	Repo string
	Who  map[string]string // by branch
}

// rangeFiles are the files of one range. It has no methods: branchesHost keeps it.
type rangeFiles struct {
	List    domain.FileList
	Problem string
	At      time.Time
	Busy    bool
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
	ask = branchesAsk{Repo: h.at.Repo, Dir: h.at.Folder}
	if h.asked {
		if h.ask.Step != 0 {
			ask.Step = h.ask.Step
		} else if h.ask != (branchesAsk{}) || h.at.Repo == "" {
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
	if h.atWork.Repo == repo {
		who = h.atWork.Who
	}
	if h.atWork.Repo == repo && now.Before(h.nextWork) || !h.work.begin(0, true, now) {
		return who, false
	}
	h.nextWork = now.Add(branchWorkEvery)
	return who, true
}

func (h *branchesHost) wantFocus(repo, branch string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.focusRepo, h.focusBranch = repo, branch
	h.focusSeq++
}

func (h *branchesHost) focusFor(repo string) (string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.focusBranch == "" || (h.focusRepo != "" && h.focusRepo != repo) {
		return "", 0
	}
	return h.focusBranch, h.focusSeq
}

// news reports whether the page does not have this graph and what is said of it yet.
func (h *branchesHost) news(on pageID, as string, graph *domain.CommitGraph) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if on == h.toldOn && as == h.toldAs && graph == h.toldOf {
		return false
	}
	h.toldOn, h.toldAs, h.toldOf, h.shown = on, as, graph, ""
	return true
}

// startFiles reports whether to read the files of a range now.
func (h *branchesHost) startFiles(source string, unsaved bool, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[source]
	if f != nil && (f.Busy || !unsaved || now.Sub(f.At) < branchFilesFresh) || h.reading >= branchReadsAtOnce {
		return false
	}
	if len(h.files) >= branchFilesKept {
		maps.DeleteFunc(h.files, func(_ string, f *rangeFiles) bool { return !f.Busy })
	}
	if f = h.files[source]; f == nil {
		f = &rangeFiles{}
		h.files[source] = f
	}
	f.Busy = true
	h.reading++
	return true
}

func (h *branchesHost) finishFiles(source string, list domain.FileList, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := &rangeFiles{List: list, At: time.Now()}
	if err != nil {
		f.Problem = err.Error()
	}
	h.files[source] = f
	h.reading--
}

// filesOf are the files of a range if the page does not have them yet. at is when they were read.
func (h *branchesHost) filesOf(source string) (list domain.FileList, problem string, at time.Time, isNew bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[source]
	if f == nil || f.At.IsZero() {
		return list, "", at, false
	}
	key := source + f.At.String()
	isNew, h.shown = key != h.shown, key
	return f.List, f.Problem, f.At, isNew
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

// branchesInNavigation is false when the setting takes the Compare page away.
func (u *uiState) branchesInNavigation() bool { return u.settingBool(domain.BranchesPageSetting, true) }

// flatBranchesInNavigation is false when the setting takes the flat Branches page away.
func (u *uiState) flatBranchesInNavigation() bool {
	return u.settingBool(domain.FlatBranchesPageSetting, true)
}

// openBranches opens the Compare page on the repo of a parameter, or of what has the focus.
func (a *App) openBranches(args map[string]any) dispatch.Result {
	if !a.ui.branchesInNavigation() {
		return dispatch.Result{Message: "The Compare page is off (setting " + domain.BranchesPageSetting + ")"}
	}
	ask := branchesAsk{Repo: domain.FormatValue(args["repoId"]), Dir: domain.FormatValue(args["path"])}
	if ask == (branchesAsk{}) && !a.ui.onPage(pageBranches) {
		if rec, ok := a.focusedRecord(); ok {
			ask.About = rec.Ref()
		}
	}
	a.branches.want(ask)
	if br := strings.TrimSpace(domain.FormatValue(args["branch"])); br != "" {
		a.branches.wantFocus(ask.Repo, br)
	}
	a.switchPage(pageBranches)
	return dispatch.Result{Message: "Page -> Compare"}
}

// openFlatBranches opens the flat Branches page on the repo of a parameter, or of what has the focus.
func (a *App) openFlatBranches(args map[string]any) dispatch.Result {
	if !a.ui.flatBranchesInNavigation() {
		return dispatch.Result{Message: "The Branches page is off (setting " + domain.FlatBranchesPageSetting + ")"}
	}
	ask := branchesAsk{Repo: domain.FormatValue(args["repoId"]), Dir: domain.FormatValue(args["path"])}
	if ask == (branchesAsk{}) && !a.ui.onPage(pageFlatBranches) {
		if rec, ok := a.focusedRecord(); ok {
			ask.About = rec.Ref()
		}
	}
	a.branches.want(ask)
	a.switchPage(pageFlatBranches)
	return dispatch.Result{Message: "Page -> Branches"}
}

// stepRepo shows the next repo on the Compare or Branches page.
func (a *App) stepRepo(step int) dispatch.Result {
	if !a.ui.onPage(pageBranches) && !a.ui.onPage(pageFlatBranches) {
		return a.openBranches(nil)
	}
	a.branches.want(branchesAsk{Step: step})
	return dispatch.Result{}
}

func (a *App) branchesCopy(command string) dispatch.Result {
	if !a.ui.onPage(pageBranches) {
		return dispatch.Result{Message: "This is for the Compare page"}
	}
	a.tellShown(page.Command{Name: command})
	return dispatch.Result{}
}

func (u *uiState) branchesPickerItems() []picker.Item {
	var out []picker.Item
	if u.branchesInNavigation() {
		out = append(out, picker.Item{
			ID: "page:" + string(pageBranches), Label: "⑃ Compare (Commits & Branch Graph)", Badge: "g G",
			Detail: "Walk along the commits, compare branches, and see the files between two points", Color: "blue",
		})
	}
	if u.flatBranchesInNavigation() {
		out = append(out, picker.Item{
			ID: "page:" + string(pageFlatBranches), Label: "⎇ Branches (Local & Remote Branch List)", Badge: "page",
			Detail: "Inspect local and remote branches in a flat list with Local, Remote, and Both filters", Color: "cyan",
		})
	}
	return out
}

// feedBranches runs before each frame of Compare or Branches: it hands over what was read and
// starts the next reads. It never waits for git.
func (a *App) feedBranches(now time.Time) {
	on := a.ui.currentPage()
	if (on != pageBranches && on != pageFlatBranches) || a.store == nil {
		return
	}
	graphs := a.branches.start(func() *gittrack.Graphs {
		return gittrack.NewGraphs(a.store, func(string) { a.markDirty() })
	})
	at, ask, due := a.branches.here(a.store.Epoch(), now)
	if due {
		if ask.About.Kind == "pane" {
			if pane, ok := a.recordFor(ask.About); ok {
				ask.Dir = pane.StringProp("cwd")
			}
		}
		a.inBackground(func(ctx context.Context) { a.branches.finishPlace(a.guide.findBranches(ctx, ask)) })
	}
	show := page.ShowGraph{
		RepoID: at.Repo, Repo: at.Name, Place: at.Number, Repos: at.Of, Folder: at.Folder, Problem: at.Problem,
		Lines:       a.ui.settingInt(domain.BranchesLinesSetting, domain.DefaultBranchLines),
		NewestLeft:  a.ui.settingString(domain.BranchesDirectionSetting, domain.OldestLeft) == domain.NewestLeft,
		Comparisons: domain.ParseComparisons(a.ui.settingString(domain.BranchesComparisonsSetting, "")),
		Trees:       at.IDs, Folders: at.Folders,
	}
	if on == pageBranches {
		show.FocusBranch, show.FocusSeq = a.branches.focusFor(at.Repo)
	}
	if at.Repo != "" {
		var err error
		if show.Graph, err = graphs.Have(at.Repo); err != nil {
			show.Problem = err.Error()
		}
		who, look := a.branches.workers(at.Repo, now)
		if show.AtWork = who; look {
			a.inBackground(func(ctx context.Context) { a.branches.finishWorkers(a.guide.whoIsOnBranches(ctx, at)) })
		}
	}
	graph := show.Graph
	show.Graph = nil
	as := fmt.Sprint(show)
	show.Graph = graph
	if (at.Repo != "" || at.Problem != "" || at.Of == 0 && !due) && a.branches.news(on, as, graph) {
		a.tell(on, show)
	}
	if on == pageBranches {
		a.feedBranchFiles(at, now)
	}
}

// feedBranchFiles reads the files of the range on the page, then those of its neighbours, and the
// diff that is open.
func (a *App) feedBranchFiles(at branchesPlace, now time.Time) {
	f, _ := a.factsOf(pageBranches)
	source := f.Extra["source"]
	if source == "" || f.Extra["repo"] != at.Repo {
		return
	}
	for _, name := range append([]string{source}, strings.Split(f.Extra["near"], "\n")...) {
		from, err := domain.ParseFileSource(name)
		if err != nil || !a.branches.startFiles(name, filepath.IsAbs(from.To), now) {
			continue
		}
		from.Dir = at.Path
		a.inBackground(func(ctx context.Context) {
			list, err := gittrack.ListFiles(ctx, from)
			list.Source = from
			a.branches.finishFiles(name, list, err)
		})
	}
	list, problem, read, isNew := a.branches.filesOf(source)
	if isNew {
		list.Source.Dir = cmp.Or(f.Extra["folder"], at.Path)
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
	from.Dir = at.Path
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
func (g *actionGuide) findBranches(ctx context.Context, ask branchesAsk) (out branchesPlace) {
	recs, err := coordination.Load(ctx, g.store, g.dispatcher.PaneOpen())
	if err != nil {
		return branchesPlace{Problem: err.Error()}
	}
	repos, err1 := g.store.List(ctx, domain.Query{Kind: "repo"})
	trees, err2 := g.store.List(ctx, domain.Query{Kind: "worktree"})
	if err := cmp.Or(err1, err2); err != nil {
		return branchesPlace{Problem: err.Error()}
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
		if out.Folder = tree.StringProp("path"); out.Folder == "" {
			out.Folder = repo.StringProp("path")
		}
		return number(repo.ID)
	}
	at := number(ask.Repo)
	if at >= 0 {
		if found := folder(ask.Dir); found != at {
			out.Folder = ""
		}
	} else if at = folder(ask.Dir); at < 0 {
		at = folder(g.lib.folderOf(ctx, recs, ask.About))
	}
	if at < 0 {
		here, _ := os.Getwd()
		at = folder(here)
	}
	if at < 0 && len(trees) > 0 {
		at = number(trees[0].StringProp("repoId"))
	}
	at = max(0, at)
	if ask.Step != 0 {
		at, out.Folder = ((at+ask.Step)%len(repos)+len(repos))%len(repos), ""
	}
	repo := repos[at]
	out.Repo, out.Name, out.Path, out.Number, out.Of = repo.ID, repo.Title(), repo.StringProp("path"), at+1, len(repos)
	out.Folder = cmp.Or(out.Folder, out.Path)
	out.IDs, out.Folders = map[string]string{}, map[string]string{}
	for _, wt := range trees {
		branch, status := wt.StringProp("branch"), wt.StringProp("status")
		if wt.StringProp("repoId") == repo.ID && branch != "" && status != "removed" && status != "pruned" && out.IDs[branch] == "" {
			out.IDs[branch], out.Folders[branch] = wt.ID, wt.StringProp("path")
		}
	}
	return out
}

// folderOf is the folder that a record is about.
func (l *library) folderOf(ctx context.Context, recs *coordination.Records, about domain.Ref) string {
	rec, err := l.store.Get(ctx, about)
	if about.ID == "" || err != nil {
		return ""
	}
	if rec.Kind == "lane" {
		rec, _ = recs.WorktreeOf(rec)
	}
	return cmp.Or(rec.StringProp("path"), rec.StringProp("cwd"))
}

// whoIsOnBranches says who is at work in the worktrees of a repo, by branch.
func (g *actionGuide) whoIsOnBranches(ctx context.Context, at branchesPlace) branchesWork {
	out := branchesWork{Repo: at.Repo, Who: map[string]string{}}
	recs, err := coordination.Load(ctx, g.store, g.dispatcher.PaneOpen())
	if err != nil {
		return out
	}
	who, _ := recs.AtWork(ctx, g.dispatcher.Whereabouts(), slices.Collect(maps.Values(at.IDs))...)
	for branch, id := range at.IDs {
		if text := who[id]; text != "" {
			out.Who[branch] = text
		}
	}
	return out
}
