// Package agenttasks is the page of the work that the owner asked agents for. The list has each
// request in the words of the owner. What is nested in one of them stands beside the list: the
// prompts that it was found in, and what the agent said about its progress.
package agenttasks

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agenttasks/nested"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

const recordKind = "agent_task"

// The sides that the cursor can be on.
const (
	sideList = iota
	sideContext
	sideUpdates
	sides
)

// The hit zones, and the buttons of zoneDo by the command that they send.
const (
	zoneFilter  = "agent_task_filter"
	zoneCard    = "agent_task_card"
	zoneDo      = "agent_task_do"
	zonePane    = "agent_task_pane"
	zoneContext = "agent_task_context"
	zoneUpdates = "agent_task_updates"
)

// Page holds where the cursor is, what the list leaves out, and what was made of the records.
type Page struct {
	host           *declarative.Host
	rows           list.List
	filter, sortBy string
	selected       string
	side           int
	w, h, listW    int
	drawAt         int
	drawHas        bool
	drawLive       bool
	drawTask       task
	detail         [sides]nested.Box // of the lists beside the first one

	stamp, choice string // what tasks and shown were made from
	tasks, shown  []task
}

// Spec registers the page. Its keys are the bindings of minor.page.agent_tasks.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "cycle_filter"), cycles.Stepping(cycles.View, "cycle_filter")),
	}
}

// read makes the list again only when a record, a name or a choice is another.
func (p *Page) read(s page.Snapshot) []task {
	if s == nil {
		return nil
	}
	stamp := fmt.Sprint(page.Version(s, recordKind, "pane"))
	if stamp != p.stamp {
		p.tasks = p.tasks[:0:0]
		for rec := range s.Records(recordKind) {
			if !rec.BoolProp("archived") {
				p.tasks = append(p.tasks, newTask(rec, s))
			}
		}
	}
	mode, search := searchbox.Mode(s, recordKind), s.Search()
	choice := fmt.Sprint(stamp, "\n", p.filter, "\n", p.sortBy, "\n", mode, "\n", search)
	if stamp != p.stamp || choice != p.choice {
		match := domain.CompileFilterMode(mode, search)
		p.shown = p.shown[:0:0]
		for _, t := range p.tasks {
			if t.in(p.filter) && t.found(match, search) {
				p.shown = append(p.shown, t)
			}
		}
		slices.SortStableFunc(p.shown, ordering(p.sortBy))
	}
	p.stamp, p.choice = stamp, choice
	return p.shown
}

// current is the task with the cursor. The cursor stays on its record when the order changes.
func (p *Page) current(s page.Snapshot) (task, int, bool) {
	shown := p.read(s)
	if len(shown) == 0 {
		return task{}, 0, false
	}
	at := slices.IndexFunc(shown, func(t task) bool { return t.id() == p.selected })
	if at < 0 {
		at = p.rows.At(len(shown))
		p.choose(shown[at].id())
	}
	p.rows.Select(at, len(shown))
	return shown[at], at, true
}

