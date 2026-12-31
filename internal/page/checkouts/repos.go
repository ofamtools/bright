package checkouts

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

type line struct {
	repo domain.WorkRepo
	tree *domain.WorkTree
	last bool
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
	host   *declarative.Host
	src    source
	folded map[string]bool
	all    bool
	want   domain.Ref
	back   json.RawMessage
	tabbed bool
	pal    render.Palette
	ruler  *render.Screen
}

func (p *Repos) init() {
	if p.folded == nil {
		p.folded = map[string]bool{}
	}
	if p.host != nil {
		return
	}
	p.pal = render.DefaultPalette()
	p.ruler = render.NewScreen(1, 1)
	p.host = declarative.New(declarative.Spec{
		View: viewParts["repos"], Arrange: presenter.NewList,
		Gap: 1, MinW: minW, MinH: minH, Chrome: 8, Margin: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots": func(at declarative.Place) {
				rec := p.host.Record(at.Line)
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+12, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"detailDots": func(at declarative.Place) {
				if rec := p.host.Facts(at.Snapshot).Focused; rec.ID != "" {
					dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, rec, at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
		},
	})
}

func (p *Repos) WakeAt() time.Time { return p.src.wakeAt() }

func (p *Repos) rows(s page.Snapshot) []line {
	now := s.Now()
	var out []line
	for _, repo := range p.src.all() {
		var kids []line
		for _, t := range repo.Trees {
			if (p.all || !t.Removed || t.Fresh(now)) && treeMatches(s, t) {
				tCopy := t
				kids = append(kids, line{repo: repo, tree: &tCopy})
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
	p.init()
	f := p.host.Facts(s)
	f.ModeFor, f.NewKind = "*", "repo"
	f.Badge = page.Badge{Text: "⑂ Repos", Color: "cyan"}
	f.Extra = wanted(p.src.extra(), p.want)
	return f
}

func (p *Repos) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.init()
	return p.host.Do(in, s)
}

func (p *Repos) Draw(c page.Canvas, s page.Snapshot) {
	p.init()
	p.tabbed, p.pal = c.Tabbed, c.Palette
	p.host.Draw(c, s)
}

func (p *Repos) Keep(s page.Snapshot) any {
	p.init()
	if !p.src.read() && len(p.back) > 0 {
		var raw any
		if json.Unmarshal(p.back, &raw) == nil {
			return raw
		}
	}
	var folded []value.Field
	for k, v := range p.folded {
		if v {
			folded = append(folded, declarative.Flag(k, true))
		}
	}
	own := []value.Field{declarative.Flag("all", p.all)}
	if len(folded) > 0 {
		own = append(own, value.Field{Name: "folded", Value: value.ObjectOf(folded...)})
	}
	return p.host.Keep(s, own...)
}

func (p *Repos) Resume(raw json.RawMessage, s page.Snapshot) {
	p.init()
	var k struct {
		All    bool            `json:"all"`
		Folded map[string]bool `json:"folded"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.folded, k.Folded)
	p.all, p.back = k.All, slices.Clone(raw)
	if p.src.read() {
		p.host.Resume(raw, s)
		p.back = nil
	}
}

func (p *Repos) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ReadingBoards:
		p.src.reading()
		return nil, true
	case page.ShowRepos:
		p.src.show(in, s.Now())
		p.host.Refresh(s)
		if len(p.back) > 0 && p.src.read() {
			p.host.Resume(p.back, s)
			p.back = nil
		}
		return afterRead(p.seek(s)), true
	case page.Reveal:
		p.want = in.Record.Ref()
		p.seek(s)
		return nil, true
	case page.Select:
		p.want, p.back = domain.Ref{}, nil
		return nil, false
	case page.Column:
		p.fold(in.Step > 0, s)
		return nil, true
	case page.Click:
		return nil, in.Kind != "row"
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Repos) fold(open bool, s page.Snapshot) {
	rows := p.rows(s)
	at, ok := p.host.Current()
	if !ok || at >= len(rows) {
		return
	}
	on := rows[at]
	switch {
	case !open && on.tree == nil:
		p.folded[on.repo.ID] = true
	case !open:
		p.host.Focus(domain.Ref{Kind: "repo", ID: on.repo.ID}.String())
	case p.folded[on.repo.ID]:
		p.folded[on.repo.ID] = false
	case on.tree == nil && at+1 < len(rows) && rows[at+1].tree != nil:
		p.host.Focus(refOf(rows[at+1]).String())
	}
}

func (p *Repos) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "refresh":
		p.src.reread(s.Now())
		return []page.Effect{page.Status{Text: "Reading the repos again"}}
	case "all_removed":
		p.all = !p.all
		return nil
	}
	rows := p.rows(s)
	at, ok := p.host.Current()
	if !ok || at >= len(rows) {
		return nil
	}
	on := rows[at]
	switch in.Name {
	case "repo":
		p.host.Do(page.JumpRoot{Delta: in.N}, s)
		return nil
	case "fold":
		p.folded[on.repo.ID] = !p.folded[on.repo.ID]
		p.host.Refresh(s)
		p.host.Focus(domain.Ref{Kind: "repo", ID: on.repo.ID}.String())
		return nil
	}
	return linksOf(on).open(in.Name)
}

func (p *Repos) read(s page.Snapshot) declarative.Reading {
	rows := p.rows(s)
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s, rows) }}
	for _, l := range rows {
		l := l
		ref := refOf(l)
		rec, _ := s.Record(ref)
		out.Lines = append(out.Lines, declarative.Line{
			Key: ref.String(), Section: l.repo.ID, Record: rec,
			Values: func() []value.Field { return p.rowValues(s, l, rec) },
		})
	}
	return out
}

func (p *Repos) pageValues(s page.Snapshot, rows []line) []value.Field {
	fields := []value.Field{
		declarative.Flag("tabbed", p.tabbed),
		declarative.Text("summary", p.summary()),
		declarative.Text("emptyText", emptyMsg(s, p.src.trouble(), "Mabuchii knows no repo yet. It learns one when an agent works in it.")),
	}
	if at, ok := p.host.Current(); ok && at < len(rows) {
		rk := func(cmd, fb string) string { return page.CommandKey(s, "repos", cmd, 0, fb) }
		hint := page.JoinHints(
			page.Hint("record", "enter"),
			page.Hint("agent", rk("agent", "a")),
			page.Hint("task", rk("task", "t k")),
			page.Hint("lane", rk("lane", "v")),
			page.Hint("repo", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
			page.HintWith(" ", "fold", rk("fold", "space"), "h", "l"),
			page.Hint("all removed", rk("all_removed", "o")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
			page.Hint("reread", rk("refresh", "r")),
		)
		if t := rows[at].tree; t != nil {
			fields = append(fields, treeDetailFields(s, p.pal, *t, hint)...)
		} else {
			fields = append(fields, repoDetailFields(s, p.pal, rows[at].repo, hint)...)
		}
	}
	return fields
}

func (p *Repos) rowValues(s page.Snapshot, l line, rec domain.Record) []value.Field {
	w, _ := p.host.Size()
	innerW := max(0, w-10)
	mark := s.ProjectMark(rec)
	starred := rec.ID != "" && s.Starred(rec)
	base := []value.Field{
		declarative.Flag("starred", starred),
		declarative.Toned("strip", "▎ ", stripToken(mark, p.pal)),
		declarative.Flag("isRepo", l.tree == nil),
	}
	if l.tree == nil {
		return append(base, p.repoValues(s, l.repo, rec, mark, starred, innerW)...)
	}
	return append(base, p.childValues(s, *l.tree, l.last)...)
}

func (p *Repos) repoValues(s page.Snapshot, repo domain.WorkRepo, rec domain.Record, mark page.ProjectMark, starred bool, innerW int) []value.Field {
	now := s.Now()
	fold := "▾ "
	if p.folded[repo.ID] {
		fold = "▸ "
	}
	nameTone := "text"
	if starred {
		nameTone = "amber"
	}
	nameWords := []declarative.Word{
		{Text: fold, Tone: "dim", Cut: true},
		{Text: repo.Name, Tone: nameTone, Bold: true},
		{Text: "  " + domain.ShortCwd(repo.Path), Tone: "muted"},
	}
	proj := declarative.Text("project", "")
	if mark.Title != "" {
		proj = declarative.Toned("project", mark.Title, colorToken(mark.Color, p.pal))
	}
	turn := declarative.Toned("turn", "free", "muted")
	if t := repo.Release; t.Held() {
		tone := "emerald"
		if t.Freeable(now) {
			tone = "orange"
		}
		turn = declarative.Toned("turn", domain.AgeSince(t.Since, now)+" "+t.Pane, tone)
	}
	var states []string
	for _, t := range repo.Trees {
		if !t.Removed && !t.Main {
			states = append(states, t.State())
		}
	}
	treesW := 22
	if innerW >= 130 {
		treesW = 24
	}
	num := func(name string, n, width int) value.Field {
		tone := "dim"
		if n == 0 {
			tone = "muted"
		}
		return declarative.Toned(name, rightPad(fmt.Sprint(n), width), tone)
	}
	nameW := max(20, innerW-40)
	end := page.DrawRightDots(p.ruler, 12, nameW, -1, rec, 0, render.Palette{}, s)
	return []value.Field{
		declarative.Words("name", nameWords...),
		{Name: "dotsW", Value: value.IntOf(max(0, nameW-end))},
		proj,
		declarative.Toned("branch", "⑂ "+repo.Branch, "dim"),
		turn,
		segmentWords("trees", states, treesW),
		num("agents", len(repo.Panes()), 6),
		num("lanes", len(repo.Lanes), 5),
		num("tasks", len(repo.Tasks), 5),
	}
}

func (p *Repos) childValues(s page.Snapshot, t domain.WorkTree, last bool) []value.Field {
	arm := " ├ "
	if last {
		arm = " └ "
	}
	fg := "dim"
	if t.Removed {
		fg = "muted"
	}
	name := declarative.Words("name",
		declarative.Word{Text: arm, Tone: "border", Cut: true},
		declarative.Word{Text: statusGlyph(t.State()) + " ", Tone: t.State(), Cut: true},
		declarative.Word{Text: t.Branch, Tone: fg},
	)
	task := declarative.Text("task", "")
	noTaskBadge := false
	switch {
	case t.Main:
		tone := "muted"
		if t.NotMovedOn != "" {
			tone = "orange"
		}
		task = declarative.Toned("task", t.MainText(), tone)
	case t.TaskID != "":
		task = declarative.Toned("task", s.TaskTitle(t.TaskID), "muted")
	case !t.Removed:
		noTaskBadge = true
	}
	branch := declarative.Text("branch", "")
	if t.Ahead > 0 && !t.Main {
		branch = declarative.Toned("branch", fmt.Sprintf("↑%d", t.Ahead), "cyan")
	} else if t.Main && t.Behind > 0 {
		branch = declarative.Toned("branch", fmt.Sprintf("↓%d", t.Behind), "muted")
	}
	turn := declarative.Text("turn", "")
	if t.Merged {
		turn = declarative.Toned("turn", "◆ "+mergedInto(t), "teal")
	}
	var treeWords []declarative.Word
	addWord := func(text, tone string) {
		if len(treeWords) > 0 {
			treeWords = append(treeWords, declarative.Word{Text: "  ", Tone: "dim"})
		}
		treeWords = append(treeWords, declarative.Word{Text: text, Tone: tone})
	}
	if t.Done && !t.Main {
		addWord("✔ done", "emerald")
	}
	switch {
	case t.Removed:
		addWord("removed", "muted")
	case t.Main:
	case t.Merged:
		addWord("still on disk", "amber")
	case t.Done:
		addWord("◇ not merged", "amber")
	}
	agents := declarative.Text("agents", "")
	if n := len(t.Panes); n > 0 {
		agents = declarative.Toned("agents", rightPad(fmt.Sprint(n), 6), "cyan")
	}
	lanes := declarative.Text("lanes", "")
	if n := len(t.Lanes); n > 0 {
		lanes = declarative.Toned("lanes", rightPad(fmt.Sprint(n), 5), "muted")
	}
	return []value.Field{
		name, declarative.Flag("noTaskBadge", noTaskBadge), task,
		declarative.Text("project", ""), branch, turn,
		declarative.Words("trees", treeWords...),
		agents, lanes, declarative.Text("tasks", ""),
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
