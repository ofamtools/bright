package checkouts

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// DirtySpec registers the Dirty page: the files of all worktrees that are in no commit, and
// one worktree with its files and the diff of one. Both only read.
func DirtySpec() page.Spec {
	inside := func(name string, in page.Intent) page.Key {
		k := key(name, in)
		k.When = "oneTree==true && !counting"
		return k
	}
	return page.Spec{New: func() page.Page { return &Dirty{} }, KeysFirst: true, Cycles: cycles.All(cycles.Columns(cycles.View)), Keys: []page.Key{
		key("tab", page.Column{Step: 1}),
		key("backtab", page.Column{Step: -1}),
		key("enter", page.Command{Name: "open"}),
		key("a", page.Command{Name: "agent"}),
		key("t k", page.Command{Name: "task"}),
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

type group int

const (
	nobodyOnIt group = iota
	workedOn
	notPushed
)

type treeLine struct {
	tree  domain.DirtyTree
	group group
	stash int
}

type dirtyRow struct {
	key     string
	section string
	row     filelist.Row
	line    *treeLine
}

// Dirty is the Dirty page.
type Dirty struct {
	host, oneHost *declarative.Host
	board         domain.DirtyBoard
	problem       string
	loaded        bool
	wake          time.Time

	view    int
	one     domain.FileSource
	away    bool
	diff    filelist.DiffView
	commits []domain.SavedCommit

	want   page.OpenFile
	back   json.RawMessage
	tabbed bool
	pal    render.Palette
}

func (p *Dirty) init() {
	if p.host != nil {
		return
	}
	p.pal = render.DefaultPalette()
	p.host = declarative.New(declarative.Spec{
		View: viewParts["dirty"], Arrange: presenter.NewList,
		HeadingLines: 1, Gap: 1, MinW: minW, MinH: minH, Chrome: 5, Margin: true,
		Read: p.readAll, Do: p.doAll,
	})
	p.oneHost = declarative.New(declarative.Spec{
		View: viewParts["dirty_tree"], Arrange: presenter.NewList,
		MinW: minW, MinH: minH, Chrome: 5, Margin: true,
		Read: p.readOne, Do: p.doOne,
		Painters: map[string]declarative.Painter{
			"diff": func(at declarative.Place) {
				if f, ok := p.currentFile(at.Snapshot); ok {
					p.diff.Settle(at.Rect.H)
					p.diff.Draw(at.Canvas, at.Rect, f, "since the last commit")
				}
			},
		},
	})
}

func (p *Dirty) WakeAt() time.Time { return p.wake }
func (p *Dirty) alone() bool       { return p.one.ID != "" }
func (p *Dirty) tree() (domain.DirtyTree, bool) {
	return p.board.Tree(p.one.ID)
}

func (p *Dirty) activeHost() *declarative.Host {
	if p.alone() {
		return p.oneHost
	}
	return p.host
}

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

func (p *Dirty) allRows(s page.Snapshot, view int) []dirtyRow {
	var out []dirtyRow
	v := dirtyViews[view]
	secName := func(g group) string { return strconv.Itoa(int(g)) }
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
		tl := treeLine{tree: t, group: g}
		sec := secName(g)
		out = append(out, dirtyRow{key: "tree:" + t.WorktreeID, section: sec, row: filelist.Own("tree:"+t.WorktreeID, tl), line: &tl})
		for _, r := range filelist.Files(list) {
			f, _ := r.File()
			out = append(out, dirtyRow{key: r.Source().Name() + "\x00" + f.Path, section: sec, row: r})
		}
	}
	if view > 0 {
		return out
	}
	sec := secName(notPushed)
	for _, t := range p.board.Trees {
		if !searchbox.Shared(s, t.Branch, t.Repo, t.Path) {
			continue
		}
		if t.CommitsN > 0 {
			tl := treeLine{tree: t, group: notPushed}
			out = append(out, dirtyRow{key: "commits:" + t.WorktreeID, section: sec, row: filelist.Own("commits:"+t.WorktreeID, tl), line: &tl})
		}
		for i := range t.Stashes {
			tl := treeLine{tree: t, group: notPushed, stash: i + 1}
			key := fmt.Sprintf("stash:%s:%d", t.WorktreeID, i)
			out = append(out, dirtyRow{key: key, section: sec, row: filelist.Own(key, tl), line: &tl})
		}
	}
	return out
}

func (p *Dirty) oneRows(s page.Snapshot) []filelist.Row {
	t, _ := p.tree()
	return filelist.Files(p.searched(s, t))
}

func (p *Dirty) currentFile(s page.Snapshot) (domain.ChangedFile, bool) {
	rows := p.oneRows(s)
	if i, ok := p.oneHost.Current(); ok && i < len(rows) {
		return rows[i].File()
	}
	return domain.ChangedFile{}, false
}

func (p *Dirty) count(s page.Snapshot, view int) int {
	n, seen := 0, map[string]bool{}
	for _, dr := range p.allRows(s, view) {
		switch f, isFile := dr.row.File(); {
		case dirtyViews[view].file == nil && dr.line != nil && dr.line.group != notPushed:
			n += dr.line.tree.List.Count
		case dirtyViews[view].file != nil && isFile && len(f.Also) == 0:
			n++
		case dirtyViews[view].file != nil && isFile:
			t, _ := p.board.Tree(dr.row.Source().ID)
			if key := t.RepoID + "\x00" + f.Path; !seen[key] {
				seen[key] = true
				n++
			}
		}
	}
	return n
}

func (p *Dirty) here(s page.Snapshot) (domain.DirtyTree, bool) {
	if p.alone() {
		t, ok := p.tree()
		if !ok {
			t.WorktreeID = p.one.ID
		}
		return t, true
	}
	rows := p.allRows(s, p.view)
	i, ok := p.host.Current()
	if !ok || i >= len(rows) {
		return domain.DirtyTree{}, false
	}
	if rows[i].line != nil {
		return rows[i].line.tree, true
	}
	return p.board.Tree(rows[i].row.Source().ID)
}

func (p *Dirty) Facts(s page.Snapshot) page.Facts {
	p.init()
	f := p.activeHost().Facts(s)
	f.ModeFor = "*"
	f.Badge = page.Badge{Text: "~ Dirty", Color: "orange"}
	f.Extra = map[string]string{}
	f.SetAcross(p.view)
	if p.loaded {
		f.Extra["loaded"] = "true"
	}
	if strings.TrimSpace(s.Search()) != "" {
		f.Extra["searching"] = "true"
	}
	if t, ok := p.here(s); ok {
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
	}
	if p.alone() {
		f.Extra["oneTree"], f.Extra["fileSource"] = "true", p.one.Name()
		rows := p.oneRows(s)
		if i, ok := p.oneHost.Current(); ok && i < len(rows) {
			if file, ok := rows[i].File(); ok {
				f.Extra["file"] = file.Path
				f.Places = []string{filelist.OnDisk(rows[i].Source(), file)}
			}
		} else if t, ok := p.here(s); ok {
			f.Places = append([]string{t.Path}, filelist.Paths(filelist.Files(t.List))...)
		}
		return f
	}
	rows := p.allRows(s, p.view)
	if i, ok := p.host.Current(); ok && i < len(rows) {
		if file, ok := rows[i].row.File(); ok {
			f.Extra["file"] = file.Path
			f.Places = []string{filelist.OnDisk(rows[i].row.Source(), file)}
			return f
		}
	}
	if t, ok := p.here(s); ok {
		f.Places = append([]string{t.Path}, filelist.Paths(filelist.Files(t.List))...)
	}
	return f
}

func (p *Dirty) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	if p.alone() {
		for i, r := range p.oneRows(s) {
			if f, ok := r.File(); ok && searchbox.Matches(match, s.Search(), f.Path, f.Word(), f.By.Text()) {
				found = append(found, i)
			}
		}
		return found, true
	}
	for i, dr := range p.allRows(s, p.view) {
		ok := false
		if f, is := dr.row.File(); is {
			ok = searchbox.Matches(match, s.Search(), f.Path, f.Word(), f.By.Text())
		} else if dr.line != nil {
			ok = searchbox.Matches(match, s.Search(), dr.line.tree.Branch, dr.line.tree.Repo, dr.line.tree.Path)
		}
		if ok {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Dirty) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.init()
	if s2, ok := in.(page.Settle); ok {
		p.host.Do(s2, s)
		p.oneHost.Do(s2, s)
		return nil
	}
	return p.activeHost().Do(in, s)
}

func (p *Dirty) Draw(c page.Canvas, s page.Snapshot) {
	p.init()
	p.tabbed, p.pal = c.Tabbed, c.Palette
	p.activeHost().Draw(c, s)
}

func (p *Dirty) Keep(s page.Snapshot) any {
	p.init()
	if len(p.back) > 0 && !p.loaded {
		var raw any
		if json.Unmarshal(p.back, &raw) == nil {
			return raw
		}
	}
	return p.host.Keep(s,
		declarative.Text("view", dirtyViews[p.view].label),
		declarative.Text("tree", p.one.ID),
		declarative.Flag("away", p.away),
		value.Field{Name: "inOne", Value: value.ObjectOf(p.oneHost.Keep(s)...)},
	)
}

func (p *Dirty) Resume(raw json.RawMessage, s page.Snapshot) {
	p.init()
	var k struct {
		View  string          `json:"view"`
		Tree  string          `json:"tree"`
		Away  bool            `json:"away"`
		InOne json.RawMessage `json:"inOne"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, v := range dirtyViews {
		if v.label == k.View {
			p.view = i
		}
	}
	p.back = slices.Clone(raw)
	if p.loaded {
		p.applyResume(s)
	}
}

func (p *Dirty) applyResume(s page.Snapshot) {
	if len(p.back) == 0 {
		return
	}
	raw := p.back
	p.back = nil
	var k struct {
		Tree  string          `json:"tree"`
		Away  bool            `json:"away"`
		InOne json.RawMessage `json:"inOne"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.host.Resume(raw, s)
	if slices.ContainsFunc(p.board.Trees, func(t domain.DirtyTree) bool { return t.WorktreeID == k.Tree }) {
		p.openTree(k.Tree, "", s)
		p.away = k.Away
		p.oneHost.Resume(k.InOne, s)
	}
}

func (p *Dirty) doCommon(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ReadingBoards:
		p.wake = time.Time{}
		return nil, true
	case page.ShowDirty:
		p.wake, p.loaded, p.problem = s.Now().Add(refreshEvery), true, ""
		if in.Err != nil {
			p.problem = in.Err.Error()
			return nil, true
		}
		p.board = in.Board
		p.host.Refresh(s)
		if p.want.Source.ID != "" {
			p.back = nil
			p.seek(s)
		} else if len(p.back) > 0 {
			p.applyResume(s)
		}
		return nil, true
	case page.ShowDiff:
		if in.Worktree == p.one.ID {
			p.diff.Show(in.Diff, in.Err)
			p.commits = in.Commits
		}
		return nil, true
	case page.OpenFile:
		if p.want = in; p.loaded {
			p.seek(s)
		}
		return nil, true
	case page.Reveal:
		if p.want = (page.OpenFile{Source: domain.FileSource{Kind: domain.FilesDirty, ID: in.Record.ID}}); p.loaded {
			p.seek(s)
		}
		return nil, true
	case page.Command:
		return p.command(in, s)
	}
	return nil, false
}

func (p *Dirty) doAll(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if out, done := p.doCommon(in, s); done {
		return out, true
	}
	switch in := in.(type) {
	case page.Column:
		p.choose(p.view + in.Step)
		return nil, true
	case page.Click:
		if in.Kind == "tab" {
			p.choose(tabIndex(in))
			return nil, true
		}
		return nil, in.Kind != "row"
	case page.JumpRoot:
		rows := p.allRows(s, p.view)
		if i, ok := p.host.Current(); ok && len(rows) > 0 {
			step := 1
			if in.Delta < 0 {
				step = -1
			}
			for j := i + step; j >= 0 && j < len(rows); j += step {
				if j == 0 || rows[j].line != nil {
					p.host.Focus(rows[j].key)
					break
				}
			}
		}
		return nil, true
	}
	return nil, false
}

func (p *Dirty) doOne(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if out, done := p.doCommon(in, s); done {
		return out, true
	}
	switch in := in.(type) {
	case page.Column:
		return nil, true
	case page.Wheel:
		if in.ID == "diff" {
			p.diff.Scroll(in.Delta)
			return nil, true
		}
	case page.Click:
		return nil, in.Kind != "row"
	}
	return nil, false
}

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
		if t, ok := p.here(s); ok {
			return dirtyLinks(t).open(in.Name), true
		}
		return nil, true
	case "open":
		if !p.alone() {
			p.enter(s)
		}
		return nil, true
	case filelist.CopyPath, filelist.CopyPaths, filelist.GoToAgent, filelist.GoToWorktree:
		return p.fileCommand(in.Name, s), true
	}
	return nil, false
}

