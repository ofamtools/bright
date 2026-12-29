// Package undotree implements the Compare-style Visual Undo Tree page.
package undotree

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

const (
	minW, minH = 44, 10
	chromeRows = 6
)

// Page holds the strictly encapsulated UI state for the Undo tree page.
type Page struct {
	host   *declarative.Host
	filter int
	rows   []graphRow
	tree   domain.UndoTreeSnapshot
}

// Spec registers the Undo tree page and its normal-mode keys.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.View, "filter")),
		Keys: []page.Key{
			key("enter", page.Command{Name: "walk"}),
			key("x", page.Command{Name: "undo_node"}),
			key("a", page.Command{Name: "redo_node"}),
			key("o", page.Command{Name: "open_record"}),
			key("h", page.Command{Name: "sibling", N: -1}),
			key("left", page.Command{Name: "sibling", N: -1}),
			key("l", page.Command{Name: "sibling", N: 1}),
			key("right", page.Command{Name: "sibling", N: 1}),
			key("{", page.Command{Name: "fork", N: -1}),
			key("}", page.Command{Name: "fork", N: 1}),
			key("f", page.Command{Name: "filter", N: 1}),
			key("F", page.Command{Name: "filter", N: -1}),
		},
	}
}

func newPage() *Page {
	p := &Page{filter: filterAll}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList, MinW: minW, MinH: minH, Chrome: chromeRows,
		Margin: true, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"diffBody": p.drawDiffBody},
	})
	return p
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "⎇ Undo tree", Color: "violet"}
	f.Extra = map[string]string{"filter": filterKeys[p.filter]}
	if r, ok := p.focusedRow(); ok {
		f.Extra["nodeId"] = r.node.ID
		f.SetAcross(r.lane)
		if !r.isRoot && !r.node.Ref.IsZero() {
			if rec, found := s.Record(r.node.Ref); found {
				f.Focused, f.HasFocused = rec, true
			}
		}
	}
	return f
}

func (p *Page) focusedRow() (graphRow, bool) {
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.rows) {
		return p.rows[i], true
	}
	return graphRow{}, false
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Click:
		return p.click(in, s), true
	case page.Command:
		return p.command(in, s), true
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Action + ": " + in.Err.Error(), IsErr: true}}, true
		}
		return nil, true
	}
	return nil, false
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "filter":
		if idx := slices.Index(filterKeys[:], strings.ToLower(in.ID)); idx >= 0 {
			p.filter = idx
			p.host.Reset()
		}
	case "row":
		p.host.Do(page.Select{Index: in.Index}, s)
		if in.Double {
			return p.command(page.Command{Name: "walk"}, s)
		}
	case "action":
		return p.command(page.Command{Name: in.ID}, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "filter":
		p.filter = ((p.filter+cmp.Or(in.N, 1))%filterCount + filterCount) % filterCount
		p.host.Reset()
	case "sibling":
		step := cmp.Or(in.N, 1)
		if cur, ok := p.host.Current(); ok {
			if next := siblingRowIndex(p.rows, cur, step); next >= 0 {
				p.host.Select(next)
				return nil
			}
		}
		if step < 0 {
			return []page.Effect{page.FocusNav{}}
		}
	case "fork":
		if cur, ok := p.host.Current(); ok {
			if next := forkRowIndex(p.rows, cur, cmp.Or(in.N, 1)); next >= 0 {
				p.host.Select(next)
			}
		}
	case "walk":
		if r, ok := p.focusedRow(); ok {
			return []page.Effect{page.Run{Action: "record.undo_goto", Args: map[string]any{"nodeId": cmp.Or(r.node.ID, "root")}}}
		}
	case "undo_node":
		r, ok := p.focusedRow()
		if !ok || r.isRoot {
			return []page.Effect{page.Status{Text: "Select a change node to undo individually"}}
		}
		return []page.Effect{page.Run{Action: "record.undo_node", Args: map[string]any{"nodeId": r.node.ID}}}
	case "redo_node":
		r, ok := p.focusedRow()
		if !ok || r.isRoot {
			return []page.Effect{page.Status{Text: "Select a change node to re-apply individually"}}
		}
		return []page.Effect{page.Run{Action: "record.redo_node", Args: map[string]any{"nodeId": r.node.ID}}}
	case "step_undo":
		return []page.Effect{page.Run{Action: "record.undo"}}
	case "step_redo":
		return []page.Effect{page.Run{Action: "record.redo"}}
	case "open_record":
		r, ok := p.focusedRow()
		if !ok || r.isRoot || r.node.Ref.IsZero() {
			return []page.Effect{page.Status{Text: "No affected record on this node"}}
		}
		if rec, found := s.Record(r.node.Ref); found {
			return []page.Effect{page.Follow{Record: rec}}
		}
		return []page.Effect{page.Open{Ref: r.node.Ref}}
	}
	return nil
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s, value.Field{Name: "filter", Value: value.TextOf(filterKeys[p.filter])})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Filter string `json:"filter"`
	}
	if page.ReadKept(raw, &k) {
		if idx := slices.Index(filterKeys[:], strings.ToLower(k.Filter)); idx >= 0 {
			p.filter = idx
		}
	}
	p.host.Resume(raw, s)
}
