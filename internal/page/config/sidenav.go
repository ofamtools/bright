package config

import (
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	sideNavTabPrefix = "tab:"
	sideNavCatPrefix = "cat:"
)

// SideNav exposes Config's top-level noun tabs and the 10 canonical Settings categories
// to the shell's unified left rail.
func (p *Page) SideNav(s page.Snapshot) page.SideNav {
	allTabs := tabs()
	tabItems := make([]page.SideNavItem, 0, len(allTabs))
	for i, t := range allTabs {
		icon, tone := "⚙", "cyan"
		count := 0
		if s != nil {
			if ic, cl := s.Style(t.kind); ic != "" {
				icon = ic
				if cl != "" {
					tone = cl
				}
			}
			if t.kind == "filter_mode" {
				count = len(loadFilterModeRecords(s))
			} else {
				count = s.Count(t.kind)
			}
		}
		active := i == p.tab && (t.kind != "setting" || p.categoryFilter == "")
		tabItems = append(tabItems, page.SideNavItem{
			ID:        sideNavTabPrefix + t.kind,
			Label:     t.label,
			Icon:      icon,
			Tone:      tone,
			Badge:     strconv.Itoa(count),
			BadgeTone: "muted",
			Active:    active,
		})
	}

	catCounts := map[int]int{}
	if s != nil {
		for rec := range s.Records("setting") {
			catCounts[domain.SettingCategoryOrder(rec.StringProp("category"))]++
		}
	}
	onSettings := allTabs[p.tab].kind == "setting"
	catItems := make([]page.SideNavItem, 0, len(domain.SettingCategories))
	for i, sc := range domain.SettingCategories {
		badge := ""
		if n := catCounts[i]; n > 0 {
			badge = strconv.Itoa(n)
		}
		catItems = append(catItems, page.SideNavItem{
			ID:        sideNavCatPrefix + sc.ID,
			Label:     sc.Label,
			Icon:      "·",
			Tone:      "violet",
			Badge:     badge,
			BadgeTone: "muted",
			Active:    onSettings && p.categoryFilter == sc.ID,
		})
	}

	return page.SideNav{
		Title: "Config",
		Sections: []page.SideNavSection{
			{ID: "config", Title: "CONFIG", Tone: "cyan", Count: len(tabItems), Items: tabItems},
			{ID: "settings_categories", Title: "SETTINGS", Tone: "violet", Count: len(catItems), Items: catItems},
		},
	}
}

func (p *Page) selectSideNav(in page.SideNavSelect, s page.Snapshot) {
	if kind, ok := strings.CutPrefix(in.ID, sideNavTabPrefix); ok {
		if idx := slices.IndexFunc(tabs(), func(t tab) bool { return t.kind == kind }); idx >= 0 {
			p.show(idx)
		}
		return
	}
	if cat, ok := strings.CutPrefix(in.ID, sideNavCatPrefix); ok {
		if idx := slices.IndexFunc(tabs(), func(t tab) bool { return t.kind == "setting" }); idx >= 0 {
			p.tab = idx
			p.railFocused = false
			p.selectAtlasSection(cat, s)
		}
	}
}
