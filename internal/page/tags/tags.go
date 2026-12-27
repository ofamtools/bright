// Package tags is the Tags page: every tag on the left, and on the right what the chosen one
// does. The fields there are those of the noun that a part of the tag is about, so a noun with a
// new property has it here as well.
package tags

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

const (
	sideTags   = "tags"
	sideFields = "fields"
)

// Page keeps the tags, the fields of the chosen part, and where the focus is.
type Page struct {
	tags   list.List
	fields list.List
	search *searchbox.Box

	rows  []tagRow
	parts []part
	shown []field
	stamp string

	name string // the chosen tag
	at   part   // the chosen part of it
	more string // a noun that was picked to fill in, before it has a value
	side string

	lastW, lastH int
}

// Spec registers the page. KeysFirst lets esc go back to the list of tags.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	inside := "side==fields"
	return page.Spec{
		New: func() page.Page { return &Page{search: searchbox.New(), side: sideTags, at: itself()} },
		Keys: []page.Key{
			key("enter", "", page.Command{Name: "open"}),
			key("esc", inside, page.Command{Name: "tags"}),
			key("space", inside, page.Command{Name: "toggle"}),
			key("x", inside, page.Command{Name: "clear"}),
			key("tab", "", page.Command{Name: "part", N: 1}),
			key("backtab", "", page.Command{Name: "part", N: -1}),
			key("s", "", page.Command{Name: "pick_noun"}),
		},
		KeysFirst: true,
	}
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	f := page.Facts{
		Badge:   page.Badge{Text: "# Tags", Color: "pink"},
		Search:  p.search.Facts(),
		ModeFor: "tag",
		NewKind: "tag",
		Extra:   map[string]string{"side": p.side, "part": p.at.key()},
	}
	if row, ok := p.chosen(); ok && row.saved() {
		f.Focused, f.HasFocused = row.record(), true
	}
	of, n := &p.tags, len(p.rows)
	if p.side == sideFields {
		of, n = &p.fields, len(p.shown)
	}
	top, bottom := of.ViewRange(n)
	f.Cursor = page.Cursor{At: of.At(n), Size: n, Chrome: 5, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: p.side == sideTags}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.tags.SetScrolloff(in.Scrolloff)
		p.fields.SetScrolloff(in.Scrolloff)
	case page.Select:
		p.move(in.Index, s)
	case page.Column:
		p.toSide(in.Step > 0)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
		}
	case page.Show:
		p.find(in.Record, s)
	case page.Reveal:
		p.search.Do(page.Search{Op: "clear"})
		p.find(in.Record, s)
	case page.Search:
		p.search.Do(in)
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		if in.Kind == "tag" {
			p.tags.Move(in.Delta, len(p.rows))
			p.follow()
		} else {
			p.fields.Move(in.Delta, len(p.shown))
		}
	case page.Command:
		out = p.command(in, s)
	case page.Finished:
		if in.Err != nil {
			out = []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}
		}
	}
	p.refresh(s)
	p.tags.Settle(len(p.rows), p.listRows())
	p.fields.Settle(len(p.shown), p.fieldRows())
	return out
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	row, ok := p.chosen()
	if !ok {
		return nil
	}
	switch in.Name {
	case "open":
		if p.side == sideTags {
			p.toSide(true)
			return nil
		}
		return p.open(row)
	case "tags":
		p.toSide(false)
	case "part":
		i := slices.Index(p.parts, p.at)
		p.goTo(p.parts[((i+in.N)%len(p.parts)+len(p.parts))%len(p.parts)])
	case "toggle":
		f, ok := p.field()
		if !ok || !f.isSwitch() {
			return []page.Effect{page.Status{Text: "space turns a switch on or off. enter changes this one"}}
		}
		return p.save(row, map[string]any{f.name(): !f.on()})
	case "clear":
		f, ok := p.field()
		if !ok || !f.filled() {
			return []page.Effect{page.Status{Text: "Nothing is filled in here"}}
		}
		if f.name() == "name" && p.at == itself() {
			return []page.Effect{page.Status{Text: "A tag needs its name", IsErr: true}}
		}
		return p.save(row, map[string]any{f.name(): nil})
	case "pick_noun":
		return []page.Effect{page.Pick{Title: "Fill in for which noun?", Hint: "What a record gets with #" + row.title(), Choices: nounChoices(s), Arg: "noun"}}
	case "noun":
		if in.Arg != "" {
			p.more = in.Arg
			p.goTo(fillsIn(in.Arg, ""))
			p.side = sideFields
		}
	}
	return nil
}

