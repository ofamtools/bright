// Package tags is the Tags page: every tag on the left, and on the right what the chosen one
// does. The fields there are those of the noun that a part of the tag is about, so a noun with a
// new property has it here as well. How it looks is in view.json and fields.json.
package tags

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	pageval "ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

//go:embed fields.json
var fieldsView []byte

const (
	sideTags   = "tags"
	sideFields = "fields"
	countW     = 5
)

// Page keeps the tags, the fields of the chosen part, and where the focus is.
type Page struct {
	tags, fields  *declarative.Host
	search        *searchbox.Box
	rows          []tagRow
	parts         []part
	shown         []field
	stamp         string
	name, more    string
	at            part
	side          string
	listW, rightW int
}

// Spec registers the page. Its keys are in minor.page.tags.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "part")),
	}
}

func newPage() *Page {
	p := &Page{search: searchbox.New(), side: sideTags, at: itself()}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p.tags = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, MinW: 32, MinH: 12, Chrome: 5, Margin: true,
		Read: p.readTags, Do: noop, Painters: map[string]declarative.Painter{"right": p.drawRight},
	})
	p.fields = declarative.New(declarative.Spec{
		View: fieldsView, Arrange: presenter.NewList, Chrome: 5, Margin: true,
		Read: p.readFields, Do: noop, Painters: map[string]declarative.Painter{"parts": p.drawParts, "val": p.drawVal},
	})
	return p
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	host := p.tags
	if p.side == sideFields {
		host = p.fields
	}
	f := host.Facts(s)
	f.Badge, f.Search = page.Badge{Text: "# Tags", Color: "pink"}, p.search.Facts()
	f.ModeFor, f.NewKind, f.Extra = "tag", "tag", map[string]string{"side": p.side, "part": p.at.key()}
	f.Guards = map[string]string{"side": p.side}
	if p.side == sideFields {
		f.Extra["nestedNav"] = "true" // esc goes back to the tags
	}
	f.Cursor.InHistory = p.side == sideTags
	if row, ok := p.chosen(); ok {
		if row.saved() {
			f.Focused, f.HasFocused = row.record(), true
		} else {
			f.Focused, f.HasFocused = domain.Record{}, false
			f.About = p.aboutAdHoc(row, s)
		}
	} else {
		f.Focused, f.HasFocused = domain.Record{}, false
		f.About = p.aboutEmpty(s)
	}
	return f
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.setWidths(c.Area.W)
	p.tags.Draw(c, s)
}

func (p *Page) setWidths(w int) {
	switch {
	case w >= 150:
		p.listW, p.rightW = 52, w-59
	case w >= 100:
		p.listW, p.rightW = 38, w-45
	case w >= 76:
		p.listW, p.rightW = 24, w-31
	default:
		p.listW, p.rightW = max(1, w-4), max(1, w-4)
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.setWidths(in.W)
		p.refresh(s)
		p.tags.Do(in, s)
		p.fields.Do(page.Settle{W: p.rightW, H: max(1, in.H-2), Scrolloff: in.Scrolloff}, s)
		return nil
	case page.Select:
		if p.side == sideFields {
			p.fields.Do(in, s)
		} else {
			p.tags.Do(in, s)
			p.follow()
		}
	case page.Column:
		p.toSide(in.Step > 0)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
		}
	case page.Show, page.Reveal:
		rec := domain.Record{}
		if r, ok := in.(page.Reveal); ok {
			p.search.Do(page.Search{Op: "clear"})
			rec = r.Record
		} else {
			rec = in.(page.Show).Record
		}
		if rec.Kind == "tag" {
			p.name, p.more, p.stamp, p.side = tagName(rec), "", "", sideTags
		}
	case page.Search:
		p.search.Do(in)
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		if in.Kind == "tag" {
			p.tags.Do(in, s)
			p.follow()
		} else {
			p.fields.Do(in, s)
		}
	case page.Command:
		out = p.command(in, s)
	case page.Finished:
		if in.Err != nil {
			out = []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}
		}
	}
	p.refresh(s)
	p.tags.Refresh(s)
	p.fields.Refresh(s)
	return out
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	row, ok := p.chosen()
	if !ok {
		return nil
	}
	save := func(v map[string]any) []page.Effect {
		return []page.Effect{page.Run{Action: "tag.customize", Args: p.at.args(row.title(), map[string]any{"values": v})}}
	}
	switch in.Name {
	case "open":
		if p.side == sideTags {
			p.toSide(true)
			return nil
		}
		return p.open(row)
	case "esc":
		p.toSide(false)
	case "part":
		i := slices.Index(p.parts, p.at)
		p.goTo(p.parts[((i+in.N)%len(p.parts)+len(p.parts))%len(p.parts)])
	case "toggle":
		if f, ok := p.field(); ok && f.isSwitch() {
			return save(map[string]any{f.name(): !f.on()})
		}
		return []page.Effect{page.Status{Text: "space turns a switch on or off. enter changes this one"}}
	case "clear":
		f, ok := p.field()
		if !ok || !f.filled() {
			return []page.Effect{page.Status{Text: "Nothing is filled in here"}}
		}
		if f.name() == "name" && p.at == itself() {
			return []page.Effect{page.Status{Text: "A tag needs its name", IsErr: true}}
		}
		return save(map[string]any{f.name(): nil})
	case "pick_noun":
		return []page.Effect{page.Pick{Title: "Fill in for which noun?", Hint: "What a record gets with #" + row.title(), Choices: nounChoices(s), Arg: "noun"}}
	case "noun":
		if in.Arg != "" {
			p.more, p.side = in.Arg, sideFields
			p.goTo(fillsIn(in.Arg, ""))
		}
	}
	return nil
}

