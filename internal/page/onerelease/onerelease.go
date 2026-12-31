// Package onerelease is the page of one release: what changed with it, its branches with what became of
// each, where they come from, its tries, and the settings, keys, actions, pages and nouns that it brought.
// How it looks is in view.json.
package onerelease

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// Page keeps which release is shown. All that it shows is in the records.
type Page struct {
	host  *declarative.Host
	id    string // the release
	book  *releasebook.Book
	from  int64 // what the book was read from
	rows  []row
	heads map[string]heading
	note  string               // below the rows
	far   releasebook.Progress // of a release at work
	isFar bool
	shelf whatsnew.Shelf // the things that it brought
	width int            // of the page that is drawn
}

// Spec registers the page. J and K are taken by minor.task on source rows; all other keys
// (including w and b) are in minor.page.release.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return newPage() },
		Keys: []page.Key{
			{Name: "J", Mode: "normal", When: "!dotFocused && !counting", EndsCount: true, Intent: page.Command{Name: "older"}},
			{Name: "K", Mode: "normal", When: "!dotFocused && !counting", EndsCount: true, Intent: page.Command{Name: "newer"}},
		},
	}
}

func newPage() *Page {
	p := &Page{shelf: whatsnew.NewShelf()}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewTable, HeadingLines: 1, Gap: 1, MinW: 40, MinH: 13, Chrome: 8, Margin: true,
		Stamp: p.stamp, Read: p.read, Do: p.do, Moved: func() { p.shelf.Unmark() },
		Painters: map[string]declarative.Painter{"thing": p.drawThing, "change": p.drawChange, "progress": p.drawProgress, "about": p.drawAbout},
	})
	return p
}

// WakeAt asks for a new picture while the release is at work, since its time goes on.
func (p *Page) WakeAt() time.Time                                { return p.host.WakeAt() }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.width = c.Area.W
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any { return p.host.Keep(s, text("release", p.id)) }

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Release string }
	if page.ReadKept(raw, &k) {
		p.show(domain.Ref{Kind: "release", ID: k.Release})
	}
	p.host.Resume(raw, s)
}

func (p *Page) current() (row, bool) {
	if i, ok := p.host.Current(); ok {
		return p.rows[i], true
	}
	return row{}, false
}