// open changes a field in the form of its part, or goes to the part that a field stands for.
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
			i := slices.IndexFunc(p.parts, func(at part) bool { return at.of(domain.TagMade) })
			if i < 0 {
				return []page.Effect{page.Status{Text: "First choose what the tag makes, one row up"}}
			}
			p.goTo(p.parts[i])
			return nil
		}
	}
	return []page.Effect{page.Ask{Action: "tag.customize", Args: p.at.args(row.title(), map[string]any{"prop": f.name()})}}
}

func (p *Page) save(row tagRow, values map[string]any) []page.Effect {
	return []page.Effect{page.Run{Action: "tag.customize", Args: p.at.args(row.title(), map[string]any{"values": values})}}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "tag":
		p.side = sideTags
		p.move(in.Index, s)
	case "part":
		if in.Index < len(p.parts) {
			p.side = sideFields
			p.goTo(p.parts[in.Index])
		}
		return nil
	case "field":
		p.side = sideFields
		p.move(in.Index, s)
	}
	if in.Double {
		return p.command(page.Command{Name: "open"}, s)
	}
	return nil
}

func (p *Page) move(i int, s page.Snapshot) {
	if p.side == sideFields {
		p.fields.Select(i, len(p.shown))
		return
	}
	p.tags.Select(i, len(p.rows))
	p.follow()
}

// follow makes the row under the cursor the chosen tag.
func (p *Page) follow() {
	if len(p.rows) == 0 {
		return
	}
	if name := p.rows[p.tags.At(len(p.rows))].title(); name != p.name {
		p.name, p.more, p.stamp = name, "", ""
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

func (p *Page) find(rec domain.Record, s page.Snapshot) {
	if rec.Kind != "tag" {
		return
	}
	p.name, p.more, p.stamp, p.side = tagName(rec), "", "", sideTags
	p.refresh(s)
}

func (p *Page) chosen() (tagRow, bool) {
	if len(p.rows) == 0 {
		return tagRow{}, false
	}
	return p.rows[p.tags.At(len(p.rows))], true
}

func (p *Page) field() (field, bool) {
	if len(p.shown) == 0 {
		return field{}, false
	}
	return p.shown[p.fields.At(len(p.shown))], true
}

func (p *Page) refresh(s page.Snapshot) {
	if s == nil {
		return
	}
	stamp := fmt.Sprintf("%d %d %q %s", s.Epoch(), s.Version(), p.search.Text(), searchbox.Mode(s, "tag").ID)
	if stamp == p.stamp {
		return
	}
	p.stamp = stamp
	p.rows = loadTags(s, p.search.Matcher(s, "tag"), strings.TrimSpace(p.search.Text()) != "")
	if i := slices.IndexFunc(p.rows, func(r tagRow) bool { return strings.EqualFold(r.title(), p.name) }); i >= 0 {
		p.tags.Select(i, len(p.rows))
	}
	row, ok := p.chosen()
	if !ok {
		p.parts, p.shown, p.side = []part{itself()}, nil, sideTags
		return
	}
	p.name = row.title()
	p.parts = partsOf(s, row, p.more)
	i := slices.IndexFunc(p.parts, func(at part) bool { return at.key() == p.at.key() })
	p.at = p.parts[max(i, 0)]
	was, had := p.field()
	p.shown = fieldsOf(s, row, p.at)
	if i := slices.IndexFunc(p.shown, func(f field) bool { return had && f.name() == was.name() }); i >= 0 {
		p.fields.Select(i, len(p.shown)) // a value that is filled in moves its row
	}
}

// Found are the tags that match. The search does not look at the fields beside them.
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
