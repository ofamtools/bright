package page

import "ofam.dev/mabuchii/internal/domain"

// SideNav is the optional per-page navigation list exposed by a page into the
// shell's unified left rail (below the collapsible PAGES accordion).
type SideNav struct {
	Title    string
	Sections []SideNavSection
}

// Empty reports whether SideNav has no items in any section.
func (n SideNav) Empty() bool {
	for _, sec := range n.Sections {
		if len(sec.Items) > 0 {
			return false
		}
	}
	return true
}

// SideNavSection is one titled group of items inside a page's SideNav.
type SideNavSection struct {
	ID    string
	Title string
	Tone  string // semantic tone name: "orange", "emerald", "cyan", "violet", "muted", etc.
	Count int    // optional count badge; defaults to len(Items) when <= 0
	Items []SideNavItem
}

// SideNavItem is one selectable entry inside a page's SideNav.
type SideNavItem struct {
	ID        string
	Label     string
	Icon      string
	Tone      string // semantic tone for icon/marker
	BarTone   string // optional left accent bar tone (e.g. project color on panes)
	Badge     string // optional right-aligned badge (count, need, age)
	BadgeTone string
	Active    bool          // currently selected/active item on the page
	Record    domain.Record // optional underlying record for actions & inspector
}

// SideNavProvider is an optional Page capability for pages that expose their own
// navigation sections/items to the shell's unified left rail.
type SideNavProvider interface {
	SideNav(s Snapshot) SideNav
}

// SideNavSelect is delivered to a page via Do when the user highlights or selects
// one of its SideNav items in the unified left rail.
type SideNavSelect struct {
	ID      string
	Preview bool // true when highlighted via j/k; false when committed via enter/l/click
}

func (SideNavSelect) intent() {}

// UnifiedSideNavHost is an optional Snapshot capability: true when the shell's
// unified left rail hosts the active page's SideNav, so pages suppress any
// duplicate inner left rail of their own.
type UnifiedSideNavHost interface {
	UnifiedSideNav() bool
}

// UnifiedSideNav reports whether s is hosting the active page's SideNav in the
// shell's unified left rail.
func UnifiedSideNav(s Snapshot) bool {
	u, ok := s.(UnifiedSideNavHost)
	return ok && u.UnifiedSideNav()
}
