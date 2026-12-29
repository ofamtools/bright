package branches

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
)

// The actions that this page asks the shell for.
const (
	StepRepo    = "ui.branches.step_repo"
	CopyCommand = "ui.branches.copy_command"
	CopyFiles   = "ui.branches.copy_files"
)

// walks are the moves on the screen, and walkKeys the keys of each.
var (
	walks    = []string{"right", "left", "down", "up", "last", "first", "screen right", "screen left", "half right", "half left"}
	walkKeys = []string{"l right", "h left", "j down", "k up", "$ end", "home", "ctrl+f pgdn", "ctrl+b pgup", "ctrl+d", "ctrl+u"}
)

// Spec registers the page. While two pins hold a range, j and k go to its lists.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	var keys []page.Key
	for _, letter := range strings.Split("abcdefghijklmnopqrstuvwxyz", "") {
		keys = append(keys, key(letter, "waiting", page.Command{Name: "letter", Arg: letter}))
	}
	for command, names := range walkKeys {
		for name := range strings.FieldsSeq(names) {
			keys = append(keys, key(name, "graph && !locked", page.Command{Name: walks[command]}))
		}
	}
	return page.Spec{New: func() page.Page { return newPage() }, KeysFirst: true, Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "tab")), Keys: append(keys,
		key("esc", "!counting", page.Command{Name: "back"}),
		key("0", "graph && !locked && !counting", page.Command{Name: "first"}),
		key("w", "graph", page.Command{Name: "next large"}),
		key("b", "graph", page.Command{Name: "last large"}),
		key("space", "graph", page.Command{Name: "pin"}),
		key("%", "graph", page.Command{Name: "other pin"}),
		key("r", "graph", page.Command{Name: "turn"}),
		key("c", "graph", page.Command{Name: "compare", N: 1}),
		key("C", "graph", page.Command{Name: "compare", N: -1}),
		key("z", "graph", page.Command{Name: "fold"}),
		key("Z", "graph", page.Command{Name: "all"}),
		key("~", "graph", page.Command{Name: "flip"}),
		key("'", "graph", page.Command{Name: "wait"}),
		key("/", "graph", page.Command{Name: "find"}),
		key("f", "graph", page.Command{Name: "find"}),
		key("enter", "", page.Command{Name: "open"}),
		key("tab", "", page.Command{Name: "tab", N: 1}),
		key("backtab", "", page.Command{Name: "tab", N: -1}),
		key("l", "locked", page.Command{Name: "tab", N: 1}),
		key("right", "locked", page.Command{Name: "tab", N: 1}),
		key("h", "locked", page.Command{Name: "tab", N: -1}),
		key("left", "locked", page.Command{Name: "tab", N: -1}),
		key("J", "locked", page.Command{Name: "scroll"}),
		key("K", "locked", page.Command{Name: "scroll up"}),
		key("x", "", page.Command{Name: "only reads"}),
		key("d", "", page.Command{Name: "only reads"}),
	)}
}

// wanted is a diff: of one file, or of all of a source when there is no path.
type wanted struct{ Source, Path, Label string }

// Page keeps where you are in each repo that you looked at, and what the two lists show. It asks
// git nothing: Facts say what it wants to have, and the shell hands it over.
type Page struct {
	host, commitsHost, filesHost, diffHost *declarative.Host
	drawArea                               render.Rect
	drawLive                               bool

	in    page.ShowGraph
	walks map[string]*Walker // by repo: you find each one as you left it
	walk  *Walker

	selection Selection
	source    string   // the files that belong to it
	near      []string // and those that you may want next
	files     domain.FileList
	problem   string

	commits  list.List
	fileRows filelist.List
	onFiles  bool // the keys are in the list of files
	diff     filelist.DiffView
	open     wanted

	kept         map[string]json.RawMessage // by repo: where it was before an update, until its commits are read
	keptFile     string                     // the same for the file with the cursor, and whether its diff was open
	keptDiff     bool
	lastFocusSeq int
	waiting      bool // for the letter of a dot
	search       *searchbox.Box
	note         string
	w, h         int
	scrolloff    int
	wake         time.Time
}

// wakeEvery is how often the page looks at what is not saved and at who works.
const wakeEvery = 5 * time.Second

// WakeAt asks for a redraw, so that the shell looks again.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) locked() bool { return p.walk != nil && p.walk.Locked() }

// rows are the files of the range that is shown, also while those of a newer one are read.
func (p *Page) rows() []filelist.Row { return filelist.Files(p.files) }

