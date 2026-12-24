package tasks

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/searchbox"
)

func (p *Page) canFocusPaneFilter(s page.Snapshot) bool {
	return !p.modal &&
		p.canSplit(s) &&
		p.hubTab == threadTab &&
		p.composing == "" &&
		p.jumping == "" &&
		s.Flag("ui.tasks_hub_filter_bar", true) &&
		s.Flag("ui.dot_container_focus", true)
}

func (p *Page) stepHubColumn(step int, s page.Snapshot) []page.Effect {
	if !p.modal && step != 0 && p.hubFocused(s) && !p.paneFilterFocus && p.hubTab == threadTab && threadCardsEnabled(s) {
		if eff, paged := p.pageFocusedThreadCard(step, s); paged {
			return eff
		}
	}
	return p.stepHubDirection(step, s)
}

func (p *Page) stepHubDirection(step int, s page.Snapshot) []page.Effect {
	if p.modal || step == 0 {
		return nil
	}
	if step > 0 {
		p.openDrawer(s)
	}
	if !p.canSplit(s) {
		p.hubFocus = false
		p.paneFilterFocus = false
		return nil
	}
	canPaneFilter := p.canFocusPaneFilter(s)
	if step > 0 {
		if !p.hubFocus {
			p.hubFocus = true
			if canPaneFilter {
				p.paneFilterFocus = true
				return []page.Effect{page.Status{Text: "Panes selector · enter choose · l/j threads · h tasks · esc leave"}}
			}
			p.paneFilterFocus = false
			return nil
		}
		if p.paneFilterFocus {
			p.paneFilterFocus = false
			return []page.Effect{page.Status{Text: "Threads cards · h/k panes · enter/space expand"}}
		}
		return nil
	}
	// step < 0
	if !p.hubFocus {
		p.paneFilterFocus = false
		return nil
	}
	if p.paneFilterFocus {
		return p.leaveHubToTree(s)
	}
	if canPaneFilter {
		p.paneFilterFocus = true
		return []page.Effect{page.Status{Text: "Panes selector · enter choose · l/j threads · h tasks · esc leave"}}
	}
	p.hubFocus = false
	return nil
}

// leaveHubToTree moves the focus from anywhere in the hub straight to the task tree.
func (p *Page) leaveHubToTree(s page.Snapshot) []page.Effect {
	if p.modal {
		return nil
	}
	wasInHub := p.hubFocused(s)
	p.hubFocus = false
	p.paneFilterFocus = false
	if !wasInHub {
		return nil
	}
	return []page.Effect{page.Status{Text: "Tasks tree"}}
}

func (p *Page) hubFilterTargetKind() string {
	switch p.hubTab {
	case 1:
		return "lane"
	case 2:
		return "pane"
	case threadTab:
		return "turn"
	default:
		return ""
	}
}

func (p *Page) hubSearchText() string {
	if p.hubSearch == nil {
		return ""
	}
	return p.hubSearch.Text()
}

func (p *Page) hubSearchMatcher(s page.Snapshot, targetKind string) domain.FilterMatcher {
	if p.hubSearch == nil || strings.TrimSpace(p.hubSearch.Text()) == "" {
		return domain.FilterMatcher{}
	}
	return p.hubSearch.Matcher(s, targetKind)
}

func (p *Page) hubHighlightEnabled(s page.Snapshot) bool {
	if p.hubSearch == nil {
		return s == nil || s.Flag("ui.filter_highlight", true)
	}
	return p.hubSearch.HighlightEnabled(s)
}

func (p *Page) searchHub(in page.Search, s page.Snapshot) []page.Effect {
	if p.modal {
		return nil
	}
	if p.hubSearch == nil {
		p.hubSearch = searchbox.New()
	}
	changed := p.hubSearch.DoForKind(in, s, p.hubFilterTargetKind())
	if changed || in.Op == "clear" {
		p.focusHubRow(0)
		if tk, ok := p.hubTask(s); ok {
			p.pages[p.pageKey(tk.ID)] = 0
		}
	}
	return nil
}

func tasksLeftMatcher(s page.Snapshot) domain.FilterMatcher {
	if s == nil {
		return domain.FilterMatcher{}
	}
	q := strings.TrimSpace(s.Search())
	if q == "" {
		return domain.FilterMatcher{}
	}
	mt := strings.ToLower(strings.TrimSpace(s.FilterMode()))
	if mt != "fuzzy" && mt != "substring" && mt != "regex" && mt != "exact" {
		mt = "substring"
	}
	return domain.CompileFilterMode(domain.FilterModeSpec{ID: mt, MatchType: mt}, q)
}

func filterTasksByScope(tasks []domain.Record, s page.Snapshot, immuneID string) []domain.Record {
	sc, ok := page.ActiveScope(s)
	if !ok || sc.IsEmpty() || len(tasks) == 0 {
		return tasks
	}
	byID := make(map[string]domain.Record, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	keep := make(map[string]bool, len(tasks))
	markAncestors := func(id string) {
		for cur := id; cur != "" && !keep[cur]; {
			keep[cur] = true
			rec, exists := byID[cur]
			if !exists {
				break
			}
			cur = strings.TrimSpace(rec.StringProp("parentId"))
		}
	}
	if immuneID != "" {
		markAncestors(immuneID)
	}
	for _, t := range tasks {
		if page.ScopeMatches(s, t) {
			markAncestors(t.ID)
		}
	}
	out := make([]domain.Record, 0, len(keep))
	for _, t := range tasks {
		if keep[t.ID] {
			out = append(out, t)
		}
	}
	return out
}
