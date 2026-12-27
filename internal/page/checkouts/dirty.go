package checkouts

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/page/searchbox"
)

// DirtySpec registers the Dirty page: the files of all worktrees that are in no commit, and
// one worktree with its files and the diff of one. Both only read.
func DirtySpec() page.Spec {
	inside := func(name string, in page.Intent) page.Key {
		k := key(name, in)
		k.When = "oneTree==true && !counting"
		return k
	}
	return page.Spec{New: func() page.Page { return &Dirty{} }, KeysFirst: true, Keys: []page.Key{
		key("tab", page.Column{Step: 1}),
		key("backtab", page.Column{Step: -1}),
		key("enter", page.Command{Name: "open"}),
		key("a", page.Command{Name: "agent"}),
		key("t", page.Command{Name: "task"}),
		key("v", page.Command{Name: "lane"}),
		key("r", page.Command{Name: "refresh"}),
		key("x", page.Command{Name: "only_reads"}),
		key("d", page.Command{Name: "only_reads"}),
		inside("J", page.Command{Name: "scroll", N: 1}),
		inside("K", page.Command{Name: "scroll", N: -1}),
		{Name: "esc", Mode: "normal", When: "oneTree==true && !counting && !searching", Intent: page.Command{Name: "back"}},
		inside("backspace", page.Command{Name: "back"}),
	}}
}

// dirtyViews are the filters at the top.
var dirtyViews = []struct {
	label string
	tree  func(domain.DirtyTree) bool
	file  func(domain.ChangedFile) bool
}{
	{label: "All"},
	{label: "Nobody on it", tree: func(t domain.DirtyTree) bool { return !t.WorkedOn() }},
	{label: "Whole file only here", file: domain.ChangedFile.IsNew},
	{label: "Same file twice", file: func(f domain.ChangedFile) bool { return len(f.Also) > 0 }},
}

// group is one part of the list.
type group int

const (
	nobodyOnIt group = iota
	workedOn
	notPushed
)

// treeLine is a line about a whole worktree: the one above its files, or one of the last group.
type treeLine struct {
	tree  domain.DirtyTree
	group group
	stash int // which stash, from 1 on
}

// Dirty is the page.
type Dirty struct {
	board   domain.DirtyBoard
	problem string
	loaded  bool
	wake    time.Time

	files filelist.List // all worktrees
	view  int

	one     domain.FileSource // the worktree that is shown alone
	away    bool              // it was opened from another page
	inOne   filelist.List
	diff    filelist.DiffView
	commits []domain.SavedCommit

	search    string        // the one that the cursors belong to
	want      page.OpenFile // asked for before the first read
	back      *keptDirty    // where it was before an update, until the first read
	w, h      int
	scrolloff int
}

// WakeAt asks for a redraw when the list is due again.
func (p *Dirty) WakeAt() time.Time { return p.wake }

func (p *Dirty) alone() bool { return p.one.ID != "" }

// tree is the worktree that is shown alone. It can be clean by now.
func (p *Dirty) tree() (domain.DirtyTree, bool) { return p.board.Tree(p.one.ID) }

func (p *Dirty) rows(s page.Snapshot) []filelist.Row {
	if p.alone() {
		t, _ := p.tree()
		return filelist.Files(p.searched(s, t))
	}
	return p.all(s, p.view)
}

// searched is what the search leaves of the files of a worktree.
func (p *Dirty) searched(s page.Snapshot, t domain.DirtyTree) domain.FileList {
	if strings.TrimSpace(s.Search()) == "" {
		return t.List
	}
	about := []string{t.Branch, t.Repo, t.Path, s.TaskTitle(t.TaskID)}
	for _, pane := range t.Panes {
		about = append(about, pane.Name)
	}
	return t.List.Only(func(f domain.ChangedFile) bool {
		return searchbox.Shared(s, f.Path, append(slices.Clone(about), f.Word(), f.By.Text())...)
	})
}

// all are the lines of one view over all worktrees.
func (p *Dirty) all(s page.Snapshot, view int) []filelist.Row {
	var out []filelist.Row
	v := dirtyViews[view]
	add := func(g group, rows []filelist.Row) {
		if len(rows) == 0 {
			return
		}
		lead := 0
		if len(out) == 0 {
			lead = 1
		} else if last, ok := lastGroup(out); ok && last != g {
			lead = 2
		}
		rows[0] = rows[0].Below(lead)
		out = append(out, rows...)
	}
	for _, t := range p.board.Trees {
		if v.tree != nil && !v.tree(t) {
			continue
		}
		list := p.searched(s, t)
		if v.file != nil {
			list = list.Only(v.file)
		}
		broken := t.Problem != "" && v.file == nil && searchbox.Shared(s, t.Branch, t.Repo, t.Path)
		if len(list.Files) == 0 && !broken {
			continue
		}
		g := nobodyOnIt
		if t.WorkedOn() {
			g = workedOn
		}
		t.List = list
		line := treeLine{tree: t, group: g}
		add(g, append([]filelist.Row{filelist.Own("tree:"+t.WorktreeID, line)}, filelist.Files(list)...))
	}
	if view > 0 {
		return out
	}
	for _, t := range p.board.Trees {
		if !searchbox.Shared(s, t.Branch, t.Repo, t.Path) {
			continue
		}
		if t.CommitsN > 0 {
			add(notPushed, []filelist.Row{filelist.Own("commits:"+t.WorktreeID, treeLine{tree: t, group: notPushed})})
		}
		for i := range t.Stashes {
			add(notPushed, []filelist.Row{filelist.Own(fmt.Sprintf("stash:%s:%d", t.WorktreeID, i), treeLine{tree: t, group: notPushed, stash: i + 1})})
		}
	}
	return out
}

