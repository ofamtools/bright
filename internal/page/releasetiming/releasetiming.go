// Package releasetiming is the Release & Test Timing History page: top metric summary cards,
// clickable multi-facet filters & sorts, proportional stacked waterfall timing bars, and a
// split step-and-attempt breakdown card with direct drill-down actions.
package releasetiming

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
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

// Page holds the active filter, sort, repo scope, and declarative host for Release Timing.
type Page struct {
	host           *declarative.Host
	book           *releasebook.Book
	from           int64 // what the book was read from
	repo           string
	entries        []releaseEntry
	summary        summaryMetrics
	filter, sortBy int
}

// Spec registers the Release timing page and its page-local normal-mode keys.
func Spec() page.Spec {
	key := func(name, cmd string, n int) page.Key {
		return page.Key{Name: name, Mode: "normal", When: "!dotFocused && !counting", EndsCount: true, Intent: page.Command{Name: cmd, N: n}}
	}
	return page.Spec{
		New: func() page.Page { return newPage() }, KeysFirst: true,
		Cycles: cycles.All(cycles.Stepping(cycles.View, "filter"), cycles.Stepping(cycles.Subtab, "sort")),
		Keys: []page.Key{
			key("enter", "open_release", 0), key("r", "open_run", 0), key("o", "open_record", 0),
			key("f", "filter", 1), key("F", "filter", -1), key("s", "sort", 1), key("S", "sort", -1), key("R", "repo", 0),
		},
	}
}

func newPage() *Page {
	p := &Page{}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 48, MinH: 16, Chrome: 11, Margin: true,
		Stamp: p.stamp, Read: p.read, Do: p.do, Painters: map[string]declarative.Painter{"bar": p.drawWaterfallBar, "detail": p.drawDetail},
	})
	return p
}

func (p *Page) WakeAt() time.Time                                { return p.host.WakeAt() }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.ModeFor, f.NewKind, f.Cursor.RowHeight = "*", "release", 2
	f.Badge = page.Badge{Text: "⏱ Release timing", Color: "amber"}
	f.Extra = map[string]string{"view": "release_timing", "filter": filterIDs[p.filter], "sort": sortIDs[p.sortBy], "repo": p.repo}
	if e, ok := p.current(); ok {
		f.Focused, f.HasFocused, f.Extra["release"] = e.rel.Record(), true, e.rel.ID()
	}
	return f
}

func (p *Page) Keep(s page.Snapshot) any {
	p.host.Refresh(s)
	return p.host.Keep(s, text("filter", filterIDs[p.filter]), text("sort", sortIDs[p.sortBy]), text("repo", p.repo))
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Filter, Sort, Repo string }
	if page.ReadKept(raw, &k) {
		p.filter, p.sortBy, p.repo = max(0, slices.Index(filterIDs[:], strings.ToLower(k.Filter))), max(0, slices.Index(sortIDs[:], strings.ToLower(k.Sort))), k.Repo
	}
	p.host.Resume(raw, s)
}

func (p *Page) current() (releaseEntry, bool) {
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.entries) {
		return p.entries[i], true
	}
	return releaseEntry{}, false
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Show:
		p.reveal(in.Record, s)
		return nil, true
	case page.Reveal:
		p.reveal(in.Record, s)
		return nil, true
	case page.Click:
		return p.click(in)
	case page.Command:
		return p.command(in), true
	}
	return nil, false
}

func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "release" && rec.ID != "" {
		p.filter = filterAll
		if p.repo != rec.StringProp("repoId") {
			p.repo = ""
		}
		p.host.Show(rec.ID, "", s)
	}
}

