// Package releases is the tab Releases beside Pipelines: each version of a repo with what it brought,
// how far the next one is, and what was handed in and is not out, with the reason. How it looks is in
// view.json.
package releases

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// Page keeps which repo it is about. All that it shows is in the records.
type Page struct {
	host *declarative.Host
	book *releasebook.Book
	from int64 // what the book was read from
	rows []row
	repo string // "" is the one with the newest release
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name, command string) page.Key {
		return page.Key{Name: name, Mode: "normal", When: "!dotFocused && !counting", EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New:       func() page.Page { return newPage() },
		Keys:      []page.Key{key("enter", "open"), key("space", "fold"), key("f", "repo")},
		KeysFirst: true,
	}
}

func newPage() *Page {
	p := &Page{}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewOutline, Outline: presenter.OutlineRules{Closed: true, Pinned: "pinned"},
		HeadingLines: 1, Gap: 1, MinW: 40, MinH: 12, Chrome: 6, Margin: true,
		Stamp: p.stamp, Read: p.read, Do: p.do, Painters: map[string]declarative.Painter{"far": p.drawFar},
	})
	return p
}

// WakeAt asks for a new picture while a release is at work, since its time goes on.
func (p *Page) WakeAt() time.Time                                { return p.host.WakeAt() }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.ModeFor, f.NewKind, f.Extra = "*", "release", map[string]string{"view": "releases"}
	return f
}

func (p *Page) Keep(s page.Snapshot) any {
	p.host.Refresh(s)
	if p.repo == "" {
		return p.host.Keep(s)
	}
	return p.host.Keep(s, declarative.Text("repo", p.repo))
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Repo string }
	if page.ReadKept(raw, &k) {
		p.repo = k.Repo
	}
	p.host.Resume(raw, s)
}

func (p *Page) current() row {
	if i, ok := p.host.Current(); ok {
		return p.rows[i]
	}
	return row{}
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Column:
		p.unfold(in.Step > 0)
	case page.Show:
		p.reveal(in.Record, s)
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Command:
		return p.command(in), true
	}
	return nil, false
}

func (p *Page) command(c page.Command) []page.Effect {
	r := p.current()
	switch c.Name {
	case "open":
		if rec, ok := recordOf(r); ok {
			return []page.Effect{page.Open{Ref: rec.Ref()}}
		}
		p.unfold(!p.host.Open(idOf(r)))
	case "fold":
		p.unfold(!p.host.Open(idOf(r)))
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
		p.repo = c.Arg
		p.host.Reset()
	}
	return nil
}

// unfold opens or closes the row in focus. What is inside a release closes the release.
func (p *Page) unfold(open bool) {
	r := p.current()
	if inside(r) && !open {
		p.host.SetOpen(releaseID(r), false)
		p.host.Focus(releaseID(r))
	} else if idOf(r) != "" {
		p.host.SetOpen(idOf(r), open)
	}
}

// reveal puts the focus on a release, or on the branch of a part or an entry.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	id, want := rec.ID, rec.ID
	if rec.Kind == "release_part" {
		id = rec.StringProp("releaseId")
	}
	if rel, ok := p.book.Release(id); ok {
		p.repo = rel.RepoID()
		if rec.Kind == "release_part" {
			p.host.SetOpen(id, true)
		}
	} else if e, ok := p.book.Entry(id); ok {
		p.repo, want = p.book.RepoOf(e), e.ID
	} else {
		return
	}
	p.host.Show(want, earlier, s)
}

// nounsShown are those of the book, and what the page says besides.
var nounsShown = append([]string{"change", "binding", "decision", "question", "setting", "noun"}, releasebook.Nouns...)

// stamp changes with the records and with what sorts them.
func (p *Page) stamp(s page.Snapshot) string {
	return fmt.Sprintf("%d %q %s %d %s", page.Version(s, nounsShown...), s.Search(), s.FilterMode("*").ID, s.Now().Unix()/5, p.repo)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	if from := page.Version(s, releasebook.Nouns...); p.book == nil || from != p.from {
		p.book, p.from = releasebook.Read(s), from
	}
	if all := p.book.Releases(); len(all) > 0 && !slices.Contains(p.book.Repos(), p.repo) {
		p.repo = all[0].RepoID() // none was picked, or the one that was has no releases any more
	}
	sorted := p.sort(s)
	p.rows = sorted.all
	sorted.here = p.place(sorted, s)
	out := declarative.Reading{Lines: p.lines(sorted, s), Values: func() []value.Field { return p.values(sorted, s) }}
	if sorted.counts[atWork] > 0 {
		out.Wake = s.Now().Add(5 * time.Second)
	}
	return out
}

func (p *Page) repoName(id string) string {
	if name := p.book.Repo(id); name != "" {
		return name
	}
	return "a repo without a name"
}