func (p *Dirty) fileCommand(cmd string, s page.Snapshot) []page.Effect {
	if p.alone() {
		rows := p.oneRows(s)
		i, ok := p.oneHost.Current()
		if !ok || i >= len(rows) {
			return nil
		}
		if cmd == filelist.CopyPaths {
			return filelist.Act(cmd, rows[i].Source(), domain.ChangedFile{}, filelist.Paths(rows))
		}
		if f, ok := rows[i].File(); ok {
			return filelist.Act(cmd, rows[i].Source(), f, nil)
		}
		return nil
	}
	rows := p.allRows(s, p.view)
	i, ok := p.host.Current()
	if !ok || i >= len(rows) {
		return nil
	}
	if cmd == filelist.CopyPaths {
		frows := make([]filelist.Row, len(rows))
		for j, dr := range rows {
			frows[j] = dr.row
		}
		return filelist.Act(cmd, rows[i].row.Source(), domain.ChangedFile{}, filelist.Paths(frows))
	}
	if f, ok := rows[i].row.File(); ok {
		return filelist.Act(cmd, rows[i].row.Source(), f, nil)
	}
	return nil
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
	p.host.Reset()
}

func (p *Dirty) enter(s page.Snapshot) {
	t, ok := p.here(s)
	if !ok {
		return
	}
	path := ""
	rows := p.allRows(s, p.view)
	if i, ok := p.host.Current(); ok && i < len(rows) {
		if f, ok := rows[i].row.File(); ok {
			path = f.Path
		}
	}
	p.openTree(t.WorktreeID, path, s)
}

func (p *Dirty) openTree(id, path string, s page.Snapshot) {
	p.one, p.away, p.commits = domain.FileSource{Kind: domain.FilesDirty, ID: id}, false, nil
	if t, ok := p.tree(); ok && t.List.Source.ID != "" {
		p.one = t.List.Source
	}
	p.oneHost.Reset()
	p.oneHost.Refresh(s)
	if path != "" {
		p.oneHost.Focus(p.one.Name() + "\x00" + path)
	}
}

func (p *Dirty) leave(s page.Snapshot) {
	f, hasFile := p.currentFile(s)
	from := p.one
	p.one, p.away = domain.FileSource{}, false
	p.host.Refresh(s)
	if hasFile {
		p.host.Focus(from.Name() + "\x00" + f.Path)
	}
}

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

func (p *Dirty) trouble() string {
	switch {
	case p.problem != "":
		return "Could not read the worktrees: " + p.problem
	case !p.loaded:
		return "Reading the worktrees…"
	}
	return ""
}

func (p *Dirty) nothing() string {
	if p.view > 0 {
		return "No file here. tab shows the next view."
	}
	return "Nothing is dirty in " + count(p.board.Looked, "worktree") + "."
}
