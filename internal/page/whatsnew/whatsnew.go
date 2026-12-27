// Package whatsnew is the What's new page: what each release changed, how to get there and
// which keys to try. The entries are change records that Bright makes from the changelog.
package whatsnew

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
)

// Page keeps where the cursor is, whether an entry is open and which entries are listed.
type Page struct {
	cursor       list.List
	open         bool       // the entry under the cursor is open
	onlyToTry    bool       // list only new and broken entries
	scroll       int        // first line of an open entry that does not fit
	shown        domain.Ref // the entry that enter went to: listed whatever the filter
	lastW, lastH int
	release      releaseView // the page of one release, over the list
	inside       bool        // the list is a part of About, which has a title and keys of its own
}

// Inside is the list as a part of About.
func Inside() *Page { return &Page{inside: true} }

// Restart goes back to the newest entry.
func (p *Page) Restart() { *p = Page{inside: p.inside, lastW: p.lastW, lastH: p.lastH} }

// search is what the list is narrowed to. About has no search of its own.
func (p *Page) search(s page.Snapshot) string {
	if p.inside {
		return ""
	}
	return s.Search()
}

// scope is where a click on the list belongs.
func (p *Page) scope() string {
	if p.inside {
		return "modal"
	}
	return "page"
}

// changesIn are the change records, with those that only the installed program has yet.
func changesIn(s page.Snapshot, search string) []domain.Record {
	if c, ok := s.(page.ReleaseChanges); ok {
		return c.Changes(search)
	}
	return s.Find("change", search)
}

// Spec registers the page.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{
		New: func() page.Page { return &Page{} },
		Keys: []page.Key{
			key("enter", page.Command{Name: "open"}),
			key("t", page.Command{Name: "try"}),
			key("w", page.Command{Name: "works"}),
			key("b", page.Command{Name: "broken"}),
			key("u", page.Command{Name: "new"}),
			key("S", page.Command{Name: "setting"}),
			key("tab", page.Command{Name: "filter"}),
			key("J", page.Command{Name: "down"}),
			key("K", page.Command{Name: "up"}),
			{Name: "space", Mode: "normal", When: "release", EndsCount: true, Intent: page.Command{Name: "toggle"}},
			{Name: "r", Mode: "normal", When: "release", EndsCount: true, Intent: page.Command{Name: "run"}},
		},
	}
}

// versionParts are the numbers of a version such as v0.3.86, for sorting.
func versionParts(v string) [3]int {
	var out [3]int
	for i, part := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3) {
		out[i], _ = strconv.Atoi(part)
	}
	return out
}

// place is where a change stands in its release: the number at the end of its ID.
func place(rec domain.Record) int {
	n, _ := strconv.Atoi(rec.ID[strings.LastIndexByte(rec.ID, '-')+1:])
	return n
}

func stateOf(rec domain.Record) string { return cmp.Or(rec.StringProp("state"), domain.ChangeNew) }

// entries are the listed changes: newest version first, in the order of the changelog.
func (p *Page) entries(s page.Snapshot) []domain.Record {
	recs := slices.Clone(changesIn(s, p.search(s)))
	if p.onlyToTry {
		recs = slices.DeleteFunc(recs, func(r domain.Record) bool {
			st := stateOf(r)
			return st != domain.ChangeNew && st != domain.ChangeBroken && r.Ref() != p.shown
		})
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		va, vb := versionParts(a.StringProp("version")), versionParts(b.StringProp("version"))
		return cmp.Or(slices.Compare(vb[:], va[:]), cmp.Compare(place(a), place(b)), cmp.Compare(a.ID, b.ID))
	})
	return recs
}

