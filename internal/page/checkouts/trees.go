package checkouts

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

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
	host   *declarative.Host
	src    source
	view   int
	all    bool
	want   string
	back   json.RawMessage
	tabbed bool
	pal    render.Palette
	ruler  *render.Screen
}

func (p *Trees) init() {
	if p.host != nil {
		return
	}
	p.pal = render.DefaultPalette()
	p.ruler = render.NewScreen(1, 1)
	p.host = declarative.New(declarative.Spec{
		View: viewParts["trees"], Arrange: presenter.NewList,
		MinW: minW, MinH: minH, Chrome: 8, Margin: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots": func(at declarative.Place) {
				rec := p.host.Record(at.Line)
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"detailDots": func(at declarative.Place) {
				if rec := p.host.Facts(at.Snapshot).Focused; rec.ID != "" {
					dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, rec, at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
		},
	})
}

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
	p.init()
	f := p.host.Facts(s)
	f.ModeFor, f.NewKind = "*", "worktree"
	f.Badge = page.Badge{Text: "⑂ Worktrees", Color: "cyan"}
	f.Extra = wanted(p.src.extra(), domain.Ref{Kind: "worktree", ID: p.want})
	f.SetAcross(p.view)
	return f
}

func (p *Trees) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.init()
	return p.host.Do(in, s)
}

func (p *Trees) Draw(c page.Canvas, s page.Snapshot) {
	p.init()
	p.tabbed, p.pal = c.Tabbed, c.Palette
	p.host.Draw(c, s)
}

func (p *Trees) Keep(s page.Snapshot) any {
	p.init()
	if !p.src.read() && len(p.back) > 0 {
		var raw any
		if json.Unmarshal(p.back, &raw) == nil {
			return raw
		}
	}
	return p.host.Keep(s, declarative.Text("view", treeViews[p.view].label), declarative.Flag("all", p.all))
}

