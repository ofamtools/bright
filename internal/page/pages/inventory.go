package pages

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type item struct {
	record                                          domain.Record
	name, title, summary, body, slug, kind, setting string
	pinned, unread, hidden                          bool
}

func (r item) custom() bool { return r.record.Kind == "page" }
func (r item) matches(i int) bool {
	switch i {
	case 1:
		return r.custom()
	case 2:
		return !r.custom()
	case 3:
		return r.pinned
	case 4:
		return r.unread
	case 5:
		return r.hidden
	}
	return true
}

func setting(s page.Snapshot, id string) string {
	r, _ := s.Record(domain.Ref{Kind: "setting", ID: id})
	return domain.SettingChosen(r)
}

func (p *Page) refresh(s page.Snapshot, keep bool) {
	before, _ := p.chosen()
	p.epoch, p.ready = page.Version(s, "page", "setting"), true
	p.compact = setting(s, domain.PagesViewModeSetting) == "compact"
	p.layout()
	p.counts = [6]int{}
	p.rows = nil
	order := &domain.PageOrder{}
	if s.Flag(domain.PageOwnOrderSetting, true) {
		order = domain.ParsePageOrder(setting(s, domain.PageOrderSetting))
	}
	pins := domain.PinTokens(setting(s, "ui.pinned_pages"))
	off := domain.PinTokens(setting(s, domain.HiddenPagesSetting))
	on := func(id string) bool { return s.Flag(id, true) }
	matcher := p.search.Matcher(s, "page")
	add := func(r item) {
		r.hidden = r.hidden || order.IsHidden(r.name)
		if !matcher.IsEmpty() {
			// A whole status word selects that state, even in substring and fuzzy modes.
			for i, negative := range []string{labels.Unpinned, labels.Read, labels.Visible} {
				if strings.EqualFold(matcher.Query(), labels.Facets[i+3]) && !r.matches(i+3) ||
					strings.EqualFold(matcher.Query(), negative) && r.matches(i+3) {
					return
				}
			}
			states := []string{r.title, r.name, r.slug, r.summary, r.body, r.kind, r.record.StringProp("pageKind")}
			for i, negative := range []string{labels.Unpinned, labels.Read, labels.Visible} {
				if r.matches(i + 3) {
					states = append(states, labels.Facets[i+3])
				} else {
					states = append(states, negative)
				}
			}
			if _, ok := matcher.MatchFields(r.title, r.name, strings.Join(states, " ")); !ok {
				return
			}
		}
		for i := range p.counts {
			if r.matches(i) {
				p.counts[i]++
			}
		}
		if r.matches(p.facet) {
			p.rows = append(p.rows, r)
		}
	}
	for _, b := range append(domain.MainPages(), domain.MorePages()...) {
		name := cmp.Or(b.Token, b.ID)
		add(item{name: name, slug: b.ID, title: b.Title, summary: b.Hint, kind: labels.Facets[2], setting: cmp.Or(b.Setting, domain.HiddenPagesSetting), pinned: slices.Contains(pins, name), hidden: !b.Visible(off, on)})
	}
	for r := range s.Records("page") {
		add(item{record: r, name: "page:" + r.ID, slug: cmp.Or(r.StringProp("slug"), r.ID), title: cmp.Or(r.StringProp("title"), r.Title()), summary: r.StringProp("summary"), body: r.StringProp("body"), kind: labels.Facets[1], pinned: r.BoolProp("pinned"), unread: r.BoolProp("unread"), hidden: !domain.PageVisible(r)})
	}
	slices.SortFunc(p.rows, func(a, b item) int {
		if p.sort == 0 && a.pinned != b.pinned {
			if a.pinned {
				return -1
			}
			return 1
		}
		if p.sort <= 1 {
			if n := b.record.UpdatedAt.Compare(a.record.UpdatedAt); n != 0 {
				return n
			}
		}
		if p.sort == 3 {
			if n := cmp.Compare(a.kind, b.kind); n != 0 {
				return n
			}
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.title), strings.ToLower(b.title)), cmp.Compare(a.name, b.name))
	})
	at := 0
	if keep {
		at = p.at
	}
	for i, r := range p.rows {
		if keep && r.name == before.name {
			at = i
		}
	}
	for name := range p.marked {
		if !slices.ContainsFunc(p.rows, func(r item) bool { return r.name == name }) {
			delete(p.marked, name)
		}
	}
	p.selectAt(at)
}