func lastGroup(rows []filelist.Row) (group, bool) {
	for _, r := range slices.Backward(rows) {
		if line, ok := r.Line().(treeLine); ok {
			return line.group, true
		}
	}
	return 0, false
}

// count is how many files a view has. A file that is changed twice counts once there.
func (p *Dirty) count(s page.Snapshot, view int) int {
	n, seen := 0, map[string]bool{}
	for _, r := range p.all(s, view) {
		line, isTree := r.Line().(treeLine)
		switch f, isFile := r.File(); {
		case dirtyViews[view].file == nil && isTree && line.group != notPushed:
			n += line.tree.List.Count
		case dirtyViews[view].file != nil && isFile && len(f.Also) == 0:
			n++
		case dirtyViews[view].file != nil && isFile:
			t, _ := p.board.Tree(r.Source().ID)
			if key := t.RepoID + "\x00" + f.Path; !seen[key] {
				seen[key] = true
				n++
			}
		}
	}
	return n
}

// here is the worktree that the cursor is in.
func (p *Dirty) here(s page.Snapshot) (domain.DirtyTree, bool) {
	if p.alone() {
		t, ok := p.tree()
		if !ok {
			t.WorktreeID = p.one.ID
		}
		return t, true
	}
	r, ok := p.files.Current(p.rows(s))
	if !ok {
		return domain.DirtyTree{}, false
	}
	if line, own := r.Line().(treeLine); own {
		return line.tree, true
	}
	return p.board.Tree(r.Source().ID)
}

func (p *Dirty) Facts(s page.Snapshot) page.Facts {
	rows, l, chrome := p.rows(s), &p.files, headLines
	if p.alone() {
		l = &p.inOne
	}
	f := page.Facts{Cursor: l.Cursor(rows, chrome), ModeFor: "*", Badge: page.Badge{Text: "~ Dirty", Color: "orange"}, Extra: map[string]string{}}
	if p.loaded {
		f.Extra["loaded"] = "true"
	}
	if strings.TrimSpace(s.Search()) != "" {
		f.Extra["searching"] = "true"
	}
	if t, ok := p.here(s); ok {
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
	}
	r, _ := l.Current(rows)
	if file, ok := r.File(); ok {
		f.Extra["file"] = file.Path
		f.Places = []string{filelist.OnDisk(r.Source(), file)}
	} else if t, ok := p.here(s); ok {
		f.Places = append([]string{t.Path}, filelist.Paths(filelist.Files(t.List))...)
	}
	if p.alone() {
		f.Extra["oneTree"], f.Extra["fileSource"] = "true", p.one.Name()
	}
	return f
}

