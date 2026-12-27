// Package coordination is the Coordination page: who works on what in each repo, which files
// overlap and who has the release turn. The shell reads the boards in the background.
package coordination

import (
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// refreshEvery is how old a board gets while the page is on the screen.
const refreshEvery = 5 * time.Second

// Page keeps the boards as they were last read, and where the cursor is.
type Page struct {
	cursor       list.List
	boards       []domain.WorkBoard
	repoID       string
	problem      string
	loaded       bool
	allDone      bool      // also the finished work that a board leaves out at first
	back         list.Kept // where the cursor was before an update, until the boards are read
	wake         time.Time
	lastW, lastH int
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{
		New: func() page.Page { return &Page{} },
		Keys: []page.Key{
			key("enter", page.Command{Name: "open"}),
			key("a", page.Command{Name: "agent"}),
			key("t", page.Command{Name: "task"}),
			key("r", page.Command{Name: "refresh"}),
			key("o", page.Command{Name: "all_done"}),
			key("tab", page.Column{Step: 1}),
			key("backtab", page.Column{Step: -1}),
			// On a worktree x removes it elsewhere in Bright. This page only reads.
			{Name: "x", Mode: "normal", When: "noLane", EndsCount: true, Intent: page.Command{Name: "only_reads"}},
		},
	}
}

// board is the board of the chosen repo, or the first one.
func (p *Page) board() (domain.WorkBoard, int) {
	i := max(0, slices.IndexFunc(p.boards, func(b domain.WorkBoard) bool { return b.RepoID == p.repoID }))
	if i >= len(p.boards) {
		return domain.WorkBoard{}, 0
	}
	if p.allDone {
		return p.boards[i], i
	}
	return p.boards[i].ShortDone(), i
}

func (p *Page) focused() (domain.WorkItem, bool) {
	b, _ := p.board()
	if len(b.Items) == 0 {
		return domain.WorkItem{}, false
	}
	return b.Items[p.cursor.At(len(b.Items))], true
}

// WakeAt asks for a redraw when the boards are due again.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	b, _ := p.board()
	n := len(b.Items)
	top, bottom := p.cursor.ViewRange(n)
	f := page.Facts{
		Cursor: page.Cursor{
			At: p.cursor.At(n), Size: n, Chrome: 8, RowHeight: 1,
			ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
		},
		Badge:   page.Badge{Text: "⇄ Coordination", Color: "cyan"},
		NewKind: "lane",
		Extra:   map[string]string{"repo": p.repoID},
	}
	if it, ok := p.focused(); ok {
		f.Focused, f.HasFocused = s.Record(it.Ref())
		if it.LaneID == "" {
			f.Extra["noLane"] = "true"
		}
		f.Places = it.Places()
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	b, at := p.board()
	n := len(b.Items)
	switch in := in.(type) {
	case page.ReadingBoards:
		p.wake = time.Time{}
	case page.ShowBoards:
		p.show(in, s.Now())
	case page.Select:
		p.cursor.Select(in.Index, n)
	case page.Column:
		if len(p.boards) > 0 {
			p.choose(p.boards[(at+in.Step+len(p.boards))%len(p.boards)].RepoID, s.Now())
		}
	case page.JumpRoot:
		p.cursor.Select(list.JumpRootIndex(p.cursor.At(n), n, in.Delta, func(i int) bool {
			return i == 0 || b.Items[i].Group != b.Items[i-1].Group
		}), n)
	case page.Click:
		switch in.Kind {
		case "tab":
			p.choose(in.ID, s.Now())
		case "row":
			p.cursor.Select(in.Index, n)
			if in.Double {
				return p.command("open", s)
			}
		}
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.cursor.SetScrolloff(in.Scrolloff)
	case page.Command:
		return p.command(in.Name, s)
	}
	p.settle()
	return nil
}

func (p *Page) show(in page.ShowBoards, now time.Time) {
	p.wake, p.loaded, p.problem = now.Add(refreshEvery), true, ""
	if in.Err != nil {
		p.problem = in.Err.Error()
		return
	}
	old, had := p.focused()
	p.boards = in.Boards
	b, _ := p.board()
	p.repoID = b.RepoID
	if had {
		p.stayOn(old, b)
	}
	if p.back != (list.Kept{}) {
		p.cursor.Return(p.back, len(b.Items), itemID(b))
		p.back = list.Kept{}
	}
}

func (p *Page) choose(repoID string, now time.Time) {
	if repoID == p.repoID {
		return
	}
	p.repoID, p.wake = repoID, now
	p.cursor.Reset()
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
	if name == "all_done" {
		return p.toggleDone(it)
	}
	switch name {
	case "only_reads":
		return []page.Effect{page.Status{Text: "This page only reads: it does not change or remove worktrees"}}
	case "open":
		return []page.Effect{page.Open{Ref: it.Ref()}}
	case "agent":
		if !it.PaneOpen {
			return []page.Effect{page.Status{Text: "This work has no open pane", IsErr: true}}
		}
		return []page.Effect{page.Attach{Pane: it.PaneID, OnAgents: true}}
	case "task":
		if it.TaskID == "" {
			return []page.Effect{page.Status{Text: "This work has no task", IsErr: true}}
		}
		return []page.Effect{page.Follow{Record: domain.Record{Kind: "task", ID: it.TaskID}}}
	}
	return nil
}

// toggleDone shows all finished work, or only the first lines of it.
func (p *Page) toggleDone(on domain.WorkItem) []page.Effect {
	was, _ := p.board()
	p.allDone = !p.allDone
	b, _ := p.board()
	if len(b.Items) == len(was.Items) {
		p.allDone = false
		return []page.Effect{page.Status{Text: "All work that was finished in the last day is already shown"}}
	}
	p.stayOn(on, b)
	p.settle()
	return nil
}

// stayOn keeps the cursor on its line when lines come and go above it.
func (p *Page) stayOn(old domain.WorkItem, b domain.WorkBoard) {
	if i := slices.IndexFunc(b.Items, func(it domain.WorkItem) bool { return it.Ref() == old.Ref() }); i >= 0 {
		p.cursor.Select(i, len(b.Items))
	}
}

func (p *Page) settle() {
	b, _ := p.board()
	if lay, ok := layoutFor(p.lastW, p.lastH); ok {
		p.cursor.SettleHeightsWithScrolloff(len(b.Items), lay.rows, p.cursor.Scrolloff(), func(row int, first bool) int {
			return rowHeight(b.Items, row, first)
		})
	}
}

// rowHeight is one line, and more for a heading above it.
func rowHeight(items []domain.WorkItem, row int, first bool) int {
	switch {
	case first:
		return 2
	case row > 0 && row < len(items) && items[row].Group != items[row-1].Group:
		return 3
	}
	return 1
}
