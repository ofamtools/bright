// Package pages hosts the searchable inventory of built-in and custom pages.
package pages

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

//go:embed view.json
var view []byte

var labels struct {
	Title, Empty, Preview, New, Pinned, Visible, Unpinned, Read, Updated, Created, Marked, Kind, Slug string
	Metrics, Facets, Sorts                                                                            []string
	Actions, Keys                                                                                     map[string]string
}

func init() {
	if err := json.Unmarshal(view, &labels); err != nil {
		panic(err)
	}
}

type Page struct {
	search                                                            *searchbox.Box
	rows                                                              []item
	counts                                                            [6]int
	at, top, columns, height, facet, sort, width, room, chrome, panel int
	epoch                                                             int64
	ready                                                             bool
	compact                                                           bool
	marked                                                            map[string]bool
}

// Spec registers the page. The keys in view.json are those that mean something else elsewhere. The
// others are in minor.page.pages.
func Spec() page.Spec {
	spec := page.Spec{New: func() page.Page { return &Page{search: searchbox.New(), columns: 1, marked: make(map[string]bool)} }}
	for _, key := range slices.Sorted(maps.Keys(labels.Keys)) {
		spec.Keys = append(spec.Keys, page.Key{Name: key, Mode: "normal", EndsCount: true, Intent: page.Command{Name: labels.Keys[key]}})
	}
	return spec
}

func (p *Page) chosen() (item, bool) {
	if p.at >= 0 && p.at < len(p.rows) {
		return p.rows[p.at], true
	}
	return item{}, false
}

func (p *Page) Facts(_ page.Snapshot) page.Facts {
	f := page.Facts{Search: p.search.Facts(), ModeFor: "page", NewKind: "page", Badge: page.Badge{Text: labels.Title, Color: "cyan"},
		Cursor: page.Cursor{At: p.at, Size: len(p.rows), Columns: p.columns, Chrome: p.chrome, RowHeight: p.height, InHistory: true, ViewTop: p.top, ViewBottom: min(len(p.rows), p.top+p.capacity()) - 1, HasViewport: len(p.rows) > 0}}
	f.SetAcross(p.at % p.columns)
	if row, ok := p.chosen(); ok && row.custom() {
		f.Focused, f.HasFocused = row.rec(), true
	}
	return f
}

func (p *Page) capacity() int { return max(1, (p.room-p.chrome)/max(1, p.height)) * p.columns }
func (p *Page) selectAt(i int) {
	p.at = max(0, min(i, len(p.rows)-1))
	p.top = min(p.top, p.at/p.columns*p.columns)
	p.top = max(p.top, (p.at/p.columns+1)*p.columns-p.capacity())
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch e := in.(type) {
	case page.Settle:
		p.width, p.room = e.W, e.H
		if !p.ready || p.epoch != page.Version(s, "page", "setting") {
			p.refresh(s, true)
		} else {
			p.layout()
			p.selectAt(p.at)
		}
	case page.Search:
		p.search.Do(e)
		p.refresh(s, false)
	case page.Select:
		p.selectAt(e.Index)
	case page.Column:
		next := p.at + e.Step
		if next >= 0 && next/p.columns == p.at/p.columns {
			p.selectAt(next)
		}
	case page.Wheel:
		p.selectAt(p.at + e.Delta*p.columns)
	case page.Show:
		return p.Do(page.Reveal{Record: e.Record}, s)
	case page.Reveal:
		if e.Record.Kind == "page" {
			p.facet = 0
			p.search.Do(page.Search{Op: "clear"})
			p.refresh(s, false)
			for i, r := range p.rows {
				if r.custom() && r.rec().ID == e.Record.ID {
					p.selectAt(i)
					break
				}
			}
		}
	case page.Click:
		switch e.Kind {
		case "pages.facet":
			p.facet = e.Index
			p.refresh(s, true)
		case "pages.card":
			p.selectAt(e.Index)
			if e.Double {
				return p.command("open", s)
			}
		case "pages.action":
			return p.command(e.ID, s)
		case "pages.badge":
			p.selectAt(e.Index)
			return p.command(e.ID, s)
		}
	case page.Command:
		if e.Name == "up" || e.Name == "down" {
			step := max(e.N, 1) * p.columns
			if e.Name == "up" {
				step = -step
			}
			p.selectAt(p.at + step)
			return nil
		}
		return p.command(e.Name, s)
	case page.Finished:
		p.refresh(s, true)
		if e.Err != nil {
			return []page.Effect{page.Status{Text: e.Err.Error(), IsErr: true}}
		}
	}
	return nil
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "next", "prev":
		step := 1
		if name == "prev" {
			step = -1
		}
		p.facet = (p.facet + step + len(labels.Facets)) % len(labels.Facets)
		p.refresh(s, true)
		return nil
	case "sort":
		p.sort = (p.sort + 1) % len(labels.Sorts)
		p.refresh(s, true)
		return nil
	case "new":
		return []page.Effect{page.Bound{Action: "record.create", Args: map[string]any{"kind": "page"}}}
	case "undo":
		return []page.Effect{page.Run{Action: "record.undo"}}
	}
	row, ok := p.chosen()
	if !ok {
		return nil
	}
	switch name {
	case "open":
		if row.custom() {
			return []page.Effect{page.Bound{Action: "page.open", Args: map[string]any{"id": row.rec().ID}}}
		}
		return []page.Effect{page.GoTo{Page: row.slugText()}}
	case "edit":
		if row.custom() {
			return []page.Effect{page.Form{Record: row.rec()}}
		}
		if r, ok := s.Record(domain.Ref{Kind: "setting", ID: row.settingKey()}); ok {
			return []page.Effect{page.Form{Record: r}}
		}
	case "mark":
		if p.marked[row.key()] {
			delete(p.marked, row.key())
		} else {
			p.marked[row.key()] = true
		}
	case "pin", "hide", "duplicate":
		var effects []page.Effect
		for _, r := range p.rows {
			if len(p.marked) > 0 && !p.marked[r.key()] || len(p.marked) == 0 && r.key() != row.key() {
				continue
			}
			if name == "duplicate" {
				if r.custom() {
					effects = append(effects, page.Run{Action: "record.duplicate", Args: map[string]any{"kind": "page", "id": r.rec().ID}})
				}
				continue
			}
			action := name
			if action == "pin" && r.isPinned() {
				action = "unpin"
			}
			if action == "hide" && r.isHidden() {
				action = "show"
			}
			effects = append(effects, page.Run{Action: "page." + action, Args: map[string]any{"page": r.key()}})
		}
		clear(p.marked)
		return effects
	}
	return nil
}