// Found are the files, and the worktrees by their own names.
func (p *Dirty) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	for i, r := range p.rows(s) {
		ok := false
		if file, is := r.File(); is {
			ok = searchbox.Matches(match, s.Search(), file.Path, file.Word(), file.By.Text())
		} else if line, own := r.Line().(treeLine); own {
			ok = searchbox.Matches(match, s.Search(), line.tree.Branch, line.tree.Repo, line.tree.Path)
		}
		if ok {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Dirty) Do(in page.Intent, s page.Snapshot) []page.Effect {
	defer p.settle(s)
	rows := p.rows(s)
	l := &p.files
	if p.alone() {
		l = &p.inOne
	}
	if search := s.Search(); search != p.search {
		p.search = search
		l.Return(rows)
	}
	switch in := in.(type) {
	case page.ReadingBoards:
		p.wake = time.Time{}
		return nil
	case page.ShowDirty:
		p.show(in, rows, s)
		return nil
	case page.ShowDiff:
		if in.Worktree == p.one.ID {
			p.diff.Show(in.Diff, in.Err)
			p.commits = in.Commits
		}
		return nil
	case page.OpenFile:
		if p.want = in; p.loaded {
			p.seek(s)
		}
		return nil
	case page.Reveal:
		if p.want = (page.OpenFile{Source: domain.FileSource{Kind: domain.FilesDirty, ID: in.Record.ID}}); p.loaded {
			p.seek(s)
		}
		return nil
	case page.Settle:
		p.w, p.h, p.scrolloff = in.W, in.H, in.Scrolloff
		return nil
	case page.Column:
		if !p.alone() {
			p.choose(p.view + in.Step)
		}
		return nil
	case page.Click:
		if in.Kind == "tab" {
			p.choose(in.Index)
			return nil
		}
	case page.Wheel:
		if in.ID == "diff" {
			p.diff.Scroll(in.Delta)
			return nil
		}
	case page.Command:
		if out, done := p.command(in, s); done {
			return out
		}
	}
	if out, done := l.Do(in, rows); done {
		return p.stayHere(out, s)
	}
	switch in := in.(type) {
	case page.Click: // twice on a line of a worktree
		if in.Double {
			p.enter(s)
		}
	case page.Command:
		if in.Name == "open" {
			p.enter(s)
		}
	}
	return nil
}

// stayHere opens the diff of a file on this page instead of going through the action.
func (p *Dirty) stayHere(out []page.Effect, s page.Snapshot) []page.Effect {
	for _, e := range out {
		if run, ok := e.(page.Run); ok && run.Action == filelist.OpenDiff {
			if !p.alone() {
				p.enter(s)
			}
			return nil
		}
	}
	return out
}

// command carries out what is about the page or a whole worktree.
func (p *Dirty) command(in page.Command, s page.Snapshot) ([]page.Effect, bool) {
	switch in.Name {
	case "refresh":
		p.wake = s.Now()
		return []page.Effect{page.Status{Text: "Reading the worktrees again"}}, true
	case "only_reads":
		return []page.Effect{page.Status{Text: "This page only reads: it changes no file and no worktree"}}, true
	case "scroll":
		p.diff.Scroll(3 * in.N)
		return nil, true
	case "back":
		away := p.away
		p.leave(s)
		if away {
			return []page.Effect{page.Back{}}, true
		}
		return nil, true
	case "agent", "task", "lane":
		t, ok := p.here(s)
		if !ok {
			return nil, true
		}
		return dirtyLinks(t).open(in.Name), true
	}
	return nil, false
}

func dirtyLinks(t domain.DirtyTree) links {
	l := links{ref: domain.Ref{Kind: "worktree", ID: t.WorktreeID}, panes: t.Panes, lanes: t.Lanes}
	if len(t.AtWork) > 0 {
		l.panes = t.AtWork
	}
	if t.TaskID != "" {
		l.tasks = []string{t.TaskID}
	}
	return l
}

func (p *Dirty) choose(view int) {
	p.view = (view + len(dirtyViews)) % len(dirtyViews)
	p.files.Reset()
}

// enter shows the worktree of the cursor alone, with the cursor on the same file.
func (p *Dirty) enter(s page.Snapshot) {
	r, _ := p.files.Current(p.rows(s))
	t, ok := p.here(s)
	if !ok {
		return
	}
	f, _ := r.File()
	p.openTree(t.WorktreeID, f.Path, s)
}

func (p *Dirty) openTree(id, path string, s page.Snapshot) {
	p.one, p.away, p.commits = domain.FileSource{Kind: domain.FilesDirty, ID: id}, false, nil
	if t, ok := p.tree(); ok && t.List.Source.ID != "" {
		p.one = t.List.Source
	}
	p.inOne.Reset()
	if path != "" {
		p.inOne.Find(p.rows(s), p.one, path)
	}
}

// leave goes back to all worktrees, with the cursor on the file that was open.
func (p *Dirty) leave(s page.Snapshot) {
	r, _ := p.inOne.Current(p.rows(s))
	from := p.one
	p.one, p.away = domain.FileSource{}, false
	if f, ok := r.File(); ok {
		p.files.Find(p.rows(s), from, f.Path)
	}
}

func (p *Dirty) show(in page.ShowDirty, old []filelist.Row, s page.Snapshot) {
	p.wake, p.loaded, p.problem = s.Now().Add(refreshEvery), true, ""
	if in.Err != nil {
		p.problem = in.Err.Error()
		return
	}
	p.board = in.Board
	if p.want.Source.ID != "" {
		p.back = nil
		p.seek(s)
	} else if p.back != nil {
		p.goBack(s)
	} else if p.alone() {
		p.inOne.StayOn(old, p.rows(s))
	} else {
		p.files.StayOn(old, p.rows(s))
	}
}

// seek opens what was asked for.
func (p *Dirty) seek(s page.Snapshot) {
	want := p.want
	p.want = page.OpenFile{}
	if want.Source.ID == "" {
		p.one, p.away = domain.FileSource{}, false
		return
	}
	p.openTree(want.Source.ID, want.Path, s)
	p.away = want.Away
}

func (p *Dirty) settle(s page.Snapshot) {
	if p.w == 0 {
		return
	}
	rows := p.rows(s)
	if p.alone() {
		at := p.placesFor(p.w, p.h, len(rows))
		p.inOne.Settle(rows, at.list, p.scrolloff)
		p.diff.Settle(at.diff.H)
	} else if lay, ok := layoutFor(p.w, p.h); ok {
		p.files.Settle(rows, lay.rows, p.scrolloff)
	}
}
