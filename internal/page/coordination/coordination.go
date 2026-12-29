// Package coordination is the Coordination page: who works on what in each repo, which files
// overlap and who has the release turn. How it looks is in view.json.
package coordination

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

const refreshEvery = 5 * time.Second

var text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag

func pick[T any](b bool, t, f T) T {
	if b {
		return t
	}
	return f
}

// Page keeps the boards as they were last read and the declarative host.
type Page struct {
	host                    *declarative.Host
	boards                  []domain.WorkBoard
	repoID, problem         string
	loaded, allDone, tabbed bool
	width                   int
	back                    json.RawMessage
	wake                    time.Time
	ruler                   *render.Screen
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{New: func() page.Page { return newPage() }, Cycles: cycles.All(cycles.Columns(cycles.View)), Keys: []page.Key{
		key("enter", page.Command{Name: "open"}), key("a", page.Command{Name: "agent"}),
		key("t k", page.Command{Name: "task"}), key("r", page.Command{Name: "refresh"}),
		key("o", page.Command{Name: "all_done"}), key("tab", page.Column{Step: 1}), key("backtab", page.Column{Step: -1}),
		{Name: "x", Mode: "normal", When: "noLane", EndsCount: true, Intent: page.Command{Name: "only_reads"}},
	}}
}

func newPage() *Page { p := &Page{}; p.ensure(); return p }

func (p *Page) ensure() *declarative.Host {
	if p.host != nil {
		return p.host
	}
	p.ruler = render.NewScreen(1, 1)
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true, MinW: 40, MinH: 9, Chrome: 8, Margin: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots": func(at declarative.Place) {
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W, at.Rect.Y, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"detailDots": func(at declarative.Place) {
				dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
		},
	})
	return p.host
}

