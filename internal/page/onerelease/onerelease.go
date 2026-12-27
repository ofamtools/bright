// Package onerelease is the page of one release: what changed with it, its branches with what became of
// each, where they come from, its tries, and the settings, keys, actions, pages and nouns that it brought.
package onerelease

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/releasebook"
	"bright/internal/page/whatsnew"
)

// Page keeps which release is shown and where the owner is on it. All that it shows is in the records.
type Page struct {
	id     string // the release
	book   *releasebook.Book
	from   string // what the book was read from
	made   string // what the rows were made for
	rows   rows
	list   list.List
	focus  string // the row in focus, kept while others come and go
	open   map[string]bool
	shelf  whatsnew.Shelf // the things that it brought
	wake   time.Time
	w, h   int
	margin int // rows to keep in sight around the cursor
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name, command, when string) page.Key {
		guard := "!dotFocused && !counting"
		if when != "" {
			guard += " && " + when
		}
		return page.Key{Name: name, Mode: "normal", When: guard, EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New: func() page.Page { return &Page{open: map[string]bool{}, shelf: whatsnew.NewShelf()} },
		Keys: []page.Key{
			key("enter", "open", ""), key("space", "toggle", ""), key("J", "older", ""), key("K", "newer", ""),
			key("t", "try", "on==change"), key("w", "works", "on==change"), key("S", "setting", "on==change"),
			key("b", "broken", "on==change"), key("b", "broken", "on==thing"), key("S", "setting", "on==thing"),
			key("r", "run", "on==thing"), key("b", "give_back", "on==branch && back==true"), key("v", "agent", "atWork==true"),
			key("esc", "leave", "!searching && search!=on"),
		},
		KeysFirst: true,
	}
}

// WakeAt asks for a new picture while the release is at work, since its time goes on.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) current() (row, bool) { return p.rows.at(p.list.At(p.rows.size())) }

func (p *Page) shown() (releasebook.Release, bool) {
	if p.book == nil {
		return releasebook.Release{}, false
	}
	return p.book.Release(p.id)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	n := p.rows.size()
	top, bottom := p.list.ViewRange(n)
	f := page.Facts{
		ModeFor: "*", Extra: map[string]string{"shown": p.id},
		Cursor: page.Cursor{At: p.list.At(n), Size: n, Chrome: headLines + footLines, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true},
	}
	rel, ok := p.shown()
	if !ok {
		return f
	}
	f.Badge = page.Badge{Text: "⬢ " + rel.Version(), Color: "sky"}
	if s.Search() == "" { // with one, the page may not show what somebody looks for
		f.Extra["release"] = rel.ID()
	} else {
		f.Extra["search"] = "on"
	}
	f.Extra["atWork"] = fmt.Sprint(rel.State() == domain.ReleaseAtWork)
	if r, ok := p.current(); ok {
		f.Focused, f.HasFocused = r.record()
		f.Extra["on"], f.Extra["back"] = string(r.on()), fmt.Sprint(r.goesBack(p.book))
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	p.refresh(s)
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h, p.margin = in.W, in.H, in.Scrolloff
	case page.Select:
		p.goTo(in.Index)
	case page.Wheel:
		p.goTo(p.list.At(p.rows.size()) + in.Delta)
	case page.JumpRoot:
		p.goTo(list.JumpRootIndex(p.list.At(p.rows.size()), p.rows.size(), in.Delta, p.rows.begins))
	case page.Column:
		if r, ok := p.current(); ok && r.on() == onThing {
			p.shelf.Mark(in.Step, r.ofThing(), forThings(p.cols()))
		}
	case page.Reveal:
		p.show(in.Record.Ref())
	case page.OpenRecord:
		p.show(in.Ref)
	case page.Click:
		if in.Kind == "beside" {
			p.show(domain.Ref{Kind: "release", ID: in.ID})
			break
		}
		p.goTo(in.Index)
		if in.Double {
			out = p.command(page.Command{Name: "open"}, s)
		}
	case page.Finished:
		out = p.shelf.Finish(in.Err)
	case page.Created:
		out = p.shelf.Finish(nil)
	case page.Command:
		out = p.command(in, s)
	}
	p.refresh(s)
	if fits(p.w, p.h) {
		p.list.SettleHeightsWithScrolloff(p.rows.size(), p.listRows(), p.margin, p.rows.height)
	}
	return out
}