func (p *Page) focused(recs []domain.Record) (domain.Record, bool) {
	if len(recs) == 0 {
		return domain.Record{}, false
	}
	return recs[p.cursor.At(len(recs))], true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	if p.release.shown() {
		return p.release.facts(s)
	}
	recs := p.entries(s)
	n := len(recs)
	top, bottom := p.cursor.ViewRange(n)
	f := page.Facts{
		Cursor: page.Cursor{
			At: p.cursor.At(n), Size: n, Chrome: headLines + 1, RowHeight: 1,
			ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
		},
		Badge:   page.Badge{Text: "✦ What's new", Color: "sky"},
		ModeFor: "change",
		Extra:   map[string]string{},
	}
	if p.open && n > 0 {
		f.Extra["drawer"] = "open" // the shell sends esc to a page that says so
	}
	f.Focused, f.HasFocused = p.focused(recs)
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	_, on := releasesOn(s)
	if _, found := in.(page.Reveal); p.release.shown() && on && !found {
		return p.doRelease(in, s)
	}
	p.release.close()
	recs := p.entries(s)
	n := len(recs)
	var out []page.Effect
	switch in := in.(type) {
	case page.Select:
		p.shown = domain.Ref{}
		p.cursor.Select(in.Index, n)
		out = p.see(recs, s)
	case page.Reveal:
		p.shown = in.Record.Ref()
		recs = p.entries(s)
		if i := slices.IndexFunc(recs, func(r domain.Record) bool { return r.ID == in.Record.ID }); i >= 0 {
			p.cursor.Select(i, len(recs))
		}
	case page.Column:
		if rec, ok := p.focused(recs); ok && in.Step > 0 {
			p.openRelease(rec.StringProp("version"), s)
		}
	case page.JumpRoot:
		p.cursor.Select(list.JumpRootIndex(p.cursor.At(n), n, in.Delta, func(i int) bool { return firstOfVersion(recs, i) }), n)
		out = p.see(recs, s)
	case page.Show:
		if i := slices.IndexFunc(recs, func(r domain.Record) bool { return r.ID == in.Record.ID }); i >= 0 {
			p.cursor.Select(i, n)
		}
	case page.Click:
		if in.Kind == "version" {
			p.openRelease(in.ID, s)
		}
		if in.Kind == "row" {
			p.cursor.Select(in.Index, n)
			if in.Double {
				out = p.command("open", recs, s)
			} else {
				out = p.see(recs, s)
			}
		}
	case page.Wheel:
		p.scrollBy(in.Delta, recs, s)
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.cursor.SetScrolloff(in.Scrolloff)
	case page.Command:
		p.scrollBy(map[string]int{"down": 3, "up": -3}[in.Name], recs, s)
		switch {
		case in.Name == "release":
			p.openRelease(cmp.Or(in.Arg, ownRelease(s)), s)
		case in.Name == "update":
			out = Update(in.Arg)
		default:
			out = p.command(in.Name, recs, s)
		}
	}
	p.settle(len(p.entries(s)), recs, windowOf(s))
	return out
}

// scrollBy moves the text of the open entry, and stops at its end.
func (p *Page) scrollBy(delta int, recs []domain.Record, s page.Snapshot) {
	if rec, ok := p.focused(recs); ok {
		p.scrollEntry(delta, rec, s)
	}
}

func (p *Page) scrollEntry(delta int, rec domain.Record, s page.Snapshot) {
	if !p.open || delta == 0 {
		return
	}
	_, textW, bodyH := entrySize(p.lastW, p.lastH)
	last := len(entryLines(s, rec, textW, render.Palette{})) - bodyH
	p.scroll = max(0, min(p.scroll+delta, last))
}

// see marks the entry under the cursor as seen while entries are read one after the other. What
// this window does not have yet stays new: nobody could try it.
func (p *Page) see(recs []domain.Record, s page.Snapshot) []page.Effect {
	rec, ok := p.focused(recs)
	if !ok {
		return nil
	}
	return p.seeEntry(rec, s)
}

func (p *Page) seeEntry(rec domain.Record, s page.Snapshot) []page.Effect {
	p.scroll = 0
	if !p.open || stateOf(rec) != domain.ChangeNew || windowOf(s).newer(rec.StringProp("version")) {
		return nil
	}
	return []page.Effect{page.Patch{Ref: rec.Ref(), Props: map[string]any{"state": domain.ChangeSeen}}}
}

