package data

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const sideNavNounPrefix = "noun:"

// SideNav exposes Data Explorer's nouns to the shell's unified left rail.
func (p *Page) SideNav(s page.Snapshot) page.SideNav {
	if s == nil {
		return page.SideNav{}
	}
	p.syncNouns(s)
	schemas := map[string]domain.NounSchema{}
	for _, sc := range s.Schemas() {
		schemas[sc.Kind] = sc
	}
	all := kinds(s)
	cur := p.kind(s)
	items := make([]page.SideNavItem, 0, len(all))
	for _, k := range all {
		icon, tone := "◆", "cyan"
		if sc, ok := schemas[k]; ok {
			icon, tone = cmp.Or(sc.Icon, icon), cmp.Or(sc.Color, tone)
		}
		rec, _ := lookupNounRecord(s, k)
		items = append(items, page.SideNavItem{
			ID:        sideNavNounPrefix + k,
			Label:     k,
			Icon:      icon,
			Tone:      tone,
			Badge:     strconv.Itoa(s.Count(k)),
			BadgeTone: "muted",
			Active:    k == cur,
			Record:    rec,
		})
	}
	return page.SideNav{
		Title: "Nouns",
		Sections: []page.SideNavSection{
			{ID: "nouns", Title: "NOUNS", Tone: "cyan", Count: len(items), Items: items},
		},
	}
}

func (p *Page) selectSideNav(in page.SideNavSelect, s page.Snapshot) {
	kind, ok := strings.CutPrefix(in.ID, sideNavNounPrefix)
	if !ok {
		return
	}
	all := kinds(s)
	if idx := slices.Index(all, kind); idx >= 0 {
		p.selectNoun(idx, s)
	}
	if page.UnifiedSideNav(s) || !in.Preview {
		p.nounsFocus = false
	}
}

// lookupNounRecord resolves the real `noun` domain.Record for kind from the
// snapshot, checking Record first (which also resolves virtual nouns) and
// falling back to Records("noun").
func lookupNounRecord(s page.Snapshot, kind string) (domain.Record, bool) {
	if s == nil || kind == "" {
		return domain.Record{}, false
	}
	if rec, ok := s.Record(domain.Ref{Kind: "noun", ID: kind}); ok {
		return rec, true
	}
	for rec := range s.Records("noun") {
		if rec.ID == kind {
			return rec, true
		}
	}
	return domain.Record{}, false
}

// splitFor computes the noun-sidebar and table widths, yielding the full width to the table
// when the shell's unified left rail hosts the nouns list.
func splitFor(w, h int, unified bool) (side, table int, ok bool) {
	if unified {
		return 0, max(10, w-4), w >= 40 && h >= 10
	}
	return split(w, h)
}
