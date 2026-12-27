package checkouts

import (
	"fmt"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/vt"
)

// line is one row of the Repos page: a repo, or one of its worktrees below it.
type line struct {
	repo domain.WorkRepo
	tree *domain.WorkTree // nil on the row of the repo itself
	last bool             // the last worktree of its repo
}

func refOf(l line) domain.Ref {
	if l.tree != nil {
		return domain.Ref{Kind: "worktree", ID: l.tree.ID}
	}
	return domain.Ref{Kind: "repo", ID: l.repo.ID}
}

func linksOf(l line) links {
	if l.tree != nil {
		return treeLinks(*l.tree)
	}
	return links{ref: refOf(l), panes: l.repo.Panes(), lanes: l.repo.Lanes, tasks: l.repo.Tasks}
}

// Repos is the Repos page: an outline of repos with their worktrees.
type Repos struct {
	src    source
	cursor list.List
	folded map[string]bool
	all    bool       // also the worktrees that were removed longer ago
	want   domain.Ref // the repo or worktree that enter went to, until its line is read
	back   list.Kept  // where the cursor was before an update, until the lines are read
	w, h   int
}

// WakeAt asks for a redraw when the list is due again.
func (p *Repos) WakeAt() time.Time { return p.src.wakeAt() }

func (p *Repos) rows(s page.Snapshot) []line {
	now := s.Now()
	var out []line
	for _, repo := range p.src.all() {
		var kids []line
		for _, t := range repo.Trees {
			if (p.all || !t.Removed || t.Fresh(now)) && treeMatches(s, t) {
				kids = append(kids, line{repo: repo, tree: &t})
			}
		}
		if len(kids) == 0 && !searchbox.Shared(s, repo.Name, repo.Path) {
			continue
		}
		out = append(out, line{repo: repo})
		if len(kids) > 0 && !p.folded[repo.ID] {
			kids[len(kids)-1].last = true
			out = append(out, kids...)
		}
	}
	return out
}

func (p *Repos) Facts(s page.Snapshot) page.Facts {
	rows := p.rows(s)
	n := len(rows)
	top, bottom := p.cursor.ViewRange(n)
	f := page.Facts{
		ModeFor: "*",
		Cursor:  page.Cursor{At: p.cursor.At(n), Size: n, Chrome: 8, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true},
		Badge:   page.Badge{Text: "⑂ Repos", Color: "cyan"},
		Extra:   wanted(p.src.extra(), p.want),
	}
	if n > 0 {
		f.Focused, f.HasFocused = s.Record(refOf(rows[p.cursor.At(n)]))
	}
	return f
}

func (p *Repos) Do(in page.Intent, s page.Snapshot) []page.Effect {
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
		p.settle(p.rows(s))
		return afterRead(lost)
	case page.Reveal:
		p.want = in.Record.Ref()
		p.seek(s)
	case page.Select:
		p.want, p.back = domain.Ref{}, list.Kept{}
		p.cursor.Select(in.Index, n)
	case page.Column:
		p.fold(rows, in.Step > 0, s)
	case page.JumpRoot:
		p.jump(rows, in.Delta)
	case page.Click:
		if in.Kind == "row" {
			p.cursor.Select(in.Index, n)
			if in.Double {
				return p.command(page.Command{Name: "open"}, rows, s)
			}
		}
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.cursor.SetScrolloff(in.Scrolloff)
	case page.Command:
		return p.command(in, rows, s)
	}
	p.settle(p.rows(s))
	return nil
}

func (p *Repos) settle(rows []line) {
	if lay, ok := layoutFor(p.w, p.h); ok {
		p.cursor.SettleHeightsWithScrolloff(len(rows), lay.rows, p.cursor.Scrolloff(), func(i int, first bool) int { return lineHeight(rows, i, first) })
	}
}

// lineHeight is one line, and one more for the blank line above a repo.
func lineHeight(rows []line, i int, first bool) int {
	if !first && i > 0 && i < len(rows) && rows[i].tree == nil {
		return 2
	}
	return 1
}

func (p *Repos) jump(rows []line, delta int) {
	p.cursor.Select(list.JumpRootIndex(p.cursor.At(len(rows)), len(rows), delta, func(i int) bool { return rows[i].tree == nil }), len(rows))
}

func (p *Repos) stayOn(old []line, s page.Snapshot) {
	if len(old) > 0 {
		p.goTo(refOf(old[p.cursor.At(len(old))]), s)
	}
}

