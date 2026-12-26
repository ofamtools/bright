// Package system is the System page: what uses the processor, the memory and the disk, and how
// safe it is to stop or free each of them. It only shows what the shell hands it, and asks the
// shell for everything that changes something.
package system

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

const (
	sideParts = "parts"
	sideRows  = "rows"
)

var parts = []string{domain.PartCPU, domain.PartMemory, domain.PartDisk}

// line is one line of the list on the right.
type line struct {
	row   domain.SystemRow
	depth int
	open  bool
}

// Page keeps the chosen part, the row in each part, and which rows are open.
type Page struct {
	view   domain.SystemView
	loaded bool
	err    string

	side    string
	part    int
	lists   [3]list.List
	at      [3]string // the ID of the row, which stays the same when the order changes
	open    map[string]bool
	canOnly bool // show only what can be stopped or freed
	lines   []line
	w, h    int
}

func Spec() page.Spec {
	key := func(name, command, when string) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, Intent: page.Command{Name: command}}
	}
	const rows, inParts = "side == rows", "side == parts"
	return page.Spec{
		New:       func() page.Page { return &Page{side: sideRows, open: map[string]bool{}} },
		KeysFirst: true,
		Keys: []page.Key{
			key("l", "in", ""), key("right", "in", ""), key("h", "out", ""), key("left", "out", ""),
			key("tab", "side", ""), key("backtab", "side", ""), key("enter", "in", inParts), key("enter", "fold", rows),
			key("esc", "parts", rows),
			key("x", "act", ""), key("t", "trim", ""), key("r", "measure", ""), key("f", "filter", ""), key("a", "pane", ""),
		},
	}
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	extra := map[string]string{"side": p.side, "part": parts[p.part], "loaded": yes(p.loaded), "canOnly": yes(p.canOnly)}
	if row, ok := p.row(); ok {
		extra["row"], extra["safety"] = row.ID, row.Safety
	}
	f := page.Facts{Extra: extra, Badge: page.Badge{Text: "System", Color: "sky"}}
	if p.side == sideParts {
		f.Cursor = page.Cursor{At: p.part, Size: len(parts), RowHeight: 1, Chrome: 1, InHistory: true}
		return f
	}
	lay := p.layout()
	n := len(p.lines)
	top, bottom := p.lists[p.part].ViewRange(n)
	f.Cursor = page.Cursor{At: p.lists[p.part].At(n), Size: n, RowHeight: 1, Chrome: max(0, p.h-lay.rows), ViewTop: top, ViewBottom: bottom, HasViewport: n > 0, InHistory: true}
	return f
}

func yes(b bool) string {
	if b {
		return "true"
	}
	return ""
}

func (p *Page) row() (domain.SystemRow, bool) {
	if len(p.lines) == 0 {
		return domain.SystemRow{}, false
	}
	return p.lines[p.lists[p.part].At(len(p.lines))].row, true
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.ShowSystem:
		p.err = ""
		if in.Err != nil {
			p.err = in.Err.Error()
			return nil
		}
		p.view, p.loaded = in.View, true
		p.fill()
	case page.ShowSystemPart:
		if i := slices.Index(parts, in.Part); i >= 0 {
			p.show(i)
		}
	case page.Select:
		p.choose(in.Index)
	case page.Column:
		return p.command(map[bool]string{true: "in", false: "out"}[in.Step > 0], s)
	case page.Window:
		p.side = map[bool]string{true: sideRows, false: sideParts}[in.Step > 0]
	case page.Command:
		return p.command(in.Name, s)
	case page.Click:
		switch in.Kind {
		case "part":
			p.show(in.Index)
			p.side = sideParts
		case "row":
			p.side = sideRows
			p.choose(in.Index)
			if in.Double {
				return p.command("fold", s)
			}
		}
	case page.Wheel:
		p.lists[p.part].Move(in.Delta, len(p.lines))
		p.remember()
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.lists[p.part].SettleWithScrolloff(len(p.lines), p.layout().rows, in.Scrolloff)
	}
	return nil
}

func (p *Page) choose(i int) {
	if p.side == sideParts {
		p.show(max(0, min(i, len(parts)-1)))
		return
	}
	p.lists[p.part].Select(i, len(p.lines))
	p.remember()
}

func (p *Page) remember() {
	if row, ok := p.row(); ok {
		p.at[p.part] = row.ID
	}
}

func (p *Page) show(part int) {
	p.part = part
	p.fill()
}

