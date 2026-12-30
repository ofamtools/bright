package qareview

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const sideNavItemPrefix = "qa:"

// SideNav exposes every QA review screen grouped by category into the shell's unified left rail.
func (p *Page) SideNav(s page.Snapshot) page.SideNav {
	recs := p.items(s)
	cur, _, _, hasCur := p.current(s)
	grouped := map[string][]domain.Record{}
	for _, r := range recs {
		cat := strings.ToLower(strings.TrimSpace(r.StringProp("category")))
		if cat == "" {
			cat = "general"
		}
		grouped[cat] = append(grouped[cat], r)
	}
	var sections []page.SideNavSection
	for _, cat := range categoryOrder {
		list := grouped[cat.id]
		if len(list) == 0 {
			continue
		}
		items := make([]page.SideNavItem, 0, len(list))
		for _, r := range list {
			icon, _, tone := statusMeta(r.StringProp("status"))
			items = append(items, page.SideNavItem{
				ID:     sideNavItemPrefix + r.ID,
				Label:  r.Title(),
				Icon:   icon,
				Tone:   tone,
				Active: hasCur && r.ID == cur.ID,
				Record: r,
			})
		}
		sections = append(sections, page.SideNavSection{
			ID:    cat.id,
			Title: cat.label,
			Tone:  cat.tone,
			Count: len(items),
			Items: items,
		})
	}
	return page.SideNav{
		Title:    "QA Review",
		Sections: sections,
	}
}

func (p *Page) selectSideNav(in page.SideNavSelect) {
	if id, ok := strings.CutPrefix(in.ID, sideNavItemPrefix); ok && id != "" {
		p.selectedID = id
		p.detailScroll = 0
	}
}
