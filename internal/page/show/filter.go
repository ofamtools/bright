package show

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/view"
)

// filter is the text of the page's own search box and its mode, "" without a text.
func (p *Page) filter(s page.Snapshot) string {
	if strings.TrimSpace(p.search.Text()) == "" {
		return ""
	}
	return searchbox.Mode(s, p.ref.Kind).ID + "\x00" + p.search.Text()
}

// filtered leaves only the spots that match the search box, and says so in front of the
// breadcrumb. kept is where they are among all spots.
func (p *Page) filtered(b view.Bound, crumb string, s page.Snapshot) (shown view.Bound, line string, kept []int) {
	if p.filter(s) == "" {
		return b, crumb, nil
	}
	m := p.search.Matcher(s, p.ref.Kind)
	shown, kept = b.Only(func(text string) bool { _, ok := m.MatchText(text); return ok })
	clearHint := page.Hint("shows all", "esc")
	if s == nil || s.Flag(domain.UnifiedFilterModesSetting, true) {
		badge, _ := m.PillBadge(page.FilterModeKey(s, "normal"))
		head := page.JoinHints(fmt.Sprintf("[ %s ] / %s  %d of %d", badge, p.search.Text(), shown.Len(), b.Len()), clearHint)
		return shown, head + "  ·  " + crumb, kept
	}
	head := page.JoinHints(fmt.Sprintf("/ %s  %d of %d", p.search.Text(), shown.Len(), b.Len()), clearHint)
	return shown, head + "  ·  " + crumb, kept
}

func (p *Page) filterFacts(extra map[string]string, s page.Snapshot) {
	extra["filterTargetKind"] = p.ref.Kind
	if p.filter(s) == "" {
		return
	}
	extra["filtering"] = "true"
	mode := searchbox.Mode(s, p.ref.Kind)
	extra["filterMode"], extra["filterModeLabel"] = mode.ID, mode.Name
}

// find changes the search box. The cursor goes to the first match, and stays on its spot
// when the filter goes.
func (p *Page) find(in page.Search, s page.Snapshot) {
	p.refresh(s)
	at := p.cursor.At(p.bound.Len())
	if at < len(p.kept) {
		at = p.kept[at]
	}
	p.search.Do(in)
	p.refresh(s)
	if p.filter(s) != "" {
		at = 0
	}
	p.cursor.Select(at, p.bound.Len())
}

// Found are the spots that show what is searched. While the list of sections has the focus they
// are the sections with such a spot.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	_, b, _ := p.current(s)
	_, at := b.Only(func(text string) bool { _, ok := match.MatchText(text); return ok })
	if !p.rail.Focused() {
		return at, true
	}
	sections, in := b.Sections(), make([]int, len(at))
	for i, spot := range at {
		in[i] = sectionAt(sections, spot)
	}
	return slices.Compact(in), true
}