// reading reports whether the files in the list are still those of before.
func (p *Page) reading() bool { return p.files.Source.Name() != p.source }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{Badge: page.Badge{Text: "⑃ Compare", Color: "blue"}, Search: p.search.Facts(), ModeFor: "*", Extra: map[string]string{}}
	if p.walk == nil {
		return f
	}
	yes := func(on bool, name string) {
		if on {
			f.Extra[name] = "true"
		}
	}
	// Where the files of the range are on the disk: in the worktree of the branch, if it has one.
	f.Extra["folder"] = p.walk.Folder(p.in.Folders)
	yes(true, "graph")
	yes(p.waiting, "waiting")
	yes(p.walk.Locked(), "locked")
	f.Extra["repo"], f.Extra["source"], f.Extra["near"] = p.in.RepoID, p.source, strings.Join(p.near, "\n")
	f.Extra["diffSource"], f.Extra["diffPath"] = p.open.Source, p.open.Path
	line := p.walk.Line()
	var names []string
	for _, l := range p.walk.Lines().Shown {
		names = append(names, l.Branch.Name)
	}
	f.Extra["branches"] = strings.Join(names, "\n")
	f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "worktree", ID: p.in.Trees[names[line]]})
	if !f.HasFocused {
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "repo", ID: p.in.RepoID})
	}
	switch rows := p.rows(); {
	case !p.walk.Locked():
		f.Cursor = page.Cursor{At: line, Size: len(names), RowHeight: p.walk.Rows()}
	case p.onFiles:
		f.Cursor = p.fileRows.Cursor(rows, p.h-p.plan().rows)
		if r, ok := p.fileRows.Current(rows); ok {
			file, _ := r.File()
			f.Extra["file"], f.Places = file.Path, []string{filelist.OnDisk(r.Source(), file)}
		}
	default:
		n := len(p.selection.Range.Commits)
		top, bottom := p.commits.ViewRange(n)
		f.Cursor = page.Cursor{At: p.commits.At(n), Size: n, Chrome: p.h - p.plan().rows, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true}
	}
	if !p.walk.Locked() || !p.onFiles {
		f.Places = append([]string{p.files.Source.Dir}, filelist.Paths(p.rows())...)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.ShowGraph:
		p.show(in, s)
		p.refresh()
		p.goBack()
		p.focusBranch(in)
		return nil
	case page.Settle:
		p.w, p.h, p.scrolloff = in.W, in.H, in.Scrolloff
		p.commits.SetScrollPastEnd(page.ScrollsPastEnd(s))
		p.fileRows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		if p.walk != nil {
			noFold := s == nil || !s.Flag("ui.timeline_fold", false)
			p.walk.SetOptions(Options{
				Folder: p.in.Folder, Lines: p.in.Lines, NewestLeft: p.in.NewestLeft,
				NoFold: noFold, Scrolloff: p.scrolloff, HasScrolloff: true, Comparisons: p.in.Comparisons,
			})
		}
		if now := s.Now(); !now.Before(p.wake) {
			p.wake = now.Add(wakeEvery)
		}
		p.settle()
		return nil
	case page.ShowRange:
		if in.Files.Source.Name() == p.source {
			p.fileRows.StayOn(p.rows(), filelist.Files(in.Files))
			p.files, p.problem = in.Files, in.Problem
			p.backToFile()
		}
		return nil
	case page.ShowDiff:
		if in.Diff.Source.Name() == p.open.Source && in.Diff.Path == p.open.Path {
			in.Diff.Path = p.open.Label
			p.diff.Show(in.Diff, in.Err)
		}
		return nil
	}
	if p.walk == nil {
		if c, ok := in.(page.Command); ok && c.Name == "tab" {
			return stepRepo(c.N)
		}
		return nil
	}
	out := p.do(in, s)
	p.refresh()
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) []page.Effect {
	waiting := p.waiting
	p.waiting, p.note = false, ""
	switch in := in.(type) {
	case page.Search:
		p.search.Do(in)
		p.walk.FindWithMatcher(p.search.Matcher(s, "*"))
	case page.Select:
		switch {
		case !p.locked():
			p.walk.Down(in.Index - p.walk.Line())
		case p.onFiles:
			p.fileRows.Do(in, p.rows())
		default:
			p.commits.Select(in.Index, len(p.selection.Range.Commits))
		}
	case page.Click:
		return p.click(in)
	case page.Wheel:
		switch {
		case in.ID == "diff":
			p.diff.Scroll(in.Delta)
		case p.locked() && p.onFiles:
			p.fileRows.Do(in, p.rows())
		case p.locked():
			p.commits.ScrollPast(in.Delta, len(p.selection.Range.Commits))
		}
	case page.Command:
		if p.locked() && !waiting {
			if out, done := p.inLists(in); done {
				return out
			}
		}
		return p.command(in, waiting)
	}
	return nil
}