func (p *Page) command(name string, recs []domain.Record, s page.Snapshot) []page.Effect {
	switch name {
	case "filter":
		p.onlyToTry = !p.onlyToTry
		p.cursor.Reset()
		p.open = false
		return nil
	case "esc":
		p.open = false
		return nil
	case "down", "up": // a long entry on a small screen
		return nil // scrolled in Do, where the page knows how long the entry is
	}
	if rec, ok := p.focused(recs); ok {
		return p.entryCommand(name, rec, s)
	}
	return nil
}

// entryCommand does something with one change, in the list and on the page of a release.
func (p *Page) entryCommand(name string, rec domain.Record, s page.Snapshot) []page.Effect {
	switch name {
	case "open":
		if p.open {
			return p.entryCommand("try", rec, s)
		}
		p.open = true
		return p.seeEntry(rec, s)
	case "new":
		p.open = false // an open entry would become seen again at once
	}
	return ChangeCommand(name, rec, s, !p.inside)
}

// ChangeCommand does something with one change on any page: try, works, broken, new or setting. With see,
// the dialog of an update offers to show all that it brings. Its choice comes back as update, for Update.
func ChangeCommand(name string, rec domain.Record, s page.Snapshot, see bool) []page.Effect {
	mark := func(state string) []page.Effect {
		if windowOf(s).newer(rec.StringProp("version")) {
			if _, stored := s.Record(rec.Ref()); !stored {
				return []page.Effect{page.Status{Text: rec.StringProp("version") + " is not in the app you're running yet: update first, then mark it", IsErr: true}}
			}
		}
		return []page.Effect{page.Run{Action: "change.mark", Args: map[string]any{"id": rec.ID, "state": state}}}
	}
	switch name {
	case "try":
		if w := windowOf(s); w.newer(rec.StringProp("version")) {
			return w.updateFirst(rec.StringProp("version"), changesIn(s, ""), see)
		}
		if rec.StringProp("open") == "" {
			return []page.Effect{page.Status{Text: "This change has no page of its own: see what to look for", IsErr: true}}
		}
		return []page.Effect{page.Run{Action: "ui.change.try", Args: map[string]any{"id": rec.ID}}}
	case "works":
		return mark(domain.ChangeWorks)
	case "new":
		return mark(domain.ChangeNew)
	case "broken":
		return []page.Effect{page.Ask{Action: "change.mark", Args: map[string]any{"id": rec.ID, "state": domain.ChangeBroken}}}
	case "setting":
		if id := rec.StringProp("setting"); id != "" {
			return []page.Effect{page.Open{Ref: domain.Ref{Kind: "setting", ID: id}}}
		}
		return []page.Effect{page.Status{Text: "No setting turns this change off", IsErr: true}}
	}
	return nil
}

func (p *Page) settle(n int, recs []domain.Record, win window) {
	if n == 0 {
		p.open = false
	}
	if lay, ok := layoutFor(p.lastW, p.lastH); ok {
		border := win.border(recs)
		p.cursor.SettleHeightsWithScrolloff(len(recs), lay.rows, p.cursor.Scrolloff(), func(row int, first bool) int {
			return rowHeight(recs, border, row, first)
		})
	}
}

func firstOfVersion(recs []domain.Record, i int) bool {
	return i == 0 || i < len(recs) && recs[i].StringProp("version") != recs[i-1].StringProp("version")
}

// rowHeight is one line, and more for the version heading above it and for the line between
// what this window has, from row border on, and what it does not.
func rowHeight(recs []domain.Record, border, row int, first bool) int {
	switch {
	case first && row == border:
		return 3
	case first:
		return 2
	case row == border:
		return 5
	case firstOfVersion(recs, row):
		return 3
	}
	return 1
}