func (p *Page) open(row tagRow) []page.Effect {
	f, ok := p.field()
	if !ok {
		return nil
	}
	if p.at == itself() {
		switch f.name() {
		case domain.TagFillsIn:
			p.goTo(fillsIn(domain.TagEveryNoun, ""))
			return nil
		case domain.TagMakesWith:
			if i := slices.IndexFunc(p.parts, func(at part) bool { return at.of(domain.TagMade) }); i >= 0 {
				p.goTo(p.parts[i])
				return nil
			}
			return []page.Effect{page.Status{Text: "First choose what the tag makes, one row up"}}
		}
	}
	return []page.Effect{page.Ask{Action: "tag.customize", Args: p.at.args(row.title(), map[string]any{"prop": f.name()})}}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "tag":
		p.side = sideTags
		if in.ID == "" || !p.tags.Focus(in.ID) {
			p.tags.Do(page.Select{Index: in.Index}, s)
		}
		p.follow()
	case "part":
		if in.Index >= 0 && in.Index < len(p.parts) {
			p.side = sideFields
			p.goTo(p.parts[in.Index])
		}
		return nil
	case "field":
		p.side = sideFields
		if in.ID == "" || !p.fields.Focus(in.ID) {
			p.fields.Do(page.Select{Index: in.Index}, s)
		}
	}
	if in.Double {
		return p.command(page.Command{Name: "open"}, s)
	}
	return nil
}

func (p *Page) follow() {
	if row, ok := p.chosen(); ok && row.title() != p.name {
		p.name, p.more, p.stamp = row.title(), "", ""
	}
}

func (p *Page) goTo(at part) {
	if at != p.at {
		p.at, p.stamp, p.shown = at, "", nil
		p.fields.Reset()
	}
}

func (p *Page) toSide(fields bool) {
	if p.side = sideTags; fields && len(p.rows) > 0 {
		p.side = sideFields
	}
}

func (p *Page) chosen() (tagRow, bool) {
	if i, ok := p.tags.Current(); ok && i < len(p.rows) {
		return p.rows[i], true
	}
	if len(p.rows) > 0 {
		return p.rows[0], true
	}
	return tagRow{}, false
}

func (p *Page) field() (field, bool) {
	if i, ok := p.fields.Current(); ok && i < len(p.shown) {
		return p.shown[i], true
	}
	if len(p.shown) > 0 {
		return p.shown[0], true
	}
	return field{}, false
}

func (p *Page) refresh(s page.Snapshot) {
	if s == nil {
		return
	}
	stamp := fmt.Sprintf("%d %q %s", page.Version(s, "tag", "profile", "noun", "setting", "theme"), p.search.Text(), searchbox.Mode(s, "tag").ID)
	if stamp == p.stamp {
		return
	}
	p.stamp = stamp
	p.rows = loadTags(s, p.search.Matcher(s, "tag"), strings.TrimSpace(p.search.Text()) != "")
	p.tags.Refresh(s)
	if i := slices.IndexFunc(p.rows, func(r tagRow) bool { return strings.EqualFold(r.title(), p.name) }); i >= 0 {
		p.tags.Focus(p.rows[i].title())
	}
	row, ok := p.chosen()
	if !ok {
		p.parts, p.shown, p.side = []part{itself()}, nil, sideTags
		p.fields.Refresh(s)
		return
	}
	p.name, p.parts = row.title(), row.parts(s, p.more)
	i := slices.IndexFunc(p.parts, func(at part) bool { return at.key() == p.at.key() })
	p.at = p.parts[max(i, 0)]
	p.shown = p.at.fields(s, row)
	p.fields.Refresh(s)
}