// show takes a newer graph, another repo or other settings.
func (p *Page) show(in page.ShowGraph, s page.Snapshot) {
	p.in, p.walk = in, p.walks[in.RepoID]
	if in.Graph == nil {
		return
	}
	noFold := s == nil || !s.Flag("ui.timeline_fold", false)
	options := Options{
		Folder: in.Folder, Lines: in.Lines, NewestLeft: in.NewestLeft,
		NoFold: noFold, Scrolloff: p.scrolloff, HasScrolloff: true, Comparisons: in.Comparisons,
	}
	if p.walk == nil {
		p.walk = NewWalker(in.Graph, options)
		p.walks[in.RepoID] = p.walk
	} else {
		p.walk.SetGraph(in.Graph)
		p.walk.SetOptions(options)
	}
	p.settle()
}

// focusBranch jumps to the branch that somebody asked for, once for each time they asked. It comes
// after goBack, so that a fresh jump wins over the place from before an update.
func (p *Page) focusBranch(in page.ShowGraph) {
	if in.Graph == nil || in.FocusBranch == "" || in.FocusSeq == p.lastFocusSeq {
		return
	}
	p.lastFocusSeq = in.FocusSeq
	if p.walk.FocusBranch(in.FocusBranch) {
		p.keptFile, p.keptDiff = "", false
		p.refresh()
	}
}

// refresh works out what is selected now. Another range starts at the top of the lists.
func (p *Page) refresh() {
	if p.walk == nil {
		return
	}
	p.selection = p.walk.Selected()
	if source := p.walk.Source(); source != p.source {
		p.source, p.open = source, wanted{}
		p.commits.Reset()
		p.fileRows.Reset()
	}
	p.near = p.walk.Near()
	if !p.locked() {
		p.open, p.onFiles = wanted{}, false
	}
	if p.open != (wanted{}) {
		p.openDiff() // it follows the cursor
	}
	p.settle()
}

func (p *Page) settle() {
	if p.walk == nil || p.w == 0 {
		return
	}
	at := p.plan()
	p.walk.Resize(at.tree.W-at.names-3, at.lines)
	p.commits.SettleWithScrolloff(len(p.selection.Range.Commits), at.rows, p.scrolloff)
	p.fileRows.Settle(p.rows(), at.rows, p.scrolloff)
	p.diff.Settle(at.left.H - 1)
}

func stepRepo(n int) []page.Effect {
	return []page.Effect{page.Run{Action: StepRepo, Args: map[string]any{"step": n}}}
}

func say(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }

// command moves in the tree, or changes the pins.
func (p *Page) command(in page.Command, waiting bool) []page.Effect {
	w, n := p.walk, max(1, in.N)
	switch in.Name {
	case "right":
		w.Side(n)
	case "left":
		w.Side(-n)
	case "down":
		w.Down(n)
	case "up":
		w.Down(-n)
	case "next large":
		w.Jump(n)
	case "last large":
		w.Jump(-n)
	case "first":
		w.End(-1)
	case "last":
		w.End(1)
	case "screen right":
		w.Page(float64(n))
	case "screen left":
		w.Page(-float64(n))
	case "half right":
		w.Page(float64(n) / 2)
	case "half left":
		w.Page(-float64(n) / 2)
	case "pin":
		w.Pin()
	case "other pin":
		w.OtherPin()
	case "turn":
		w.Turn()
	case "compare":
		w.Choose(in.N)
	case "fold":
		w.Fold()
	case "all":
		w.All()
	case "flip":
		w.Flip()
		to := domain.OldestLeft
		if w.Mirrored() {
			to = domain.NewestLeft
		}
		return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "setting", ID: domain.BranchesDirectionSetting}, Props: map[string]any{"value": to}}}
	case "wait":
		p.waiting = true
	case "letter":
		p.letter(in.Arg)
	case "find":
		w.StartFind()
		p.search.Do(page.Search{Op: "clear"})
		return []page.Effect{page.Run{Action: "ui.search.open"}}
	case "open":
		if sel := p.selection; sel.Fold > 0 {
			w.Fold()
		} else {
			p.note = "space drops a pin here. A second one holds the range, and the keys go to its lists"
		}
	case "tab":
		return stepRepo(in.N)
	case "back":
		switch {
		case waiting:
		case w.Back():
		default:
			p.search.Do(page.Search{Op: "clear"})
		}
	case "copy command":
		return []page.Effect{page.Copy{Text: w.Command(), What: "the git command of this range"}}
	case "copy files":
		return p.copyFiles()
	case "only reads":
		return say("This page only reads: it changes nothing in git")
	}
	return nil
}

// letter answers a dot's letter, or v for the range before this one.
func (p *Page) letter(letter string) {
	switch {
	case letter == "v":
		p.walk.LastRange()
	case p.locked():
		p.note = "Two pins hold the range. esc or space takes one up"
	default:
		p.walk.Letter(letter)
	}
}