func (p *Page) WakeAt() time.Time                                { return p.wake }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.ensure().Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.tabbed, p.width = c.Tabbed, c.Area.W
	p.ensure().Draw(c, s)
}
func (p *Page) Keep(s page.Snapshot) any {
	if p.back != nil { // it is not back there yet
		return p.back
	}
	return p.ensure().Keep(s, text("repo", p.repoID), flag("allDone", p.allDone))
}
func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k struct {
		Repo    string
		AllDone bool
	}
	if page.ReadKept(raw, &k) {
		p.repoID, p.allDone, p.back = k.Repo, k.AllDone, slices.Clone(raw)
	}
}
func (p *Page) board() (domain.WorkBoard, int) {
	if i := max(0, slices.IndexFunc(p.boards, func(b domain.WorkBoard) bool { return b.RepoID == p.repoID })); i < len(p.boards) {
		return pick(p.allDone, p.boards[i], p.boards[i].ShortDone()), i
	}
	return domain.WorkBoard{}, 0
}
func (p *Page) focused() (domain.WorkItem, bool) {
	if b, _ := p.board(); len(b.Items) > 0 {
		if i, ok := p.ensure().Current(); ok && i < len(b.Items) {
			return b.Items[i], true
		}
	}
	return domain.WorkItem{}, false
}
func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.ensure().Facts(s)
	f.Badge, f.NewKind, f.Extra = page.Badge{Text: "⇄ Coordination", Color: "cyan"}, "lane", map[string]string{"repo": p.repoID}
	if it, ok := p.focused(); ok {
		if it.LaneID == "" && it.StageLogID == "" {
			f.Extra["noLane"] = "true"
		}
		f.Places = it.Places()
	}
	return f
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ReadingBoards:
		p.wake = time.Time{}
	case page.ShowBoards:
		p.wake, p.loaded, p.problem = s.Now().Add(refreshEvery), true, ""
		if in.Err != nil {
			p.problem = in.Err.Error()
		} else {
			p.boards = in.Boards
			b, _ := p.board()
			p.repoID = b.RepoID
			if len(p.back) > 0 {
				raw := p.back
				p.back = nil
				p.host.Resume(raw, s)
			}
		}
	case page.Column:
		if _, at := p.board(); len(p.boards) > 0 {
			p.choose(p.boards[(at+in.Step+len(p.boards))%len(p.boards)].RepoID, s.Now())
		}
	case page.Click:
		if in.Kind == "tab" {
			p.choose(in.ID, s.Now())
			return nil, true
		}
		return nil, in.Kind != "row"
	case page.Command:
		return p.command(in.Name, s), true
	default:
		return nil, false
	}
	return nil, true
}
func (p *Page) choose(repoID string, now time.Time) {
	if repoID != p.repoID {
		p.repoID, p.wake = repoID, now
		p.host.Reset()
	}
}
func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	if name == "refresh" {
		p.wake = s.Now()
		return []page.Effect{page.Status{Text: "Reading the repos again"}}
	}
	it, ok := p.focused()
	if !ok {
		return nil
	}
	switch name {
	case "all_done":
		was, _ := p.board()
		p.allDone = !p.allDone
		if b, _ := p.board(); len(b.Items) == len(was.Items) {
			p.allDone = false
			return []page.Effect{page.Status{Text: "All work that was finished in the last day is already shown"}}
		}
	case "only_reads":
		return []page.Effect{page.Status{Text: "This page only reads: it does not change or remove worktrees"}}
	case "open":
		return []page.Effect{page.Open{Ref: it.Ref()}}
	case "agent":
		return pick(it.PaneOpen, []page.Effect{page.Attach{Pane: it.PaneID, OnAgents: true}}, []page.Effect{page.Status{Text: "This work has no open pane", IsErr: true}})
	case "task":
		return pick(it.TaskID != "", []page.Effect{page.Follow{Record: domain.Record{Kind: "task", ID: it.TaskID}}}, []page.Effect{page.Status{Text: "This work has no task", IsErr: true}})
	}
	return nil
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	b, at := p.board()
	now := s.Now()
	doneHint := pick(b.DoneMore > 0, "o shows all", pick(p.allDone && b.ShortDone().DoneMore > 0, "o shows fewer", ""))
	lines := make([]declarative.Line, len(b.Items))
	for i, it := range b.Items {
		rec, found := s.Record(it.Ref())
		lines[i] = declarative.Line{Key: it.Ref().String(), Section: string(it.Group), Heading: true, Record: rec,
			Values: func() []value.Field { return p.itemValues(b, it, rec, found, doneHint, s, now) }}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(b, at, now) }}
}
func (p *Page) pageValues(b domain.WorkBoard, at int, now time.Time) []value.Field {
	out := []value.Field{flag("tabbed", p.tabbed)}
	first := pick(len(p.boards) > 8 || len(p.boards)*24 > max(1, p.width-6), at, 0)
	for i := range min(8, len(p.boards)) {
		tb := p.boards[(first+i)%len(p.boards)]
		n := len(tb.Group(domain.WorkNow)) + pick(tb.RepoID == domain.NoRepo, len(tb.Group(domain.WorkPlanned))+len(tb.Group(domain.WorkNobody)), 0)
		k := fmt.Sprintf("t%d", i)
		out = append(out, text(k, fmt.Sprintf("%s %d", tb.Repo, n)), text(k+"ID", tb.RepoID), flag(k+"On", tb.RepoID == b.RepoID))
	}
	if b.RepoID == domain.NoRepo {
		out = append(out, declarative.Words("turn", declarative.Word{Text: "No known repo. To link one, run in it: bright coordination report --lane-id ID", Tone: "muted"}))
	} else if b.RepoID != "" {
		col := pick(b.Release.Freeable(now), "orange", pick(b.Release.Held(), "emerald", "muted"))
		txt := b.Release.Text(now) + pick(b.Release.Freeable(now), "  ·  bright coordination free_release frees it", "")
		out = append(out, declarative.Words("turn", declarative.Word{Text: "Release turn  ", Tone: "muted"}, declarative.Word{Text: txt, Tone: col}))
	}
	empty := []string{"No agent works on code now.", "One shows up here when it runs: bright coordination report --title \"...\"", "or when it changes files in a git worktree that Bright knows."}
	if p.problem != "" {
		empty = []string{"Could not read the repos: " + p.problem}
	} else if !p.loaded {
		empty = []string{"Reading the repos…"}
	}
	for i, l := range empty {
		out = append(out, text(fmt.Sprintf("empty%d", i), l))
	}
	return out
}
func (p *Page) itemValues(b domain.WorkBoard, it domain.WorkItem, rec domain.Record, found bool, doneHint string, s page.Snapshot, now time.Time) []value.Field {
	starred, faded := found && s.Starred(rec), it.Group == domain.WorkNobody || it.Group == domain.WorkDone
	hasRec := it.LaneID != "" || it.StageLogID != ""
	txtTone, dimTone := pick(faded, "muted", "text"), pick(faded, "muted", "dim")
	stTone, whoTone := statusTone(it, faded), pick(it.Group == domain.WorkNobody, "orange", pick(faded, "muted", "dim"))
	what, dotsW := []declarative.Word{{Text: it.Name(), Tone: "orange"}}, 0
	if hasRec {
		what = []declarative.Word{{Text: strings.Repeat("   ", it.Depth) + it.Name(), Tone: pick(starred, "amber", txtTone), Bold: starred}, {Text: pick(it.Parent != "", "  in "+it.Parent, ""), Tone: "muted"}}
		if found {
			dotsW = 60 - page.DrawRightDots(p.ruler, 10, 60, -1, rec, 0, render.Palette{}, s)
		}
	}
	files := it.FilesText()
	filesShort, _, _ := strings.Cut(files, " ")
	work := it.Name() + pick(it.Parent != "", "  ·  in "+it.Parent, "") + pick(it.TaskID != "", "  ·  task: "+s.TaskTitle(it.TaskID), "")
	var overs [3]string
	for i, o := range it.Overlaps {
		if i == 2 && len(it.Overlaps) > 3 {
			overs[i] = fmt.Sprintf("and %d more", len(it.Overlaps)-i)
			break
		}
		if i < 3 {
			name := pick(o.With.Kind == "lane", cmp.Or(o.Name, o.Who), o.Who)
			overs[i] = pick(o.SameFolder, name+" works in the same folder", name+": "+domain.SomeFiles(o.Files, o.FilesN))
		}
	}
	dFiles := pick(len(it.Changed) > 0, domain.SomeFiles(it.Changed, it.ChangedN), pick(it.Group != domain.WorkDone, strings.Join(it.Declared, ", "), ""))
	dotRows := dotstrip.RecordRows(rec, s)
	clean := func(v string) string { return strings.Join(strings.Fields(v), " ") }
	return []value.Field{
		flag("starred", starred), flag("noLane", !hasRec), flag("detailDots", dotRows > 0), text("dotsPad", dotstrip.PadLines(dotRows)),
		toned("sectionHead", strings.ToUpper(b.Heading(it.Group)), pick(it.Group == domain.WorkIssues, "amber", "cyan")), text("doneHint", pick(it.Group == domain.WorkDone, doneHint, "")),
		toned("who", whoCell(it, pick(p.width >= 158, 24, pick(p.width >= 118, 18, 12))), whoTone),
		declarative.Words("what", what...), {Name: "dotsW", Value: value.IntOf(dotsW)},
		toned("status", it.State(), stTone), toned("branch", it.Branch, dimTone), toned("files", files, dimTone), toned("filesShort", filesShort, dimTone),
		text("overlap", it.OverlapText()), toned("age", domain.AgeSince(it.UpdatedAt, now), dimTone),
		text("dWork", clean(work)), text("dWaits", clean(it.WaitingFor)),
		text("dOver0", clean(overs[0])), text("dOver1", clean(overs[1])), text("dOver2", clean(overs[2])),
		text("dNote", clean(it.Note)), text("dFiles", clean(dFiles)), text("dFolder", clean(domain.ShortCwd(it.Path))),
		text("dRepo", clean(pick(it.RepoBy != "", "known from "+it.RepoBy, ""))),
	}
}

func statusTone(it domain.WorkItem, faded bool) string {
	if faded {
		return "muted"
	}
	if it.Releasing {
		return "amber"
	}
	if it.Group == domain.WorkIssues {
		return pick(it.State() == "blocker" || it.State() == "error", "rose", pick(it.State() == "warn", "amber", "cyan"))
	}
	return it.State()
}

func whoCell(it domain.WorkItem, width int) string {
	const closed = " (closed)"
	name, was := strings.CutSuffix(it.Who(), closed)
	if !was || width < 18 {
		return name
	}
	if room := max(1, width-len(closed)); len([]rune(name)) > room {
		name = string([]rune(name)[:room-1]) + "…"
	}
	return name + closed
}
