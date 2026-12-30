// Package whatsnew is the What's new page: what each release changed, how to get there and
// which keys to try. The entries are change records that Bright makes from the changelog.
// How it looks is in view.json.
package whatsnew

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/here"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	headLines = 4 // title, hint, a blank line and the column names
	labelW    = 11
)

// LeastRows is the height below which there is no list.
const LeastRows = headLines + 4

func viewPart(name string) []byte {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &all); err != nil {
		panic("whatsnew view.json: " + err.Error())
	}
	return all[name]
}

// Page keeps where the cursor is, whether an entry is open and which entries are listed.
type Page struct {
	host, entryHost, relHost *declarative.Host
	recs                     []domain.Record
	open                     bool       // the entry under the cursor is open
	onlyToTry                bool       // list only new and broken entries
	scroll                   int        // first line of an open entry that does not fit
	shown                    domain.Ref // the entry that enter went to: listed whatever the filter
	tabbed                   bool
	inside                   bool // the list is a part of About, which has a title and keys of its own
	relVersion               string
	relRows                  []releaseRow
	relShelf                 Shelf
	relOpen                  bool
}

// Inside is the list as a part of About.
func Inside() *Page {
	p := &Page{inside: true, relShelf: NewShelf()}
	p.ensureHosts()
	return p
}

// Restart goes back to the newest entry.
func (p *Page) Restart() {
	inside := p.inside
	*p = Page{inside: inside, relShelf: NewShelf()}
	p.ensureHosts()
}

func (p *Page) ensureHosts() {
	if p.host != nil {
		return
	}
	if p.relShelf == (Shelf{}) {
		p.relShelf = NewShelf()
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	scope := "page"
	if p.inside {
		scope = "modal"
	}
	p.host = declarative.New(declarative.Spec{
		View: viewPart("list"), Arrange: presenter.NewTable, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 40, MinH: LeastRows, Chrome: headLines + 1, Margin: true,
		Stamp: p.listStamp, Read: p.readList, Do: p.doList, Scope: scope,
	})
	p.entryHost = declarative.New(declarative.Spec{
		View: viewPart("entry"), Arrange: presenter.NewList,
		MinW: 20, MinH: 6, Read: p.readEntry, Do: noop, Scope: scope,
	})
	p.relHost = declarative.New(declarative.Spec{
		View: viewPart("release"), Arrange: presenter.NewTable, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 40, MinH: relHead + relFoot + 3, Chrome: relHead + relFoot, Margin: true,
		Read: p.readRelease, Do: p.doReleaseHost, Moved: func() { p.relShelf.Unmark() }, Scope: scope,
		Painters: map[string]declarative.Painter{"change": p.paintRelChange, "thing": p.paintRelThing, "about": p.paintRelAbout},
	})
}

// search is what the list is narrowed to. About has no search of its own.
func (p *Page) search(s page.Snapshot) string {
	if p.inside || s == nil {
		return ""
	}
	return s.Search()
}

func (p *Page) listStamp(s page.Snapshot) string {
	if s == nil {
		return ""
	}
	if _, ok := s.(interface{ RecordsVersion(string) int64 }); !ok {
		return ""
	}
	win := p.winOf(s)
	search := p.search(s)
	return fmt.Sprintf("%d|%t|%t|%q|%s|%s|%t|%d",
		page.Version(s, "change", "release", "binding", "task", "setting", "noun"), p.onlyToTry, p.inside, search, p.shown.String(),
		win.version(), win.highlight, len(changesIn(s, search)))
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
		New: func() page.Page {
			p := &Page{relShelf: NewShelf()}
			p.ensureHosts()
			return p
		},
		Cycles: cycles.All(cycles.Stepping(cycles.View, "filter")),
		Keys: []page.Key{
			key("enter", page.Command{Name: "open"}),
			key("t y", page.Command{Name: "try"}),
			{Name: "t", Mode: "normal", When: "inside", EndsCount: true, Intent: page.Command{Name: "try"}},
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

// tryKey goes to a change. About is a window that knows single keys only, so it is t there.
func (p *Page) tryKey() string {
	if p.inside {
		return "t"
	}
	return "t y"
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
		va, vb := here.Parts(a.StringProp("version")), here.Parts(b.StringProp("version"))
		return cmp.Or(slices.Compare(vb[:], va[:]), cmp.Compare(place(a), place(b)), cmp.Compare(a.ID, b.ID))
	})
	return recs
}

func (p *Page) focused() (domain.Record, bool) {
	if i, ok := p.host.Current(); ok && i < len(p.recs) {
		return p.recs[i], true
	}
	return domain.Record{}, false
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.ensureHosts()
	if p.relVersion != "" {
		return p.relFacts(s)
	}
	p.host.Refresh(s)
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "✦ What's new", Color: "sky"}
	f.ModeFor = "change"
	f.Extra = map[string]string{}
	if p.inside {
		f.Extra["inside"] = "true"
	}
	if p.open && len(p.recs) > 0 {
		f.Extra["drawer"] = "open"
	}
	f.Focused, f.HasFocused = p.focused()
	return f
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.ensureHosts()
	p.tabbed = c.Tabbed
	if p.relVersion != "" {
		p.drawRelease(c, s)
		return
	}
	p.host.Refresh(s)
	p.host.Draw(c, s)
	if !p.open || c.Area.W < 40 || c.Area.H < LeastRows {
		return
	}
	if _, ok := p.focused(); !ok {
		return
	}
	dw, _, _ := entrySize(c.Area.W, c.Area.H)
	sub := c
	sub.Area = render.Rect{X: c.Area.X + c.Area.W - dw, Y: c.Area.Y + headLines - 1, W: dw, H: c.Area.H - headLines + 1}
	p.entryHost.Do(page.Settle{W: sub.Area.W, H: sub.Area.H}, s)
	p.entryHost.Draw(sub, s)
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensureHosts()
	_, on := releasesOn(s)
	if _, found := in.(page.Reveal); p.relVersion != "" && on && !found {
		return p.doRelease(in, s)
	}
	p.relVersion = ""
	out := p.host.Do(in, s)
	switch in.(type) {
	case page.Select, page.JumpRoot:
		out = append(out, p.see(s)...)
	}
	if len(p.recs) == 0 {
		p.open = false
	}
	return out
}

