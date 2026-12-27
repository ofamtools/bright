// Package helpers is the Helpers page: every AI call that Bright makes by itself, what it was
// asked, what it answered and what it used. It only shows what the shell hands it.
package helpers

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

// The parts of the list that f shows.
const (
	showAll    = "all"
	showAtWork = "at work"
	showWrong  = "went wrong"
)

const groupBright = "bright"

// row is one line of the list. A kind without a call that runs has its last call, if any. The
// first row of a group has the title of the group above it; a hidden group has only that one.
type row struct {
	group, title, note string
	kind               string // set for a kind of call that does not run now
	call               domain.AICall
	hidden             bool
	first              bool
}

func keyOf(r row) string {
	switch {
	case r.hidden:
		return "group " + r.group
	case r.kind != "":
		return "kind " + r.kind
	}
	return strconv.FormatInt(r.call.ID, 10)
}

// Page keeps the chosen line, the hidden groups and the call that is open.
type Page struct {
	view   domain.AIOverview
	loaded bool
	err    string

	rows   []row
	cursor list.List
	at     string // the line that the cursor is on, wherever it goes
	hidden map[string]bool
	show   string
	search string
	match  domain.FilterMatcher

	open   int64 // the call that is open, or 0
	call   domain.AICall
	whole  bool // all of its texts
	scroll int
	w, h   int
	back   *kept // where it was before an update, until the calls are read
}

func Spec() page.Spec {
	const inList, inCall = "side == list", "side == call"
	key := func(name, command, when string) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New: func() page.Page { return &Page{hidden: map[string]bool{}, show: showAll} },
		Keys: []page.Key{
			key("enter", "open", inList), key("l", "open", inList), key("right", "open", inList),
			key("space", "fold", inList), key("f", "show", inList),
			key("esc", "back", inCall), key("h", "back", inCall), key("left", "back", inCall),
			key("o", "whole", inCall), key("enter", "whole", inCall),
			key("x", "stop", ""), key("a", "about", ""),
		},
		KeysFirst: true,
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	extra := map[string]string{"side": "list"}
	if p.open > 0 {
		extra["side"], extra["open"] = "call", strconv.FormatInt(p.open, 10)
		if p.call.ID != p.open && p.err == "" {
			extra["waits"] = "true"
		}
	}
	f := page.Facts{Extra: extra, Badge: page.Badge{Text: "Helpers", Color: "violet"}, About: p.about(s.Now())}
	if p.open > 0 {
		f.Cursor = page.Cursor{At: p.scroll, Size: p.lastScroll() + 1, RowHeight: 1, Chrome: headLines + 2}
		return f
	}
	f.ModeFor = "*"
	n := len(p.rows)
	top, bottom := p.cursor.ViewRange(n)
	f.Cursor = page.Cursor{At: p.cursor.At(n), Size: n, RowHeight: 1, Chrome: headLines + 4, ViewTop: top, ViewBottom: bottom, HasViewport: true}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.ShowHelpers:
		p.take(in)
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.cursor.SetScrolloff(in.Scrolloff)
		p.search = strings.TrimSpace(s.Search())
		p.match = domain.CompileFilterMode(searchbox.Mode(s, "*"), p.search)
	case page.Select:
		p.choose(in.Index)
	case page.JumpRoot:
		n := len(p.rows)
		p.choose(list.JumpRootIndex(p.cursor.At(n), n, in.Delta, func(i int) bool { return p.rows[i].first }))
	case page.Wheel:
		if p.open > 0 {
			p.choose(p.scroll + in.Delta)
		} else {
			p.choose(p.cursor.At(len(p.rows)) + in.Delta)
		}
	case page.Click:
		if in.Kind == "row" {
			p.choose(in.Index)
			if in.Double {
				out = p.command("open")
			}
		}
	case page.Command:
		out = p.command(in.Name)
	}
	p.fill(s.Now())
	return out
}

func (p *Page) take(in page.ShowHelpers) {
	p.err = ""
	if in.Err != nil {
		p.err = in.Err.Error()
		return
	}
	p.view, p.loaded = in.View, true
	if in.Open.ID == p.open {
		p.call = in.Open
	}
	p.goBack()
}

func (p *Page) choose(i int) {
	if p.open > 0 {
		p.scroll = max(0, min(i, p.lastScroll()))
		return
	}
	p.cursor.Select(i, len(p.rows))
	if r, ok := p.row(); ok {
		p.at = keyOf(r)
	}
}

func (p *Page) row() (row, bool) {
	if len(p.rows) == 0 {
		return row{}, false
	}
	return p.rows[p.cursor.At(len(p.rows))], true
}

// focused is the call that a key is about.
func (p *Page) focused() (domain.AICall, bool) {
	if p.open > 0 {
		return p.call, p.call.ID == p.open
	}
	r, ok := p.row()
	return r.call, ok && r.call.ID > 0 && !r.hidden
}