// fill makes the lines again, and keeps the cursor on the same row wherever that went. When the
// row is gone, the cursor stays where it is in the list.
func (p *Page) fill() {
	p.lines = p.lines[:0:0]
	var add func(rows []domain.SystemRow, depth int)
	add = func(rows []domain.SystemRow, depth int) {
		for _, r := range rows {
			if p.canOnly && !canGo(r) {
				continue
			}
			open := p.open[r.ID] && len(r.Children) > 0
			p.lines = append(p.lines, line{row: r, depth: depth, open: open})
			if open {
				add(r.Children, depth+1)
			}
		}
	}
	add(p.view.Of(parts[p.part]), 0)
	if i := slices.IndexFunc(p.lines, func(l line) bool { return l.row.ID == p.at[p.part] }); i >= 0 {
		p.lists[p.part].Select(i, len(p.lines))
	} else if p.at[p.part] != "" {
		p.remember()
	}
}

// canGo reports whether something is offered for the row or for one below it.
func canGo(r domain.SystemRow) bool {
	return len(r.Verbs) > 0 || slices.ContainsFunc(r.Children, canGo)
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	row, ok := p.row()
	switch name {
	case "side":
		p.side = map[string]string{sideParts: sideRows, sideRows: sideParts}[p.side]
	case "parts":
		p.side = sideParts
	case "in":
		if p.side == sideParts {
			p.side = sideRows
		} else if ok && len(row.Children) > 0 && !p.open[row.ID] {
			p.open[row.ID] = true
			p.remember()
			p.fill()
		}
	case "out":
		if p.side == sideRows {
			p.close(row)
		}
	case "fold":
		if ok && len(row.Children) > 0 {
			p.remember()
			p.open[row.ID] = !p.open[row.ID]
			p.fill()
		}
	case "filter":
		p.canOnly = !p.canOnly
		p.fill()
	case "measure":
		return []page.Effect{page.Run{Action: "ui.system.measure"}}
	case "pane":
		if ok && row.PaneID != "" {
			if rec, found := s.Current(domain.Ref{Kind: "pane", ID: row.PaneID}); found {
				return []page.Effect{page.Follow{Record: rec}}
			}
		}
		return []page.Effect{page.Status{Text: "This does not belong to a pane"}}
	case "act", "trim":
		if p.side == sideRows && ok {
			return act(row, name == "trim")
		}
		return []page.Effect{page.Status{Text: "Choose a row first: l goes to the list"}}
	}
	return nil
}

// close folds the row or the one above it. On a row that has none it goes to the parts.
func (p *Page) close(row domain.SystemRow) {
	i := p.lists[p.part].At(len(p.lines))
	if len(p.lines) == 0 || p.lines[i].depth == 0 && !p.lines[i].open {
		p.side = sideParts
		return
	}
	if !p.lines[i].open {
		for depth := p.lines[i].depth; p.lines[i].depth >= depth; {
			i--
		}
		row = p.lines[i].row
	}
	delete(p.open, row.ID)
	p.at[p.part] = row.ID
	p.fill()
}

// act asks for what the row offers. The question with the facts comes from the shell.
func act(row domain.SystemRow, trim bool) []page.Effect {
	run := func(action string, args map[string]any) []page.Effect {
		return []page.Effect{page.Run{Action: action, Args: args}}
	}
	place := map[string]any{"row": row.ID}
	switch {
	case row.Offers(domain.SystemRevoke) && (trim || !row.Offers(domain.SystemAllow)):
		return run("system.revoke", place)
	case trim && row.Offers(domain.SystemTrim):
		return run("system.trim", place)
	case trim && len(row.Verbs) > 0:
		return []page.Effect{page.Status{Text: "Nothing to trim here: " + row.Name + " has no rule for what is too old"}}
	case row.Offers(domain.SystemKill), row.Offers(domain.SystemStop):
		return run("system.stop", map[string]any{"pid": row.PID, "started": row.Started.Format("2006-01-02T15:04:05Z07:00"), "force": row.Offers(domain.SystemKill)})
	case row.Offers(domain.SystemAllow):
		return run("system.allow", place)
	case row.Offers(domain.SystemFree):
		return run("system.free", place)
	case row.Offers(domain.SystemTrim):
		return run("system.trim", place)
	}
	return []page.Effect{page.Status{Text: row.Name + " is kept: " + strings.TrimSuffix(cmp.Or(row.Reason, "nothing is offered here"), ".")}}
}