func (p *Repos) goTo(ref domain.Ref, s page.Snapshot) {
	rows := p.rows(s)
	if i := slices.IndexFunc(rows, func(l line) bool { return refOf(l) == ref }); i >= 0 {
		p.cursor.Select(i, len(rows))
	}
	p.settle(rows)
}

// fold is h and l: h goes to the repo and folds it, l unfolds it and then goes into it.
func (p *Repos) fold(rows []line, open bool, s page.Snapshot) {
	if len(rows) == 0 {
		return
	}
	at := p.cursor.At(len(rows))
	on := rows[at]
	switch {
	case !open && on.tree == nil:
		p.folded[on.repo.ID] = true
	case !open:
		p.goTo(domain.Ref{Kind: "repo", ID: on.repo.ID}, s)
	case p.folded[on.repo.ID]:
		p.folded[on.repo.ID] = false
	case on.tree == nil && at+1 < len(rows) && rows[at+1].tree != nil:
		p.cursor.Select(at+1, len(rows))
	}
}

func (p *Repos) command(in page.Command, rows []line, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "refresh":
		p.src.reread(s.Now())
		return []page.Effect{page.Status{Text: "Reading the repos again"}}
	case "all_removed":
		p.all = !p.all
		p.stayOn(rows, s)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	on := rows[p.cursor.At(len(rows))]
	switch in.Name {
	case "repo":
		p.jump(rows, in.N)
		p.settle(rows)
		return nil
	case "fold":
		p.folded[on.repo.ID] = !p.folded[on.repo.ID]
		p.goTo(domain.Ref{Kind: "repo", ID: on.repo.ID}, s)
		return nil
	}
	return linksOf(on).open(in.Name)
}

func repoColumns(x, w int) columns {
	turn, trees := 14, 22
	if w >= 130 {
		turn, trees = 26, 24
	}
	return list.FitColumns(x, w, []column{
		{ID: "name", Head: "REPO · WORKTREE"},
		{ID: "project", Head: "PROJECT", W: 12, Need: 110},
		{ID: "branch", Head: "DEFAULT", W: 8, Need: 98},
		{ID: "turn", Head: "RELEASE TURN", W: turn, Need: 60},
		{ID: "trees", Head: "WORKTREES", W: trees, Need: 84},
		{ID: "agents", Head: "AGENTS", W: 6, Right: true},
		{ID: "lanes", Head: "LANES", W: 5, Need: 50, Right: true},
		{ID: "tasks", Head: "TASKS", W: 5, Need: 66, Right: true},
	})
}

func (p *Repos) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay, ok := layoutFor(r.W, r.H)
	if !ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Repos needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	f := frameFor(c, lay)
	c.Screen.DrawTruncated(f.title(c, "Repos"), r.Y+1, r.W-6, p.summary(), pal.Muted, pal.Bg, 0)
	rows := p.rows(s)
	if len(rows) == 0 {
		f.empty(c, s, p.src.trouble(), "Bright knows no repo yet. It learns one when an agent works in it.")
		return
	}
	cols := f.heads(c, repoColumns)
	cur, top := p.cursor.At(len(rows)), p.cursor.Top()
	y, drawn := 0, 0
	for i := top; i < len(rows); i++ {
		y += lineHeight(rows, i, i == top) - 1
		if y >= lay.rows {
			break
		}
		rec, _ := s.Record(refOf(rows[i]))
		mark := s.ProjectMark(rec)
		row := f.row(c, s, y, rec, mark, i, i == cur && c.Live)
		if t := rows[i].tree; t != nil {
			row.child(cols, *t, rows[i].last, s)
		} else {
			row.repo(cols, rows[i].repo, mark, p.folded[rows[i].repo.ID], s)
		}
		y++
		drawn++
	}
	f.scroll(c, top, drawn, len(rows))
	if lay.detail > 0 {
		d := f.detail(c)
		if t := rows[cur].tree; t != nil {
			d.tree(s, *t)
		} else {
			d.repo(s, rows[cur].repo)
		}
		d.hint("enter record · a agent · t task · v lane · tab repo · space h l fold · o all removed · / search · r reread")
	}
}

func (p *Repos) summary() string {
	if p.src.trouble() != "" {
		return ""
	}
	agents, trees := 0, 0
	for _, repo := range p.src.all() {
		agents += len(repo.Panes())
		for _, t := range repo.Trees {
			if !t.Removed {
				trees++
			}
		}
	}
	return count(len(p.src.all()), "repo") + " · " + count(trees, "worktree") + " on disk · " + count(agents, "agent") + " at work"
}