func (p *Page) copyFiles() []page.Effect {
	names := make([]string, len(p.files.Files))
	for i, f := range p.files.Files {
		names[i] = f.Path
	}
	if len(names) == 0 || p.reading() {
		return say("There are no files to copy")
	}
	return []page.Effect{page.Copy{Text: strings.Join(names, "\n"), What: count(len(names), "file name")}}
}

// inLists are the keys that mean something else while two pins hold the range.
func (p *Page) inLists(in page.Command) ([]page.Effect, bool) {
	switch in.Name {
	case "tab":
		p.onFiles = !p.onFiles
	case "scroll":
		p.diff.Scroll(3 * max(1, in.N))
	case "scroll up":
		p.diff.Scroll(-3 * max(1, in.N))
	case "open":
		if p.open != (wanted{}) {
			p.open = wanted{}
		} else {
			p.openDiff()
		}
	case "back":
		if p.open == (wanted{}) {
			return nil, false
		}
		p.open = wanted{}
	case "next large", "last large":
		p.note = "Two pins hold the range. esc takes the last one up again"
	default:
		if p.onFiles {
			return p.fileRows.Do(in, p.rows())
		}
		return nil, false
	}
	return nil, true
}

// openDiff shows the diff of the row with the cursor, instead of the other list.
func (p *Page) openDiff() {
	if p.onFiles {
		if r, ok := p.fileRows.Current(p.rows()); ok && !p.reading() {
			f, _ := r.File()
			p.open = wanted{Source: p.source, Path: f.Path, Label: f.Path}
		}
		return
	}
	if commits := p.selection.Range.Commits; len(commits) > 0 {
		c := p.walk.Commit(commits[p.commits.At(len(commits))])
		p.open = wanted{Source: p.walk.SourceOf(commits[p.commits.At(len(commits))]), Label: strings.TrimSpace(c.Short() + " " + domain.OthersText(c.Subject))}
	}
}

func (p *Page) click(in page.Click) []page.Effect {
	commits := p.selection.Range.Commits
	switch in.Kind {
	case "dot":
		if !p.locked() {
			p.walk.GoTo(in.Index)
		}
		if in.Double {
			p.walk.Pin()
		}
	case "commit", "row":
		idx, sub := in.Index, in.Sub
		if in.Kind == "commit" && in.ID != "" {
			if a, b, ok := strings.Cut(in.ID, ":"); ok {
				idx, _ = strconv.Atoi(a)
				sub, _ = strconv.Atoi(b)
			}
		}
		if !p.locked() {
			if in.Kind == "commit" && len(p.walk.Pins()) == 0 && slices.Contains(commits, sub) {
				p.walk.GoTo(sub)
			}
			return nil
		}
		if p.onFiles = in.Kind == "row"; p.onFiles {
			p.fileRows.Do(page.Select{Index: idx}, p.rows())
		} else {
			p.commits.Select(idx, len(commits))
		}
		if in.Double {
			p.openDiff()
		}
	}
	return nil
}

type kept struct {
	Search string                     `json:"search,omitempty"`
	Walks  map[string]json.RawMessage `json:"walks"`
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Search: p.search.Text(), Walks: maps.Clone(p.kept)}
	if k.Walks == nil {
		k.Walks = map[string]json.RawMessage{}
	}
	for repo, walk := range p.walks {
		w := walk.keep()
		if walk == p.walk {
			w.Commits, w.OnFiles, w.DiffOpen = p.commits.Keep(0, nil).At, p.onFiles, p.open != (wanted{})
			if r, ok := p.fileRows.Current(p.rows()); ok {
				f, _ := r.File()
				w.File = f.Path
			}
		}
		if raw, err := json.Marshal(w); err == nil {
			k.Walks[repo] = raw
		}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.kept = k.Walks
}

// goBack puts the walk through this repo where it was before the update, once its commits are read.
func (p *Page) goBack() {
	raw, ok := p.kept[p.in.RepoID]
	if !ok || p.walk == nil {
		return
	}
	delete(p.kept, p.in.RepoID)
	var k keptWalk
	if !page.ReadKept(raw, &k) {
		return
	}
	p.walk.resume(k)
	p.refresh()
	p.commits.Return(list.Kept{At: k.Commits}, len(p.selection.Range.Commits), nil)
	p.onFiles = k.OnFiles && p.locked()
	p.keptFile, p.keptDiff = k.File, k.DiffOpen && p.locked()
	if p.keptDiff && !p.onFiles {
		p.keptDiff = false
		p.openDiff()
	}
	p.settle()
}

// backToFile does the same for the list of files, which is read later.
func (p *Page) backToFile() {
	if p.keptFile == "" {
		return
	}
	p.fileRows.Find(p.rows(), p.files.Source, p.keptFile)
	if p.keptDiff {
		p.openDiff()
	}
	p.keptFile, p.keptDiff = "", false
}