func (p *Page) click(in page.Click) ([]page.Effect, bool) {
	switch in.Kind {
	case "filter":
		if i := slices.Index(filterIDs[:], in.ID); i >= 0 {
			p.filter = i
		}
		return nil, true
	case "sort":
		if i := slices.Index(sortIDs[:], in.ID); i >= 0 {
			p.sortBy = i
		}
		return nil, true
	case "card":
		if s, ok := map[string]int{"median": sortSlowest, "test": sortTest, "wait": sortWait}[in.ID]; ok {
			p.sortBy = s
		} else if f, ok := map[string]int{"first_try": filterRetried, "slowest": filterSlowest}[in.ID]; ok {
			p.filter = map[bool]int{true: filterAll, false: f}[p.filter == f]
		} else if in.ID == "shown" {
			p.filter = filterAll
		}
		return nil, true
	case "action":
		return p.command(page.Command{Name: in.ID}), true
	case "row":
		if in.Double {
			p.host.Select(in.Index)
			return p.command(page.Command{Name: "open_release"}), true
		}
	}
	return nil, false
}

func (p *Page) command(c page.Command) []page.Effect {
	e, ok := p.current()
	switch c.Name {
	case "filter":
		p.filter = ((p.filter+cmp.Or(c.N, 1))%filterCount + filterCount) % filterCount
	case "sort":
		p.sortBy = ((p.sortBy+cmp.Or(c.N, 1))%sortCount + sortCount) % sortCount
	case "open", "open_release":
		if ok {
			return []page.Effect{page.Open{Ref: e.rel.Record().Ref()}}
		}
	case "open_run":
		if ok && e.hasRun {
			return []page.Effect{page.Open{Ref: e.run.Ref()}}
		} else if ok {
			return []page.Effect{page.Status{Text: "No pipeline run recorded for " + e.rel.Version()}}
		}
	case "open_record":
		if ok {
			return []page.Effect{page.Bound{Action: "record.show", Args: map[string]any{"kind": "release", "id": e.rel.ID()}}}
		}
	case "repo":
		if p.book == nil || len(p.book.Repos()) < 2 {
			return []page.Effect{page.Status{Text: "Only one repo has releases"}}
		}
		choices := []page.Choice{{ID: "", Label: "All repos", Color: "amber"}}
		for _, id := range p.book.Repos() {
			choices = append(choices, page.Choice{ID: id, Label: cmp.Or(p.book.Repo(id), id), Color: "cyan"})
		}
		return []page.Effect{page.Pick{Title: "Release timing for which repo?", Choices: choices, Arg: "set_repo"}}
	case "set_repo":
		p.repo = c.Arg
		p.host.Reset()
	}
	return nil
}

// nounsShown are those of the book, and what the page says besides.
var nounsShown = append([]string{"change", "binding", "decision", "question", "setting", "noun"}, releasebook.Nouns...)

func (p *Page) stamp(s page.Snapshot) string {
	return fmt.Sprintf("%d %q %s %d %d %d %s", page.Version(s, nounsShown...), s.Search(), s.FilterMode("*").ID, s.Now().Unix()/5, p.filter, p.sortBy, p.repo)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	if from := page.Version(s, releasebook.Nouns...); p.book == nil || from != p.from {
		p.book, p.from = releasebook.Read(s), from
	}
	if p.repo != "" && !slices.Contains(p.book.Repos(), p.repo) {
		p.repo = ""
	}
	all := buildReleaseEntries(s, p.book, p.repo)
	shown := filterAndSort(all, p.filter, p.sortBy, domain.CompileFilterMode(s.FilterMode("*"), s.Search()), s.Now())
	p.entries, p.summary = shown, computeSummary(shown, all)
	lines, running := make([]declarative.Line, len(shown)), false
	for i, entry := range shown {
		running = running || entry.status == "running"
		e := entry
		lines[i] = declarative.Line{Key: e.rel.ID(), Height: 2, Record: e.rel.Record(), Values: func() []value.Field { return rowValues(e, s.Now(), s.Starred(e.rel.Record())) }}
	}
	out := declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(len(all), p.summary, s) }}
	if running {
		out.Wake = s.Now().Add(5 * time.Second)
	}
	return out
}