func (r row) repo(cols columns, repo domain.WorkRepo, mark page.ProjectMark, folded bool, s page.Snapshot) {
	now := s.Now()
	pal, name := r.pal, cols.Of("name")
	fold := "▾ "
	if folded {
		fold = "▸ "
	}
	fg, _ := render.StarredText(r.starred, r.name(pal.Text), 0, pal)
	nameEnd := page.DrawRightDots(r.screen, name.X+12, name.X+name.W, r.y, r.rec, r.bg, pal, s)
	x := r.text(name.X, 2, fold, pal.TextDim, 0)
	x = r.text(x, max(4, nameEnd-x), repo.Name, fg, bold) + 2
	if room := nameEnd - x; room > 12 {
		r.text(x, room, domain.ShortCwd(repo.Path), pal.Muted, 0)
	}
	if mark.Title != "" {
		r.cell(cols.Of("project"), mark.Title, mark.Color)
	}
	r.cell(cols.Of("branch"), "⑂ "+repo.Branch, pal.TextDim)
	if turn := repo.Release; turn.Held() {
		col := pal.Emerald
		if turn.Freeable(now) {
			col = pal.Orange
		}
		r.cell(cols.Of("turn"), domain.AgeSince(turn.Since, now)+" "+turn.Pane, col)
	} else {
		r.cell(cols.Of("turn"), "free", pal.Muted)
	}
	var states []string
	for _, t := range repo.Trees {
		if !t.Removed && !t.Main {
			states = append(states, t.State())
		}
	}
	r.bar(cols.Of("trees"), states)
	number := func(id string, n int) {
		fg := pal.TextDim
		if n == 0 {
			fg = pal.Muted
		}
		r.cell(cols.Of(id), fmt.Sprint(n), fg)
	}
	number("agents", len(repo.Panes()))
	number("lanes", len(repo.Lanes))
	number("tasks", len(repo.Tasks))
}

func (r row) child(cols columns, t domain.WorkTree, last bool, s page.Snapshot) {
	pal, name := r.pal, cols.Of("name")
	branch := "├ "
	if last {
		branch = "└ "
	}
	x := r.text(name.X+1, 2, branch, pal.Border, 0)
	x = r.mark(x, t.State())
	fg := pal.TextDim
	if t.Removed {
		fg = pal.Muted
	}
	// With room to spare, what the worktree is for sits on a second edge.
	if at := name.X + 38; name.W >= 64 {
		r.text(x, at-x-2, t.Branch, r.name(fg), 0)
		rest := column{X: at, W: name.X + name.W - at}
		switch {
		case t.Main:
			r.main(rest, t)
		case t.TaskID != "":
			r.cell(rest, s.TaskTitle(t.TaskID), pal.Muted)
		case !t.Removed:
			r.badge(rest, "NO TASK", pal.Bg, pal.NoProject)
		}
	} else {
		r.text(x, name.X+name.W-x, t.Branch, r.name(fg), 0)
	}
	if t.Ahead > 0 && !t.Main {
		r.cell(cols.Of("branch"), fmt.Sprintf("↑%d", t.Ahead), pal.Cyan)
	} else if t.Main && t.Behind > 0 {
		r.cell(cols.Of("branch"), fmt.Sprintf("↓%d", t.Behind), pal.Muted)
	}
	if t.Merged {
		r.cell(cols.Of("turn"), "◆ "+mergedInto(t), pal.Teal)
	}
	if col := cols.Of("trees"); col.W > 0 {
		x, end := col.X, col.X+col.W
		say := func(text string, fg vt.Color) { x = r.text(x, end-x, text, fg, 0) + 2 }
		if t.Done && !t.Main {
			say("✔ done", pal.Emerald)
		}
		switch {
		case t.Removed:
			say("removed", pal.Muted)
		case t.Main:
		case t.Merged:
			say("still on disk", pal.Amber)
		case t.Done:
			say("◇ not merged", pal.Amber)
		}
	}
	if n := len(t.Panes); n > 0 {
		r.cell(cols.Of("agents"), fmt.Sprint(n), pal.Cyan)
	}
	if n := len(t.Lanes); n > 0 {
		r.cell(cols.Of("lanes"), fmt.Sprint(n), pal.Muted)
	}
}