func (p *Trees) Resume(raw json.RawMessage, s page.Snapshot) {
	p.init()
	var k struct {
		View string `json:"view"`
		All  bool   `json:"all"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, v := range treeViews {
		if v.label == k.View {
			p.view = i
		}
	}
	p.all, p.back = k.All, slices.Clone(raw)
	if p.src.read() {
		p.host.Resume(raw, s)
		p.back = nil
	}
}

func (p *Trees) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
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
		p.want = in.Record.ID
		p.seek(s)
		return nil, true
	case page.Select:
		p.want, p.back = "", nil
		return nil, false
	case page.Column:
		p.choose(p.view + in.Step)
		return nil, true
	case page.Click:
		if in.Kind == "tab" {
			p.choose(tabIndex(in))
			return nil, true
		}
		return nil, in.Kind != "row"
	case page.Command:
		if in.Name == "view" {
			p.choose(p.view + in.N)
			return nil, true
		}
		return p.command(in.Name, s), true
	}
	return nil, false
}

func (p *Trees) choose(view int) {
	p.view = (view + len(treeViews)) % len(treeViews)
	p.host.Reset()
}

func (p *Trees) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "refresh":
		p.src.reread(s.Now())
		return []page.Effect{page.Status{Text: "Reading the worktrees again"}}
	case "all_removed":
		p.all = !p.all
		return nil
	}
	rows := p.rows(s)
	if i, ok := p.host.Current(); ok && i < len(rows) {
		return treeLinks(rows[i]).open(name)
	}
	return nil
}

func (p *Trees) read(s page.Snapshot) declarative.Reading {
	rows := p.rows(s)
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s, rows) }}
	for _, t := range rows {
		t := t
		rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.ID})
		sec := t.RepoID
		if t.Removed {
			sec += "\x00removed"
		}
		out.Lines = append(out.Lines, declarative.Line{
			Key: t.ID, Section: sec, Record: rec,
			Values: func() []value.Field { return p.rowValues(s, t, rec) },
		})
	}
	return out
}

func (p *Trees) pageValues(s page.Snapshot, rows []domain.WorkTree) []value.Field {
	w, _ := p.host.Size()
	all := p.shown(s)
	labels := make([]string, len(treeViews))
	for i, v := range treeViews {
		n := 0
		for _, t := range all {
			if v.keep(t) {
				n++
			}
		}
		labels[i] = fmt.Sprintf("%s %d", v.label, n)
	}
	startX := 0
	if !p.tabbed {
		startX = len("Worktrees") + 3
	}
	fields := []value.Field{
		declarative.Flag("tabbed", p.tabbed),
		declarative.Text("summary", p.summary(s)),
		declarative.Text("emptyText", emptyMsg(s, p.src.trouble(), "No worktree here. tab shows the next view.")),
	}
	fields = append(fields, chipFields(max(0, w-6), startX, labels, p.view)...)
	if i, ok := p.host.Current(); ok && i < len(rows) {
		wk := func(cmd, fb string) string { return page.CommandKey(s, "worktrees", cmd, 0, fb) }
		hint := page.JoinHints(
			page.Hint("worktree", "enter"),
			page.Hint("agent", wk("agent", "a")),
			page.Hint("task", wk("task", "t k")),
			page.Hint("lane", wk("lane", "v")),
			page.Hint("view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
			page.Hint("all removed", wk("all_removed", "o")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
			page.Hint("reread", wk("refresh", "r")),
		)
		fields = append(fields, treeDetailFields(s, p.pal, rows[i], hint)...)
	}
	return fields
}

func (p *Trees) rowValues(s page.Snapshot, t domain.WorkTree, rec domain.Record) []value.Field {
	w, _ := p.host.Size()
	innerW := max(0, w-10)
	nameW, lanesW, agentW := 20, 8, 12
	switch {
	case innerW >= 150:
		nameW, lanesW, agentW = 32, 11, 22
	case innerW >= 130:
		nameW, lanesW, agentW = 24, 11, 18
	}
	end := page.DrawRightDots(p.ruler, 10, nameW, -1, rec, 0, render.Palette{}, s)
	dim := "dim"
	if t.Removed {
		dim = "muted"
	}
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
		task = declarative.Toned("task", s.TaskTitle(t.TaskID), dim)
	case t.Removed:
		task = declarative.Toned("task", "no task", "muted")
	default:
		noTaskBadge = true
	}
	ahead := declarative.Text("ahead", "")
	if t.Ahead > 0 && !t.Main {
		ahead = declarative.Toned("ahead", rightPad(fmt.Sprintf("↑%d", t.Ahead), 5), "cyan")
	} else if t.Main && t.Behind > 0 {
		ahead = declarative.Toned("ahead", rightPad(fmt.Sprintf("↓%d", t.Behind), 5), "muted")
	}
	edits := ""
	if t.Edits != 0 {
		edits = "~"
		if t.Edits > 0 {
			edits = fmt.Sprintf("~%d", t.Edits)
		}
		edits = rightPad(edits, 5)
	}
	done, merged := declarative.Text("done", ""), declarative.Text("merged", "")
	if !t.Main {
		if t.Done {
			done = declarative.Toned("done", "✔", "emerald")
		} else {
			done = declarative.Toned("done", "○", "muted")
		}
		switch {
		case t.Merged:
			merged = declarative.Toned("merged", "◆ "+mergedInto(t), "teal")
		case t.Done && !t.Removed:
			merged = declarative.Toned("merged", "◇ waiting", "amber")
		default:
			merged = declarative.Toned("merged", "◇", "muted")
		}
	}
	states := make([]string, len(t.Lanes))
	for i, l := range t.Lanes {
		states[i] = l.Status
	}
	return []value.Field{
		declarative.Flag("starred", rec.ID != "" && s.Starred(rec)),
		declarative.Toned("strip", "▎ ", stripToken(s.ProjectMark(rec), p.pal)),
		declarative.Flag("removed", t.Removed),
		declarative.Flag("removedWide", t.Removed && nameW >= 20),
		declarative.Text("branch", t.Branch),
		{Name: "dotsW", Value: value.IntOf(max(0, nameW-end))},
		declarative.Text("repo", t.Repo),
		declarative.Flag("noTaskBadge", noTaskBadge),
		task,
		segmentWords("lanes", states, lanesW),
		agentWords("agent", t.Panes, agentW),
		ahead,
		declarative.Text("edits", edits),
		done,
		merged,
		declarative.Text("age", domain.AgeSince(t.Since, s.Now())),
	}
}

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
	allKey := page.CommandKey(s, "worktrees", "all_removed", 0, "o")
	switch {
	case p.all && old > 0:
		if h := page.Hint("hides the older removed ones", allKey); h != "" {
			text += "  ·  " + h
		}
	case old > 0:
		if h := page.Hint(fmt.Sprintf("shows all %d removed", gone), allKey); h != "" {
			text += "  ·  " + h
		}
	}
	return text
}
