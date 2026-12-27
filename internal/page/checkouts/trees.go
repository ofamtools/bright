package checkouts

import (
	"fmt"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

// treeViews are the questions that the Worktrees page answers with one key.
var treeViews = []struct {
	label string
	keep  func(t domain.WorkTree) bool
}{
	{"All", func(domain.WorkTree) bool { return true }},
	{"Needs merging", needsMerging},
	{"Merged, still on disk", stillOnDisk},
	{"No task", func(t domain.WorkTree) bool { return !t.Main && !t.Removed && t.TaskID == "" }},
	{"Uncommitted", func(t domain.WorkTree) bool { return t.Edits != 0 }},
	{"Working now", func(t domain.WorkTree) bool { return len(t.Panes) > 0 }},
}

func needsMerging(t domain.WorkTree) bool { return t.Done && !t.Merged && !t.Removed && !t.Main }
func stillOnDisk(t domain.WorkTree) bool  { return t.Merged && !t.Removed && !t.Main }

// Trees is the Worktrees page: one line for each worktree.
type Trees struct {
	src    source
	cursor list.List
	view   int
	all    bool      // also the worktrees that were removed longer ago
	want   string    // the worktree that enter went to, until its line is read
	back   list.Kept // where the cursor was before an update, until the lines are read
	w, h   int
}

// WakeAt asks for a redraw when the list is due again.
func (p *Trees) WakeAt() time.Time { return p.src.wakeAt() }

func (p *Trees) shown(s page.Snapshot) []domain.WorkTree {
	now := s.Now()
	return slices.DeleteFunc(p.src.trees(), func(t domain.WorkTree) bool {
		return t.Removed && !p.all && !t.Fresh(now) || !treeMatches(s, t)
	})
}

func (p *Trees) rows(s page.Snapshot) []domain.WorkTree {
	return slices.DeleteFunc(p.shown(s), func(t domain.WorkTree) bool { return !treeViews[p.view].keep(t) })
}

func (p *Trees) Facts(s page.Snapshot) page.Facts {
	rows := p.rows(s)
	n := len(rows)
	top, bottom := p.cursor.ViewRange(n)
	f := page.Facts{
		ModeFor: "*",
		Cursor:  page.Cursor{At: p.cursor.At(n), Size: n, Chrome: 8, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true},
		Badge:   page.Badge{Text: "⑂ Worktrees", Color: "cyan"},
		Extra:   wanted(p.src.extra(), domain.Ref{Kind: "worktree", ID: p.want}),
	}
	if n > 0 {
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "worktree", ID: rows[p.cursor.At(n)].ID})
	}
	return f
}

func (p *Trees) Do(in page.Intent, s page.Snapshot) []page.Effect {
	rows := p.rows(s)
	n := len(rows)
	switch in := in.(type) {
	case page.ReadingBoards:
		p.src.reading()
	case page.ShowRepos:
		p.src.show(in, s.Now())
		p.stayOn(rows, s)
		p.goBack(s)
		lost := p.seek(s)
		if lay, ok := layoutFor(p.w, p.h); ok {
			p.cursor.SettleWithScrolloff(len(p.rows(s)), lay.rows, p.cursor.Scrolloff())
		}
		return afterRead(lost)
	case page.Reveal:
		p.want = in.Record.ID
		p.seek(s)
	case page.Select:
		p.want, p.back = "", list.Kept{}
		p.cursor.Select(in.Index, n)
	case page.Column:
		p.choose(p.view + in.Step)
	case page.JumpRoot:
		p.cursor.Select(list.JumpRootIndex(p.cursor.At(n), n, in.Delta, func(i int) bool {
			return i == 0 || rows[i].RepoID != rows[i-1].RepoID || rows[i].Removed != rows[i-1].Removed
		}), n)
	case page.Click:
		switch in.Kind {
		case "tab":
			p.choose(in.Index)
		case "row":
			p.cursor.Select(in.Index, n)
			if in.Double {
				return p.command("open", rows, s)
			}
		}
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.cursor.SetScrolloff(in.Scrolloff)
	case page.Command:
		return p.command(in.Name, rows, s)
	}
	if lay, ok := layoutFor(p.w, p.h); ok {
		p.cursor.SettleWithScrolloff(len(p.rows(s)), lay.rows, p.cursor.Scrolloff())
	}
	return nil
}