func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	if p.side == sideFields {
		return nil, true
	}
	for i, r := range p.rows {
		if r.matches(match) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) Keep(s page.Snapshot) any {
	p.refresh(s)
	return p.tags.Keep(s,
		declarative.Text("tag", p.name), declarative.Text("search", p.search.Text()),
		declarative.Text("side", p.side), declarative.Text("part", p.at.key()), declarative.Text("more", p.more),
		value.Field{Name: "field", Value: value.ObjectOf(p.fields.Keep(s)...)},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Tag, Search, Side, Part, More string
		Field                         json.RawMessage
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.name, p.more, p.stamp = k.Tag, k.More, ""
	p.tags.Resume(raw, s)
	p.follow() // the kept tag may be gone, and then the cursor is on its neighbour
	p.refresh(s)
	if p.name != k.Tag || k.Tag == "" {
		return
	}
	if i := slices.IndexFunc(p.parts, func(at part) bool { return at.key() == k.Part }); i >= 0 {
		p.goTo(p.parts[i])
		p.refresh(s)
		p.fields.Resume(k.Field, s)
		p.toSide(k.Side == sideFields)
	}
}

func (p *Page) readTags(s page.Snapshot) declarative.Reading {
	p.refresh(s)
	nameW := 0
	for _, r := range p.rows {
		nameW = max(nameW, runewidth.StringWidth(r.title())+1)
	}
	nameW = max(1, min(nameW, 18, p.listW-countW-7))
	showDoes := p.listW-3-nameW-1-countW-1 >= 6
	lines := make([]declarative.Line, len(p.rows))
	for i, r := range p.rows {
		lines[i] = r.line(nameW, showDoes)
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		tk := func(cmd, fb string) string { return page.CommandKey(s, "tags", cmd, 0, fb) }
		jKey, kKey := page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")
		tabKey := page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")
		nounKey, openKey := tk("pick_noun", "s"), tk("open", "enter")
		emptyMsg := "No tags yet. n makes one, or type #word in a task."
		hint := page.JoinHints(
			page.Hint("tag", jKey, kKey),
			page.Hint("what it does", openKey),
			page.Hint("part", tabKey),
			page.Hint("fill in for a noun", nounKey),
			page.Hint("new tag", page.ActionKey(s, "record.create", "n")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		)
		if strings.TrimSpace(p.search.Text()) != "" {
			emptyMsg = "No tag matches your search."
		}
		if p.side == sideFields {
			hint = page.JoinHints(
				page.Hint("field", jKey, kKey),
				page.Hint("change", openKey),
				page.Hint("on/off", tk("toggle", "space")),
				page.Hint("clear", tk("clear", "x")),
				page.Hint("part", tabKey),
				page.Hint("another noun", nounKey),
				page.Hint("tags", "esc"),
			)
		}
		return []value.Field{
			declarative.Flag("onTags", p.side == sideTags), declarative.Text("emptyMsg", emptyMsg),
			declarative.Text("tagCount", countOf(len(p.rows), "tag", "tags")), declarative.Text("hint", hint),
			{Name: "nameW", Value: value.IntOf(nameW)},
		}
	}}
}

func (p *Page) readFields(page.Snapshot) declarative.Reading {
	labelW := 0
	for _, f := range p.shown {
		labelW = max(labelW, runewidth.StringWidth(f.label()))
	}
	labelW = min(labelW, 26, max(8, p.rightW/3))
	lines := make([]declarative.Line, len(p.shown))
	for i, f := range p.shown {
		lines[i] = f.line(labelW, p.at == itself())
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		row, _ := p.chosen()
		title, about := row.header(p.rightW)
		help := ""
		if f, ok := p.field(); ok && p.side == sideFields {
			help = f.help()
		}
		return []value.Field{
			declarative.Flag("onFields", p.side == sideFields), title,
			declarative.Flag("hasAbout", about != ""), declarative.Text("about", about),
			declarative.Text("help", help), {Name: "labelW", Value: value.IntOf(labelW)},
		}
	}}
}

func (p *Page) drawRight(at declarative.Place) {
	sub := at.Canvas
	sub.Area, p.rightW = at.Rect, at.Rect.W
	p.fields.Draw(sub, at.Snapshot)
}

func (p *Page) drawVal(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.shown) {
		pageval.Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, p.shown[at.Line].value(), pageval.Style{BG: at.Back, Palette: at.Canvas.Palette, Marked: -1})
	}
}

func (p *Page) drawParts(at declarative.Place) {
	pal, x, y, right := at.Canvas.Palette, at.Rect.X, at.Rect.Y, at.Rect.X+at.Rect.W
	first, need, sel := 0, 0, slices.IndexFunc(p.parts, func(pt part) bool { return pt.key() == p.at.key() })
	for i := max(0, sel); i >= 0; i-- {
		if need += runewidth.StringWidth(p.parts[i].title()) + 3; need > at.Rect.W-2 {
			break
		}
		first = i
	}
	for i := first; i < len(p.parts); i++ {
		pt, w := p.parts[i], runewidth.StringWidth(p.parts[i].title())+2
		if x+w > right {
			at.Canvas.Screen.DrawText(right-1, y, 1, "…", pal.Muted, pal.Bg, 0)
			return
		}
		fg, bg := pal.TextDim, pal.Surface
		if i == sel {
			fg, bg = pal.Bg, pal.Accent
		} else if pt.of(domain.TagMade) {
			fg = pal.Emerald
		}
		at.Canvas.Screen.DrawBadge(x, y, right+1, pt.title(), fg, bg, i == sel)
		at.Canvas.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "part", Index: i})
		x += w + 1
	}
}
