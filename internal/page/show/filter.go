package show

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/view"
)

// filter is the text of the page's own search box and its mode, "" without a text.
func (p *Page) filter() string {
	if strings.TrimSpace(p.search.Text()) == "" {
		return ""
	}
	return p.search.ModeID() + "\x00" + p.search.Text()
}

// filtered leaves only the spots that match the search box, and says so in front of the
// breadcrumb. kept is where they are among all spots.
func (p *Page) filtered(b view.Bound, crumb string, s page.Snapshot) (shown view.Bound, line string, kept []int) {
	if p.filter() == "" {
		return b, crumb, nil
	}
	m := p.search.Matcher(s, p.ref.Kind)
	shown, kept = b.Only(func(text string) bool { _, ok := m.MatchText(text); return ok })
	return shown, fmt.Sprintf("/ %s  %d of %d · esc shows all  ·  %s", p.search.Text(), shown.Len(), b.Len(), crumb), kept
}

func (p *Page) filterFacts(extra map[string]string, s page.Snapshot) {
	extra["filterTargetKind"] = p.ref.Kind
	if p.filter() != "" {
		extra["filtering"] = "true"
	} else if p.search.ModeID() == "" {
		return
	}
	mode := p.search.ActiveMode(s, p.ref.Kind)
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
	p.search.DoForKind(in, s, p.ref.Kind)
	p.refresh(s)
	if p.filter() != "" {
		at = 0
	}
	p.cursor.Select(at, p.bound.Len())
}
