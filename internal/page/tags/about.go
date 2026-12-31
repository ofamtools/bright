package tags

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutAdHoc(row tagRow, s page.Snapshot) *page.About {
	a := &page.About{
		Title: "#" + row.title(),
		Line:  "Ad-hoc tag · not yet saved as a tag record",
		Color: "pink",
		Facts: [][2]string{
			{"Uses", countOf(row.useCount(), "record", "records")},
			{"Section", p.at.title()},
		},
	}
	if p.side == sideFields {
		if fld, ok := p.field(); ok {
			a.Facts = append(a.Facts, [2]string{"Field", fld.label()})
			if h := fld.help(); h != "" {
				a.Facts = append(a.Facts, [2]string{"About", h})
			}
			addTagsKey(a, s, "open", "enter", "edit field")
			if fld.isSwitch() {
				addTagsKey(a, s, "toggle", "space", "on or off")
			}
			addTagsKey(a, s, "pick_noun", "s", "fill in for a noun")
			a.Keys = append(a.Keys, [2]string{"esc", "back to tags"})
			return a
		}
	}
	a.Facts = append(a.Facts, [2]string{"Save", "Set any field to save this tag as a record"})
	addTagsKey(a, s, "open", "enter", "customize fields")
	addTagsKey(a, s, "pick_noun", "s", "fill in for a noun")
	return a
}

func (p *Page) aboutEmpty(s page.Snapshot) *page.About {
	q := strings.TrimSpace(p.search.Text())
	line := "No tags yet"
	if q != "" {
		line = "No tags match search"
	}
	a := &page.About{
		Title: "Tags",
		Line:  line,
		Color: "muted",
		Facts: [][2]string{
			{"Tip", cmp.Or(q, "Type #word in a task or create a tag record")},
		},
	}
	if q != "" {
		a.Facts[0] = [2]string{"Filter", q}
	}
	if k := page.ActionKey(s, "record.create", "n"); k != "" {
		a.Keys = append(a.Keys, [2]string{k, "new tag"})
	}
	return a
}

func addTagsKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "tags", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