func (p *Page) doList(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Select:
		p.shown = domain.Ref{}
		return nil, false
	case page.Reveal:
		p.shown = in.Record.Ref()
		p.host.Refresh(s)
		p.host.Focus(in.Record.ID)
		return nil, true
	case page.Column:
		if rec, ok := p.focused(); ok && in.Step > 0 {
			p.openRelease(rec.StringProp("version"), s)
		}
		return nil, true
	case page.Show:
		p.host.Focus(in.Record.ID)
		return nil, true
	case page.Click:
		if in.Kind == "version" {
			p.openRelease(in.ID, s)
			return nil, true
		}
		if in.Kind == "row" {
			p.host.Do(page.Select{Index: in.Index}, s)
			if in.Double {
				return p.command("open", s), true
			}
			return p.see(s), true
		}
		return nil, true
	case page.Wheel:
		p.scrollBy(in.Delta, s)
		return nil, true
	case page.Command:
		if delta := map[string]int{"down": 3, "up": -3}[in.Name]; delta != 0 {
			p.scrollBy(delta, s)
			return nil, true
		}
		switch in.Name {
		case "release":
			p.openRelease(cmp.Or(in.Arg, ownRelease(s)), s)
			return nil, true
		case "update":
			return Update(in.Arg), true
		default:
			return p.command(in.Name, s), true
		}
	}
	return nil, false
}

func (p *Page) Keep(s page.Snapshot) any {
	p.ensureHosts()
	own := []value.Field{
		declarative.Flag("open", p.open),
		declarative.Flag("onlyToTry", p.onlyToTry),
		{Name: "scroll", Value: value.IntOf(p.scroll)},
		declarative.Text("shownKind", p.shown.Kind),
		declarative.Text("shownId", p.shown.ID),
	}
	if p.relVersion != "" {
		own = append(own,
			declarative.Text("relVersion", p.relVersion),
			value.Field{Name: "rel", Value: value.ObjectOf(p.relHost.Keep(s)...)},
		)
	}
	return p.host.Keep(s, own...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	p.ensureHosts()
	var k struct {
		Row                list.Kept
		Open, OnlyToTry    bool
		Scroll             int
		ShownKind, ShownId string
		RelVersion         string
		Rel                json.RawMessage
		Shown              domain.Ref
		Release            *struct{ Version string }
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.onlyToTry = k.OnlyToTry
	if k.ShownId != "" {
		p.shown = domain.Ref{Kind: k.ShownKind, ID: k.ShownId}
	} else {
		p.shown = k.Shown
	}
	p.host.Resume(raw, s)
	if rec, ok := p.focused(); k.Open && ok && rec.ID == k.Row.ID {
		p.open, p.scroll = true, max(0, k.Scroll)
	}
	ver := cmp.Or(k.RelVersion, "")
	if ver == "" && k.Release != nil {
		ver = k.Release.Version
	}
	if ver != "" {
		p.relVersion, p.relShelf = ver, NewShelf()
		p.relHost.Reset()
		if len(k.Rel) > 0 {
			p.relHost.Resume(k.Rel, s)
		} else {
			p.relHost.Refresh(s)
		}
		if len(p.relRows) == 0 {
			p.relVersion = ""
		}
	}
}

// size is what the view in sight has to draw on: only that one is told about a new size.
func (p *Page) size() (w, h int) {
	if p.relVersion != "" {
		return p.relHost.Size()
	}
	return p.host.Size()
}

// scrollBy moves the text of the open entry, and stops at its end.
func (p *Page) scrollBy(delta int, s page.Snapshot) {
	if rec, ok := p.focused(); ok {
		p.scrollEntry(delta, rec, s)
	}
}

func (p *Page) scrollEntry(delta int, rec domain.Record, s page.Snapshot) {
	if !p.open || delta == 0 {
		return
	}
	w, h := p.size()
	_, textW, bodyH := entrySize(w, h)
	last := len(entryLines(s, rec, textW)) - bodyH
	p.scroll = max(0, min(p.scroll+delta, last))
}

// see marks the entry under the cursor as seen while entries are read one after the other. What
// this window does not have yet stays new: nobody could try it.
func (p *Page) see(s page.Snapshot) []page.Effect {
	rec, ok := p.focused()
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

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "filter":
		p.onlyToTry = !p.onlyToTry
		p.host.Reset()
		p.open = false
		return nil
	case "esc":
		p.open = false
		return nil
	case "down", "up":
		return nil
	}
	if rec, ok := p.focused(); ok {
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

// Update does what was chosen in the dialog that says that a version is not in this window yet.
func Update(answer string) []page.Effect {
	switch answer {
	case "update":
		return []page.Effect{page.Run{Action: here.UpdateAction}}
	case "see":
		return []page.Effect{page.Run{Action: "app.about"}}
	}
	return nil
}

func entrySize(w, h int) (width, textW, bodyH int) {
	width = w
	if w >= 110 {
		width = w * 58 / 100
	}
	return width, width - 4 - labelW, h - headLines - 3
}

func said(s page.Snapshot, rec domain.Record, text string) string {
	if w, ok := s.(page.PageWords); ok {
		return w.WithPageKeys(rec.StringProp("version"), text)
	}
	return text
}