func (p *Page) shown() (releasebook.Release, bool) {
	if p.book == nil {
		return releasebook.Release{}, false
	}
	return p.book.Release(p.id)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.ModeFor, f.Extra = "*", map[string]string{"shown": p.id, "nestedNav": "true"}
	f.Guards = map[string]string{}
	f.SetAcross(p.shelf.Marked())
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
	atWork := fmt.Sprint(rel.State() == domain.ReleaseAtWork)
	f.Extra["atWork"], f.Guards["atWork"] = atWork, atWork
	if r, ok := p.current(); ok {
		back := fmt.Sprint(goesBack(r, p.book))
		f.Extra["on"], f.Extra["back"] = string(r.is), back
		f.Guards["on"], f.Guards["back"] = string(r.is), back
		switch {
		case r.is == onStep:
			var plan page.Step
			if pid := r.rec.StringProp("pipelineId"); pid != "" && s != nil {
				if pipe, ok := s.Record(domain.Ref{Kind: "pipeline", ID: pid}); ok {
					for _, st := range s.Steps(pipe) {
						if st.ID != "" && st.ID == r.step.ID {
							plan = st
							break
						}
					}
				}
			}
			if stepRec, ok := page.StepRecord(s, r.rec, r.step, plan); ok {
				f.Focused, f.HasFocused = stepRec, true
			}
		case !f.HasFocused && r.is == onBranch && !r.part.Record().Ref().IsZero():
			f.Focused, f.HasFocused = r.part.Record(), true
		case !f.HasFocused:
			f.Focused, f.HasFocused = rel.Record(), true
		}
	}
	return f
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Column:
		if r, ok := p.current(); ok && r.is == onThing {
			p.shelf.Mark(in.Step, r.thing, p.cols())
		}
	case page.Reveal:
		p.show(in.Record.Ref())
	case page.OpenRecord:
		p.show(in.Ref)
	case page.Click:
		if in.Kind == "beside" {
			p.show(domain.Ref{Kind: "release", ID: in.ID})
			return nil, true
		}
	case page.Finished:
		return p.shelf.Finish(in.Err), true
	case page.Created:
		return p.shelf.Finish(nil), true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

// show turns to another release.
func (p *Page) show(ref domain.Ref) {
	if ref.Kind != "release" || ref.ID == p.id || ref.ID == "" {
		return
	}
	p.id, p.shelf = ref.ID, whatsnew.NewShelf()
	p.host.Reset()
}

func say(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	rel, ok := p.shown()
	if !ok {
		if c.Name == "leave" || c.Name == "esc" {
			return []page.Effect{page.Back{Page: "releases", At: domain.Ref{Kind: "release", ID: p.id}}}
		}
		return nil
	}
	switch c.Name {
	case "leave", "esc":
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
	switch r.is {
	case onThing:
		return p.shelf.Command(c.Name, c.Arg, r.thing, p.cols(), s)
	case onMore:
		if c.Name == "open" || c.Name == "toggle" {
			p.host.SetOpen(r.in, !p.host.Open(r.in))
		}
		return nil
	case onChange:
		if c.Name != "open" && c.Name != "toggle" {
			return whatsnew.ChangeCommand(c.Name, r.rec, s, false)
		}
	}
	switch c.Name {
	case "open":
		return p.enter(r)
	case "give_back":
		if e, ok := entryOf(r, p.book); ok {
			return []page.Effect{page.Prompt{
				Title: "Give it back", Body: e.Title(), Hint: page.JoinHints("Why? Its agent gets these words", page.Hint("leaves it", "esc")),
				Action: "queue.give_back", Arg: "reason", Args: map[string]any{"id": e.ID},
			}}
		}
	}
	return nil
}

func (p *Page) enter(r row) []page.Effect {
	if r.has {
		return []page.Effect{page.Open{Ref: r.rec.Ref()}}
	}
	return say(nothing(r))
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

// nounsShown are those of the book, and what the page says besides.
var nounsShown = append([]string{"change", "binding", "decision", "question", "setting", "noun"}, releasebook.Nouns...)

// stamp changes with the records and with what makes the rows.
func (p *Page) stamp(s page.Snapshot) string {
	return fmt.Sprintf("%d %s %q %s %d", page.Version(s, nounsShown...), p.id, s.Search(), s.FilterMode("*").ID, s.Now().Unix()/5)
}

func (p *Page) read(s page.Snapshot) (out declarative.Reading) {
	if from := page.Version(s, releasebook.Nouns...); p.book == nil || from != p.from {
		p.book, p.from = releasebook.Read(s), from
	}
	p.keep(rows{})
	rel, ok := p.shown()
	if !ok {
		out.Values = func() []value.Field { return []value.Field{flag("missing", true)} }
		return out
	}
	p.shelf.Of(s, strings.TrimSpace(rel.Record().StringProp("version")), rel.Out())
	p.keep(readRows(s, p.book, rel, p.host.Open))
	out.Values = func() []value.Field { return p.values(rel, s) }
	for _, r := range p.rows {
		out.Lines = append(out.Lines, p.line(r, s))
	}
	if rel.State() == domain.ReleaseAtWork {
		out.Wake = s.Now().Add(5 * time.Second)
	}
	return out
}

func (p *Page) keep(l rows) {
	p.rows, p.heads, p.note, p.far, p.isFar = l.all, l.heads, l.note, l.far, l.isFar
}

// cols are the columns while the page is not drawn.
func (p *Page) cols() whatsnew.Columns {
	w, _ := p.host.Size()
	return forThings(0, w)
}