func (p *Trees) choose(view int) {
	p.view = (view + len(treeViews)) % len(treeViews)
	p.cursor.Reset()
}

// stayOn keeps the cursor on its worktree when lines come and go above it.
func (p *Trees) stayOn(old []domain.WorkTree, s page.Snapshot) {
	if len(old) == 0 {
		return
	}
	id, rows := old[p.cursor.At(len(old))].ID, p.rows(s)
	if i := slices.IndexFunc(rows, func(t domain.WorkTree) bool { return t.ID == id }); i >= 0 {
		p.cursor.Select(i, len(rows))
	}
}

func (p *Trees) command(name string, rows []domain.WorkTree, s page.Snapshot) []page.Effect {
	switch name {
	case "refresh":
		p.src.reread(s.Now())
		return []page.Effect{page.Status{Text: "Reading the worktrees again"}}
	case "all_removed":
		p.all = !p.all
		p.stayOn(rows, s)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	return treeLinks(rows[p.cursor.At(len(rows))]).open(name)
}

func treeColumns(x, w int) columns {
	name, lanes, agent := 20, 8, 12
	switch {
	case w >= 150:
		name, lanes, agent = 32, 11, 22
	case w >= 130:
		name, lanes, agent = 24, 11, 18
	}
	return list.FitColumns(x, w, []column{
		{ID: "tree", Head: "WORKTREE", W: name},
		{ID: "repo", Head: "REPO", W: 11, Need: 74},
		{ID: "task", Head: "TASK"},
		{ID: "lanes", Head: "LANES", W: lanes, Need: 110},
		{ID: "agent", Head: "AGENT", W: agent, Need: 90},
		{ID: "ahead", Head: "AHEAD", W: 5, Need: 100, Right: true},
		{ID: "edits", Head: "EDITS", W: 5, Need: 60, Right: true},
		{ID: "done", Head: "DONE", W: 4},
		{ID: "merged", Head: "MERGED", W: 9},
		{ID: "age", Head: "AGE", W: 4, Need: 54},
	})
}

func (p *Trees) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay, ok := layoutFor(r.W, r.H)
	if !ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Worktrees needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	f := frameFor(c, lay)
	all := p.shown(s)
	x := f.title(c, "Worktrees")
	for i, v := range treeViews {
		n := 0
		for _, t := range all {
			if v.keep(t) {
				n++
			}
		}
		x = f.chip(c, x, fmt.Sprintf("%s %d", v.label, n), i, i == p.view)
	}
	f.note(c, p.summary(s))
	rows := p.rows(s)
	if len(rows) == 0 {
		f.empty(c, s, p.src.trouble(), "No worktree here. tab shows the next view.")
		return
	}
	cols := f.heads(c, treeColumns)
	cur, top := p.cursor.At(len(rows)), p.cursor.Top()
	drawn := min(lay.rows, len(rows)-top)
	for i := top; i < top+drawn; i++ {
		rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: rows[i].ID})
		row := f.row(c, s, i-top, rec, s.ProjectMark(rec), i, i == cur && c.Live)
		row.tree(cols, rows[i], s)
	}
	f.scroll(c, top, drawn, len(rows))
	if lay.detail > 0 {
		d := f.detail(c)
		d.tree(s, rows[cur])
		d.hint("enter worktree · a agent · t task · v lane · tab view · o all removed · / search · r reread")
	}
}