func (p *Page) choose(id string) {
	if id != p.selected {
		p.selected, p.detail = id, [sides]nested.Box{}
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	t, at, ok := p.current(s)
	f := page.Facts{
		Badge: page.Badge{Text: "◇ Agent tasks", Color: "teal"}, ModeFor: recordKind, NewKind: recordKind,
		Focused: t.record(), HasFocused: ok,
		Extra: map[string]string{"filter": p.filter, "sort": p.sortBy, "side": [sides]string{"list", "context", "updates"}[p.side]},
	}
	first, last := p.rows.ViewRange(len(p.shown))
	f.Cursor = page.Cursor{At: at, Size: len(p.shown), RowHeight: p.tallestCard(s), ViewTop: first, ViewBottom: last, HasViewport: ok}
	if p.side != sideList {
		f.Cursor = page.Cursor{At: p.detail[p.side].At(), Size: t.stops(p.side)}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h = in.W, in.H
		if _, _, ok := p.current(s); !ok {
			p.side = sideList
		}
		p.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		p.rows.SettleWithScrolloff(len(p.shown), max(1, p.listHeight()/p.tallestCard(s)), in.Scrolloff)
	case page.Select:
		p.selectRow(in.Index, s)
	case page.Column:
		p.toSide(p.side+in.Step, s)
	case page.Window:
		if !in.Vertical {
			p.toSide(p.side+in.Step, s)
		}
	case page.Show:
		if in.Record.Kind == recordKind && in.Record.ID != "" {
			p.choose(in.Record.ID)
		}
	case page.Reveal:
		if in.Record.Kind == recordKind && in.Record.ID != "" {
			p.filter, p.side = filterAll, sideList
			p.choose(in.Record.ID)
			rec := in.Record
			if rec.Props == nil && s != nil {
				if full, ok := s.Record(rec.Ref()); ok {
					rec = full
				}
			}
			if readEff, ok := page.RecordReadEffect(s, rec); ok {
				return []page.Effect{readEff}
			}
		}
	case page.Wheel:
		p.wheel(in, s)
	case page.Click:
		return p.click(in, s)
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) selectRow(i int, s page.Snapshot) {
	t, _, ok := p.current(s)
	switch {
	case !ok:
	case p.side != sideList:
		p.detail[p.side].Pick(i, t.stops(p.side))
	default:
		p.rows.Select(i, len(p.shown))
		p.choose(p.shown[p.rows.At(len(p.shown))].id())
	}
}

// toSide goes to the list, the prompts or the updates, as far as there is something there.
func (p *Page) toSide(side int, s page.Snapshot) {
	side = max(sideList, min(side, sides-1))
	if t, _, ok := p.current(s); side == sideList || ok && t.stops(side) > 0 {
		p.side = side
	} else if ok && side == sideContext && p.side == sideList && t.stops(sideUpdates) > 0 {
		p.side = sideUpdates
	} else if side == sideContext {
		p.side = sideList
	}
}

func (p *Page) wheel(in page.Wheel, s page.Snapshot) {
	switch in.Kind {
	case zoneContext:
		p.detail[sideContext].Scroll(in.Delta)
	case zoneUpdates:
		p.detail[sideUpdates].Scroll(in.Delta)
	case nested.ZoneOpen: // a link in one of the two boxes
	default:
		if _, at, ok := p.current(s); ok {
			p.rows.Select(at+in.Delta, len(p.shown))
			p.choose(p.shown[p.rows.At(len(p.shown))].id())
		}
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case zoneFilter:
		p.filter, p.side = in.ID, sideList
	case zoneDo:
		return p.command(page.Command{Name: in.ID, N: 1}, s)
	case zoneCard:
		p.side = sideList
		p.choose(in.ID)
		if in.Double {
			effs := follow(domain.Ref{Kind: recordKind, ID: in.ID}, s)
			if t, _, ok := p.current(s); ok && t.id() == in.ID {
				if readEff, ok := page.RecordReadEffect(s, t.record()); ok {
					effs = append(effs, readEff)
				}
			}
			return effs
		}
	case zoneContext, zoneUpdates:
		side := map[string]int{zoneContext: sideContext, zoneUpdates: sideUpdates}[in.Kind]
		if p.toSide(side, s); in.Index >= 0 && p.side == side {
			p.selectRow(in.Index, s)
		}
	case zonePane:
		return follow(domain.Ref{Kind: "pane", ID: in.ID}, s)
	case nested.ZoneOpen:
		if kind, id, ok := strings.Cut(in.ID, ":"); ok {
			return follow(domain.Ref{Kind: kind, ID: id}, s)
		}
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "cycle_filter":
		at := slices.IndexFunc(filters, func(f filter) bool { return f.id == p.filter })
		n := len(filters)
		p.filter, p.side = filters[((max(0, at)+stepOf(in.N))%n+n)%n].id, sideList
		return nil
	case "filter":
		if slices.ContainsFunc(filters, func(f filter) bool { return f.id == in.Arg }) {
			p.filter, p.side = in.Arg, sideList
			return nil
		}
		return refuse("There is no filter " + in.Arg)
	case "sort":
		at := slices.Index(sorts, p.sortBy)
		p.sortBy = sorts[(max(0, at)+1)%len(sorts)]
		return nil
	case "create":
		return []page.Effect{page.Bound{Action: "record.create", Args: map[string]any{"kind": recordKind}}}
	}
	t, _, ok := p.current(s)
	if !ok {
		return refuse("No agent task is selected")
	}
	rec := t.record()
	args := map[string]any{"kind": rec.Kind, "id": rec.ID}
	switch in.Name {
	case "scroll":
		p.detail[max(sideContext, p.side)].Scroll(in.N)
	case "read":
		unread := !rec.BoolProp("unread")
		text := map[bool]string{true: "Marked unread", false: "Marked read"}[unread]
		return []page.Effect{page.Patch{Ref: rec.Ref(), Props: map[string]any{"unread": unread}, Status: true}, page.Status{Text: text}}
	case "open":
		effs := follow(rec.Ref(), s)
		if readEff, ok := page.RecordReadEffect(s, rec); ok {
			effs = append(effs, readEff)
		}
		return effs
	case "reply":
		pane, ok := s.Current(domain.Ref{Kind: "pane", ID: t.pane()})
		if t.pane() == "" || !ok {
			return refuse("The pane of this task is gone")
		}
		effs := []page.Effect{page.Reply{Record: pane}}
		if readEff, ok := page.RecordReadEffect(s, rec); ok {
			effs = append(effs, readEff)
		}
		return effs
	case "open_pane":
		effs := follow(domain.Ref{Kind: "pane", ID: t.pane()}, s)
		if readEff, ok := page.RecordReadEffect(s, rec); ok {
			effs = append(effs, readEff)
		}
		return effs
	case "open_turn":
		effs := follow(domain.Ref{Kind: "turn", ID: t.turn(p.side, p.detail[p.side].At())}, s)
		if readEff, ok := page.RecordReadEffect(s, rec); ok {
			effs = append(effs, readEff)
		}
		return effs
	case "edit":
		return []page.Effect{page.Form{Record: rec}}
	case "star":
		return []page.Effect{page.Bound{Action: "record.toggle_star", Args: args}}
	case "delete":
		return []page.Effect{page.Bound{Action: "record.delete", Args: args}}
	}
	return nil
}

func stepOf(n int) int {
	if n == 0 {
		return 1
	}
	return n
}

func follow(ref domain.Ref, s page.Snapshot) []page.Effect {
	if ref.ID == "" {
		return refuse("No " + ref.Kind + " is linked to this")
	}
	if ref.Kind == "pane" {
		if _, ok := s.Current(ref); !ok {
			return refuse("This pane is gone")
		}
	}
	return []page.Effect{page.Open{Ref: ref}}
}

func refuse(why string) []page.Effect { return []page.Effect{page.Status{Text: why, IsErr: true}} }

func (p *Page) Keep(page.Snapshot) any {
	return map[string]string{"filter": p.filter, "sort": p.sortBy, "selected": p.selected}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k map[string]string
	if !page.ReadKept(raw, &k) {
		return
	}
	p.command(page.Command{Name: "filter", Arg: k["filter"]}, s)
	if slices.Contains(sorts, k["sort"]) {
		p.sortBy = k["sort"]
	}
	p.choose(k["selected"])
}