// show turns to another release.
func (p *Page) show(ref domain.Ref) {
	if ref.Kind != "release" || ref.ID == p.id || ref.ID == "" {
		return
	}
	p.id, p.focus, p.made, p.shelf = ref.ID, "", "", whatsnew.NewShelf()
	p.list.Reset()
}

func say(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	rel, ok := p.shown()
	if !ok {
		if c.Name == "leave" {
			return []page.Effect{page.Back{Page: "releases", At: domain.Ref{Kind: "release", ID: p.id}}}
		}
		return nil
	}
	switch c.Name {
	case "leave":
		return []page.Effect{page.Back{Page: "releases", At: domain.Ref{Kind: "release", ID: p.id}}}
	case "older", "newer":
		step, none := 1, "This is the oldest release that is known"
		if c.Name == "newer" {
			step, none = -1, "This is the newest release"
		}
		next, ok := p.book.Beside(rel, step)
		if !ok {
			return say(none)
		}
		p.show(next.Record().Ref())
		return nil
	case "agent":
		return p.agent(rel, s)
	case "update":
		return whatsnew.Update(c.Arg)
	}
	r, ok := p.current()
	if !ok {
		return nil
	}
	switch r.on() {
	case onThing:
		return p.shelf.Command(c.Name, c.Arg, r.ofThing(), forThings(p.cols()), s)
	case onMore:
		if c.Name == "open" || c.Name == "toggle" {
			p.open[r.section()] = !p.open[r.section()]
		}
		return nil
	case onChange:
		if c.Name != "open" && c.Name != "toggle" {
			rec, _ := r.record()
			return whatsnew.ChangeCommand(c.Name, rec, s, false)
		}
	}
	switch c.Name {
	case "open":
		return p.enter(r)
	case "give_back":
		if e, ok := r.entry(p.book); ok {
			return []page.Effect{page.Prompt{
				Title: "Give it back", Body: e.Title(), Hint: "Why? Its agent gets these words · esc leaves it",
				Action: "queue.give_back", Arg: "reason", Args: map[string]any{"id": e.ID},
			}}
		}
	}
	return nil
}

func (p *Page) enter(r row) []page.Effect {
	if rec, ok := r.record(); ok {
		return []page.Effect{page.Open{Ref: rec.Ref()}}
	}
	return say(r.nothing())
}

// agent goes to the terminal that works on the release now.
func (p *Page) agent(rel releasebook.Release, s page.Snapshot) []page.Effect {
	tries := p.book.Attempts(s, rel)
	if len(tries) > 0 {
		run, _ := tries[len(tries)-1].Run()
		for _, st := range s.Run(run).Results {
			if (st.Status == "running" || st.Status == "needs_input") && st.Pane != "" && s.PaneAlive(st.Pane) {
				return []page.Effect{page.Bound{Action: "pipeline.open_pane", Args: map[string]any{"runId": run.ID}}}
			}
		}
	}
	return say("No agent is at work on it now")
}

func (p *Page) goTo(i int) {
	p.list.Select(i, p.rows.size())
	p.focus = ""
}

// refresh reads the records again when they changed, and the rows again when something else did.
func (p *Page) refresh(s page.Snapshot) {
	now := s.Now()
	if from := fmt.Sprint(s.Epoch(), s.Version()); p.book == nil || from != p.from {
		p.book, p.from, p.made = releasebook.Read(s), from, ""
	}
	rel, ok := p.shown()
	made := fmt.Sprintf("%s %q %s %v %d", p.id, s.Search(), s.FilterMode("*").ID, p.open, now.Unix()/5)
	if made != p.made {
		p.rows, p.made = rows{}, made
		if ok {
			p.shelf.Of(s, strings.TrimSpace(rel.Record().StringProp("version")), rel.Out())
			p.rows = readRows(s, p.book, rel, p.open)
		}
	}
	was := p.focus
	if i := p.rows.index(p.focus); i >= 0 {
		p.list.Select(i, p.rows.size())
	} else if r, ok := p.current(); ok {
		p.focus = r.id()
	}
	if was != p.focus {
		p.shelf.Unmark()
	}
	p.wake = time.Time{}
	if ok && rel.State() == domain.ReleaseAtWork {
		p.wake = now.Add(5 * time.Second)
	}
}

func (p *Page) cols() columns { return columnsFor(0, p.w) }

func (p *Page) listRows() int { return max(1, p.h-p.rows.head()-footLines) }