// summary is what is left to do, in one line.
func (p *Trees) summary(s page.Snapshot) string {
	if p.src.trouble() != "" {
		return ""
	}
	disk, merge, stale, gone, old := 0, 0, 0, 0, 0
	now := s.Now()
	for _, t := range p.src.trees() {
		switch {
		case t.Removed:
			gone++
			if !t.Fresh(now) {
				old++
			}
			continue
		case needsMerging(t):
			merge++
		case stillOnDisk(t):
			stale++
		}
		disk++
	}
	text := fmt.Sprintf("%s on disk · %d done and waiting for a merge · %d merged and still on disk", count(disk, "worktree"), merge, stale)
	switch {
	case p.all && old > 0:
		text += "  ·  o hides the older removed ones"
	case old > 0:
		text += fmt.Sprintf("  ·  o shows all %d removed", gone)
	}
	return text
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// main says of the main folder what it is, or what keeps it behind.
func (r row) main(col column, t domain.WorkTree) {
	fg := r.pal.Muted
	if t.NotMovedOn != "" {
		fg = r.pal.Orange
	}
	r.cell(col, t.MainText(), fg)
}

// tree draws one worktree. Done and merged are two marks in two columns.
func (r row) tree(cols columns, t domain.WorkTree, s page.Snapshot) {
	pal := r.pal
	name, dim := pal.Text, pal.TextDim
	if t.Removed {
		name, dim = pal.Muted, pal.Muted
	}
	if col := cols.Of("tree"); t.Removed && col.W >= 20 {
		r.text(col.X, col.W-10, t.Branch, r.name(name), 0)
		r.text(col.X+col.W-9, 9, "· removed", pal.Muted, 0)
	} else {
		fg, attr := render.StarredText(r.starred, r.name(name), r.attr(), pal)
		endX := page.DrawRightDots(r.screen, col.X+10, col.X+col.W, r.y, r.rec, r.bg, pal, s)
		r.text(col.X, max(4, endX-col.X), t.Branch, fg, attr)
	}
	r.cell(cols.Of("repo"), t.Repo, dim)
	switch col := cols.Of("task"); {
	case t.Main:
		r.main(col, t)
	case t.TaskID != "":
		r.cell(col, s.TaskTitle(t.TaskID), dim)
	case t.Removed:
		r.cell(col, "no task", pal.Muted)
	default:
		r.badge(col, "NO TASK", pal.Bg, pal.NoProject)
	}
	r.bar(cols.Of("lanes"), laneStates(t.Lanes))
	r.agents(cols.Of("agent"), t.Panes)
	if t.Ahead > 0 && !t.Main {
		r.cell(cols.Of("ahead"), fmt.Sprintf("↑%d", t.Ahead), pal.Cyan)
	} else if t.Main && t.Behind > 0 {
		r.cell(cols.Of("ahead"), fmt.Sprintf("↓%d", t.Behind), pal.Muted)
	}
	if t.Edits != 0 {
		text := "~"
		if t.Edits > 0 {
			text = fmt.Sprintf("~%d", t.Edits)
		}
		r.cell(cols.Of("edits"), text, pal.Amber)
	}
	r.cell(cols.Of("age"), domain.AgeSince(t.Since, s.Now()), dim)
	if t.Main {
		return
	}
	if t.Done {
		r.cell(cols.Of("done"), "✔", pal.Emerald)
	} else {
		r.cell(cols.Of("done"), "○", pal.Muted)
	}
	switch col := cols.Of("merged"); {
	case t.Merged:
		r.cell(col, "◆ "+mergedInto(t), pal.Teal)
	case t.Done && !t.Removed:
		r.cell(col, "◇ waiting", pal.Amber)
	default:
		r.cell(col, "◇", pal.Muted)
	}
}

func laneStates(lanes []domain.WorkLane) []string {
	out := make([]string, len(lanes))
	for i, l := range lanes {
		out[i] = l.Status
	}
	return out
}

var bold = vt.AttrBold