func (p *Page) command(name string) []page.Effect {
	r, hasRow := p.row()
	call, ok := p.focused()
	status := func(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }
	switch name {
	case "open":
		switch {
		case hasRow && r.hidden:
			delete(p.hidden, r.group)
			p.at = ""
		case ok:
			p.open, p.call, p.whole, p.scroll = call.ID, domain.AICall{}, false, 0
		case hasRow:
			return status("No call of this kind yet")
		}
	case "fold":
		if hasRow {
			p.hidden[r.group] = !p.hidden[r.group]
			p.at = ""
			if p.hidden[r.group] {
				p.at = "group " + r.group
			}
		}
	case "show":
		p.show = map[string]string{showAll: showAtWork, showAtWork: showWrong, showWrong: showAll}[p.show]
	case "back":
		if p.whole {
			p.whole, p.scroll = false, 0
		} else {
			p.open, p.call = 0, domain.AICall{}
		}
	case "whole":
		p.whole, p.scroll = !p.whole, 0
	case "stop":
		if !ok || call.State != domain.AIRunning {
			return status("This does not run now")
		}
		return []page.Effect{page.Bound{Action: "helper.stop", Args: map[string]any{"number": strconv.FormatInt(call.ID, 10)}}}
	case "about":
		if !ok || len(call.Refs) == 0 {
			return status("There is nothing to go to")
		}
		return []page.Effect{page.Open{Ref: call.Refs[0]}}
	}
	return nil
}

// fill makes the lines again and keeps the cursor on its line. When that is gone, the cursor
// stays where it is in the list.
func (p *Page) fill(now time.Time) {
	p.rows = nil
	groups := map[string]int{}
	add := func(r row) {
		groups[r.group]++
		r.first = groups[r.group] == 1
		if r.hidden = p.hidden[r.group]; r.hidden && !r.first {
			return
		}
		p.rows = append(p.rows, r)
	}
	p.fillRuns(add)
	p.fillBright(add)
	today, yesterday := now.Local().Format(time.DateOnly), now.Local().AddDate(0, 0, -1).Format(time.DateOnly)
	for _, c := range p.view.Calls {
		if c.State == domain.AIRunning || p.show == showAtWork || !p.wanted(c) {
			continue
		}
		at := c.StartedAt.Local()
		day, title := at.Format(time.DateOnly), strings.ToUpper(at.Format("Mon Jan 2"))
		switch day {
		case today:
			title = "EARLIER TODAY"
		case yesterday:
			title = "YESTERDAY"
		}
		add(row{group: day, title: title, call: c})
	}
	for i, r := range p.rows {
		if r.first && r.note == "" {
			p.rows[i].note = strconv.Itoa(groups[r.group])
		}
	}
	if i := slices.IndexFunc(p.rows, func(r row) bool { return keyOf(r) == p.at }); i >= 0 {
		p.cursor.Select(i, len(p.rows))
	} else if r, ok := p.row(); ok {
		p.at = keyOf(r)
	}
	p.cursor.SettleHeights(len(p.rows), p.listLines(), p.rowHeight)
	p.scroll = max(0, min(p.scroll, p.lastScroll()))
}

// fillRuns adds the helpers of each pipeline run that has one at work now.
func (p *Page) fillRuns(add func(row)) {
	var runs []string
	for _, c := range p.view.Calls {
		if c.RunID != "" && c.State == domain.AIRunning && !slices.Contains(runs, c.RunID) {
			runs = append(runs, c.RunID)
		}
	}
	for _, run := range runs {
		for _, c := range p.view.Calls {
			if c.RunID == run && c.State == domain.AIRunning && p.wanted(c) {
				note := c.Size
				if c.Most > 0 {
					note = strings.TrimSpace(fmt.Sprintf("%s  %d of %d helpers", c.Size, p.used(run), c.Most))
				}
				add(row{group: "run " + run, title: cmp.Or(c.Run, "A pipeline"), note: note, call: c})
			}
		}
	}
}

func (p *Page) used(run string) int {
	n := 0
	for _, c := range p.view.Calls {
		if c.RunID == run {
			n = max(n, c.Nth)
		}
	}
	return n
}

// fillBright adds what Bright asks itself: each call that runs, and one line for each kind that
// does not.
func (p *Page) fillBright(add func(row)) {
	today := 0
	for _, k := range p.view.Kinds {
		today += k.Today
	}
	for _, kind := range p.view.Kinds {
		r := row{group: groupBright, title: "BRIGHT ITSELF", note: fmt.Sprintf("%d today", today)}
		runs := false
		for _, c := range p.view.Calls {
			if c.Kind != kind.Kind {
				continue
			}
			if c.State != domain.AIRunning {
				if r.call.ID == 0 {
					r.call = c
				}
				continue
			}
			runs = true
			if p.wanted(c) {
				one := r
				one.call = c
				add(one)
			}
		}
		if r.kind = kind.Kind; !runs && p.show == showAll && p.findsKind(p.match, kind.Kind, kind.Note) {
			add(r)
		}
	}
}

func (p *Page) wanted(c domain.AICall) bool {
	if p.show == showWrong && !wrong(c) {
		return false
	}
	return p.finds(p.match, c)
}

func (p *Page) finds(match domain.FilterMatcher, c domain.AICall) bool {
	return searchbox.Matches(match, p.search, c.Title(), c.About, c.StartedBy, c.Model, c.Result, c.Error, c.State, c.Run)
}

func (p *Page) findsKind(match domain.FilterMatcher, kind, note string) bool {
	return searchbox.Matches(match, p.search, domain.AIKindName(kind), note)
}

// Found are the rows that match. A call that is open is read, not searched.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	if p.open != 0 {
		return nil, true
	}
	for i, r := range p.rows {
		ok := false
		if r.kind != "" {
			ok = p.findsKind(match, r.kind, p.view.Kind(r.kind).Note)
		} else {
			ok = p.finds(match, r.call)
		}
		if ok {
			found = append(found, i)
		}
	}
	return found, true
}

func wrong(c domain.AICall) bool {
	return c.State == domain.AIFailed || c.State == domain.AIUnfinished
}
