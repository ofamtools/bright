// Package releases is the tab Releases beside Pipelines: each version of a repo with what it brought,
// how far the next one is, and what was handed in and is not out, with the reason.
package releases

import (
	"fmt"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/releasebook"
)

// Page keeps where the owner is. All that it shows is in the records.
type Page struct {
	book   *releasebook.Book
	from   string // what the book was read from
	made   string // what the rows were made for
	rows   rows
	list   list.List
	focus  string // the row in focus, kept while others come and go
	open   map[string]bool
	repo   string // "" is the one with the newest release
	wake   time.Time
	w, h   int
	margin int // rows to keep in sight around the cursor
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name, command string) page.Key {
		return page.Key{Name: name, Mode: "normal", When: "!dotFocused && !counting", EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New:       func() page.Page { return &Page{open: map[string]bool{}} },
		Keys:      []page.Key{key("enter", "open"), key("space", "fold"), key("f", "repo")},
		KeysFirst: true,
	}
}

// WakeAt asks for a new picture while a release is at work, since its time goes on.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) current() (row, bool) { return p.rows.at(p.list.At(p.rows.size())) }

func (p *Page) Facts(page.Snapshot) page.Facts {
	n := p.rows.size()
	top, bottom := p.list.ViewRange(n)
	f := page.Facts{
		ModeFor: "*", NewKind: "release", Extra: map[string]string{"view": "releases"},
		Cursor: page.Cursor{At: p.list.At(n), Size: n, Chrome: 6, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true},
	}
	if r, ok := p.current(); ok {
		f.Focused, f.HasFocused = r.record()
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	p.refresh(s)
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h, p.margin = in.W, in.H-gapAbove(in.H), in.Scrolloff
	case page.Select:
		p.goTo(in.Index)
	case page.Wheel:
		p.goTo(p.list.At(p.rows.size()) + in.Delta)
	case page.JumpRoot:
		p.goTo(list.JumpRootIndex(p.list.At(p.rows.size()), p.rows.size(), in.Delta, p.rows.begins))
	case page.Column:
		p.unfold(in.Step > 0)
	case page.Show:
		p.reveal(in.Record, s)
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Click:
		p.goTo(in.Index)
		if in.Double {
			out = p.command(page.Command{Name: "open"})
		}
	case page.Command:
		out = p.command(in)
	}
	p.refresh(s)
	if fits(p.w, p.h) {
		p.list.SettleHeightsWithScrolloff(p.rows.size(), p.listRows(), p.margin, p.rows.height)
	}
	return out
}

func (p *Page) command(c page.Command) []page.Effect {
	r, ok := p.current()
	switch c.Name {
	case "open":
		if rec, has := r.record(); ok && has {
			return []page.Effect{page.Open{Ref: rec.Ref()}}
		}
		p.unfold(!p.open[r.id()])
	case "fold":
		if ok {
			p.unfold(!p.open[r.id()])
		}
	case "repo":
		repos := p.book.Repos()
		if len(repos) < 2 {
			return []page.Effect{page.Status{Text: "No other repo has releases"}}
		}
		var choices []page.Choice
		for _, id := range repos {
			choices = append(choices, page.Choice{ID: id, Label: p.repoName(id), Color: "cyan"})
		}
		return []page.Effect{page.Pick{Title: "Releases of which repo?", Choices: choices, Arg: "show repo"}}
	case "show repo":
		p.repo, p.focus = c.Arg, ""
		p.list.Reset()
	}
	return nil
}

func (p *Page) goTo(i int) {
	p.list.Select(i, p.rows.size())
	p.focus = ""
}

// unfold opens or closes the row in focus. What is inside a release closes the release.
func (p *Page) unfold(open bool) {
	r, ok := p.current()
	if !ok {
		return
	}
	id := r.id()
	if r.inside() && !open {
		id = r.releaseID()
		p.focus = id
	}
	p.open[id] = open
}

// reveal puts the focus on a release, or on the branch of a part or an entry.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	id := rec.ID
	if rec.Kind == "release_part" {
		id = rec.StringProp("releaseId")
	}
	rel, ok := p.book.Release(id)
	if ok {
		p.repo = rel.RepoID()
		if p.focus = rel.ID(); rec.Kind == "release_part" {
			p.focus, p.open[rel.ID()] = rec.ID, true
		}
	} else if e, isEntry := p.book.Entry(id); isEntry {
		p.repo, p.focus = p.book.RepoOf(e), e.ID
	} else {
		return
	}
	want := p.focus
	p.refresh(s)
	if p.rows.index(want) < 0 {
		p.open[earlier] = true
		p.focus = want
		p.refresh(s)
	}
}

// refresh reads the records again when they changed, and sorts them again when something else did.
func (p *Page) refresh(s page.Snapshot) {
	now := s.Now()
	if from := fmt.Sprint(s.Epoch(), s.Version()); p.book == nil || from != p.from {
		p.book, p.from, p.made = releasebook.Read(s), from, ""
	}
	if all := p.book.Releases(); len(all) > 0 && !slices.Contains(p.book.Repos(), p.repo) {
		p.repo = all[0].RepoID() // none was picked, or the one that was has no releases any more
	}
	made := fmt.Sprintf("%q %s %v %d %s", s.Search(), s.FilterMode("*").ID, p.open, now.Unix()/5, p.repo)
	if made != p.made {
		p.rows, p.made = readRows(s, p.book, p.repo, p.open), made
	}
	if i := p.rows.index(p.focus); i >= 0 {
		p.list.Select(i, p.rows.size())
	} else if r, ok := p.current(); ok {
		p.focus = r.id()
	}
	p.wake = time.Time{}
	if p.rows.count(atWork) > 0 {
		p.wake = now.Add(5 * time.Second)
	}
}

func (p *Page) repoName(id string) string {
	if name := p.book.Repo(id); name != "" {
		return name
	}
	return "a repo without a name"
}

func (p *Page) listRows() int { return max(1, p.h-5) }

func fits(w, h int) bool { return w >= 40 && h >= 12 }

// gapAbove is the empty line under the tabs. A low window needs it for the list.
func gapAbove(h int) int {
	if h < 24 {
		return 0
	}
	return 1
}
